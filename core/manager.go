package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gzjjjfree/goout/data"
	"github.com/gzjjjfree/goout/jni"
	"github.com/gzjjjfree/goout/service"
	v2core "github.com/gzjjjfree/v5-result"
	v2log "github.com/gzjjjfree/v5-result/common/log"
	_ "github.com/gzjjjfree/v5-result/main/distro/all"
)

// earlyLogLimit 启动前日志缓冲的容量上限（与历史"保留最新 500 条"截断语义一致）。
const earlyLogLimit = 500

var (
	earlyLogs     logRing
	earlyMu       sync.Mutex
	globalLogFile *os.File
	logFileMu     sync.Mutex

	// 日志文件轮转参数：goout.log 超过 maxLogFileSize 时轮转为 goout.log.1，
	// 避免长时间运行后文件无限增长。轮转由 logWriter.Write 的累计字节计数触发
	//（非每行 Stat），rotateLogFile 内持 logFileMu，与 CloseLog 互斥，
	// 保证不会在写入中途切换文件句柄。
	maxLogFileSize int64 = 10 * 1024 * 1024 // 10 MB
	logFileName          = "goout.log"

	// logEnabled 是全局日志开关（atomic.Bool，无锁读取，热路径零开销）。
	// false = 静默运行：从数据源头切断日志产生——文件写入、内存缓存、
	// UI 回调推送、v2ray handler 全部短路，避免字符串拼接、格式化、
	// 时间戳获取、序列化等开销。默认 true（与历史行为一致）。
	// 由 ui/dashboard.go 的"静默运行"开关通过 SetLogEnabled 切换，
	// 状态持久化在 config_save.json 的 log_enabled 字段中。
	logEnabled atomic.Bool

	// managerReady 标记 V2rayManager 单例是否已完成初始化。
	// logWriter.Write 优先检查此标志：若 manager 已就绪，直接走 addLog 路径；
	// 否则进入 earlyLogs 缓冲。消除 globalManager 赋值与 earlyLogs 消费之间的
	// 时序窗口（避免日志在 manager 初始化完成后仍被错误缓冲）。
	managerReady atomic.Bool

	// globalLogWriter 指向 SetupLogCapture 创建的 logWriter 实例，
	// 供 LogFileWriteError 查询当前日志文件写入失败状态。
	globalLogWriter *logWriter
)

// logErrOutput 是日志文件写入失败告警的输出目标。它在包初始化时捕获原始
// os.Stderr——不能在告警时再读 os.Stderr：InstallStdioCapture 会把 os.Stderr
// 重定向到管道，向其写入会经 drainPipe 回流进 logWriter，形成自激循环。
// 声明为 var 便于测试注入。
var logErrOutput io.Writer = os.Stderr

// logWriteWarnInterval 是两次日志文件写入失败告警（stderr + UI 日志栏）之间的
// 最小间隔。限速防止磁盘持续不可用（写满、只读、fd 失效）时日志风暴淹没告警
// 通道；失败状态本身（次数/最近错误）每次失败都会记录，不受限速影响。
const logWriteWarnInterval = 30 * time.Second

// SetLogEnabled 设置全局日志开关。切换后立即生效，无需重启。
// 同时同步到 service / jni 包内部副本，避免 service → core、jni → core 的循环导入。
func SetLogEnabled(enabled bool) {
	logEnabled.Store(enabled)
	service.SetServiceLogEnabled(enabled)
	jni.SetLogEnabled(enabled)
}

// IsLogEnabled 原子读取当前日志开关状态。
func IsLogEnabled() bool {
	return logEnabled.Load()
}

type logWriter struct {
	file *os.File
	mu   sync.Mutex

	// size 累计写入当前文件的字节数，由 mu 保护。轮转检查依赖该计数器而非
	// 每次写入前 Stat，消除高频日志下每行一次的 fstat 系统调用；
	// SetupLogCapture 用一次性 Stat 初始化（计入历史文件内容），
	// rotateLogFile 成功后归零（新文件从零开始）。
	size int64

	// writeErrCount / lastWriteErr / lastWarnAt 记录日志文件写入失败状态，
	// 由 mu 保护。writeErrCount 为累计失败次数，首次成功写入即清零（表示
	// 当前健康状态而非历史）；lastWarnAt 用于告警限速（logWriteWarnInterval）。
	//
	// 性能备注：文件写入目前为同步写（持 mu，阻塞产生日志的线程）。若确认
	// 存在高日志量或慢盘造成的性能压力，可考虑改为有界缓冲异步写入（队列满
	// 时丢弃最旧条目，绝不阻塞生产者）——在确认压力之前不引入队列复杂度与
	// 丢日志语义。
	writeErrCount int64
	lastWriteErr  error
	lastWarnAt    time.Time
}

func (w *logWriter) Write(p []byte) (n int, err error) {
	// 静默运行：在源头短路——不写文件、不 TrimSpace、不进入内存缓存、
	// 不触发 UI 回调。直接返回，避免任何字符串处理与 I/O 开销。
	if !logEnabled.Load() {
		return len(p), nil
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file != nil {
		if _, werr := w.file.Write(p); werr != nil {
			// 写入失败不再静默忽略：记录失败状态并发出限速告警
			//（stderr + UI 日志栏），使磁盘写失败对用户可见。
			// 失败字节不计入 size（未真正写入），避免轮转计数虚高。
			w.noteWriteErr(werr)
		} else {
			w.size += int64(len(p))
			// 轮转检查：累计字节超限才触发一次（goout.log → goout.log.1），
			// 仅靠内存计数、无每行 Stat；rotateLogFile 内与 CloseLog 共用
			// logFileMu，互斥安全。
			if w.size >= maxLogFileSize {
				rotateLogFile(w)
			}
			// 首次成功写入即清除失败状态：LogFileWriteError 反映当前
			// 健康状态而非累计历史。
			w.writeErrCount = 0
			w.lastWriteErr = nil
		}
	}

	line := string(p)
	trimmed := strings.TrimSpace(line)
	if trimmed != "" {
		dispatchLogLine(trimmed)
	}

	return len(p), nil
}

// dispatchLogLine 把一条日志送入 manager 内存缓存与 UI 回调。manager 已就绪时
// 直接走 addLog；否则进入 earlyLogs 缓冲（双重检查防止加锁期间 manager 完成
// 初始化的时序窗口）。日志行与写入失败告警共用此分发路径。
func dispatchLogLine(line string) {
	// 优先检查 managerReady：若 manager 已就绪，直接走 addLog 路径，
	// 避免进入 earlyLogs 缓冲（消除时序窗口）。
	if managerReady.Load() {
		globalManager.addLog("%s", line)
		return
	}
	earlyMu.Lock()
	// 双重检查：获取锁后再次确认 managerReady，防止在加锁期间 manager 完成初始化。
	if managerReady.Load() {
		earlyMu.Unlock()
		globalManager.addLog("%s", line)
		return
	}
	// 环形缓冲原位覆写：零拷贝、无底层数组扩容，最旧条目被顶替即释放；
	// 与 GetManager 消费路径共用 earlyMu，互斥安全。
	earlyLogs.push(line, earlyLogLimit)
	earlyMu.Unlock()
}

// noteWriteErr 记录一次日志文件写入失败并发出限速告警。调用方必须持有 w.mu。
// 告警走两个通道：
//  1. logErrOutput（进程启动时捕获的原始 stderr）：终端 / Android logcat
//     场景可见；不能用 os.Stderr——它已被 InstallStdioCapture 重定向到管道，
//     向其写入会经 drainPipe 回流进 logWriter 形成自激循环。
//  2. UI 日志栏：经 dispatchLogLine 走与普通日志相同的分发路径（addLog /
//     earlyLogs），GUI 用户也能看到失败原因。addLog 只写内存环形缓冲并推送
//     UI 回调，不再经过 logWriter，不会递归。
//
// 告警限速：每 logWriteWarnInterval 至多告警一次，防止磁盘持续不可用时
// 日志风暴淹没告警通道；失败状态（次数/最近错误）每次失败都会记录。
func (w *logWriter) noteWriteErr(err error) {
	w.writeErrCount++
	w.lastWriteErr = err

	if time.Since(w.lastWarnAt) < logWriteWarnInterval {
		return
	}
	w.lastWarnAt = time.Now()

	msg := fmt.Sprintf("[日志] 日志文件写入失败（累计 %d 次，最近错误：%v）", w.writeErrCount, err)
	fmt.Fprintf(logErrOutput, "[GoOut] %s\n", msg)
	dispatchLogLine(msg)
}

// LogFileWriteError 返回当前日志文件写入失败状态：累计失败次数与最近一次错误。
// 未发生失败或日志写入器未初始化时返回 (0, nil)。失败状态在首次成功写入后
// 清除，因此返回值表示当前健康状态而非累计历史。供 UI / 诊断查询。
func LogFileWriteError() (count int64, lastErr error) {
	if globalLogWriter == nil {
		return 0, nil
	}
	globalLogWriter.mu.Lock()
	defer globalLogWriter.mu.Unlock()
	return globalLogWriter.writeErrCount, globalLogWriter.lastWriteErr
}

func SetupLogCapture() {
	// 日志文件权限 0600：日志可能包含配置摘要、访问记录等敏感信息，
	// 仅属主可读写，避免同机其他用户读取（配置凭据已在摘要中掩码，双保险）。
	logFile, err := os.OpenFile("goout.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	var writer *logWriter
	if err == nil {
		logFileMu.Lock()
		globalLogFile = logFile
		logFileMu.Unlock()
		// 一次性 Stat 获取已有大小：追加历史文件必须计入其内容，避免轮转滞后；
		// 此后轮转仅靠 Write 内的计数器，不再每行 syscall。
		writer = &logWriter{file: logFile, size: initialLogSize(logFile)}
	} else {
		writer = &logWriter{file: nil}
	}
	// 记录全局写入器引用，供 LogFileWriteError 查询写入失败状态。
	globalLogWriter = writer
	log.SetOutput(writer)
}

// rotateLogFile 将当前日志文件轮转为 logFileName.1 并重新打开新文件。
// 调用方必须持有 logFileMu（Write 与 CloseLog 均满足）。
// 轮转失败时保持原文件继续写入，不影响日志功能。
func rotateLogFile(w *logWriter) {
	logFileMu.Lock()
	defer logFileMu.Unlock()

	if w.file == nil || w.file != globalLogFile {
		return
	}

	// 关闭旧文件句柄，将旧内容移到 .1（覆盖上一轮的 .1）。
	_ = w.file.Sync()
	_ = w.file.Close()
	_ = os.Rename(logFileName, logFileName+".1")

	// 重新打开新文件；失败则置 nil，后续写入仅进内存缓存。
	// 权限与 SetupLogCapture 一致（0600，仅属主可读写）。
	newFile, err := os.OpenFile(logFileName, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		globalLogFile = nil
		w.file = nil
		return
	}
	globalLogFile = newFile
	w.file = newFile
	// 轮转后新文件从零开始，计数器同步归零。
	w.size = 0
}

// initialLogSize 在 SetupLogCapture 时一次性获取日志文件已有大小（历史文件存在时
// 追加写入必须计入），失败则按 0 保守处理（仅影响首轮轮转时机，无功能损害）。
func initialLogSize(f *os.File) int64 {
	if info, err := f.Stat(); err == nil {
		return info.Size()
	}
	return 0
}

func CloseLog() {
	logFileMu.Lock()
	defer logFileMu.Unlock()
	if globalLogFile != nil {
		// 先 Sync 确保缓冲区内容刷盘，再 Close 释放文件句柄。
		// 幂等设计：重复调用不会 panic（Close 已关闭的文件返回错误但被忽略）。
		_ = globalLogFile.Sync()
		_ = globalLogFile.Close()
		globalLogFile = nil
	}
}

// logRing 固定容量日志环形缓冲：buf 恰好持有 size 个槽位，head 指向下一个写入槽，
// count 为有效条目数（≤ size）。push 在 head 处原位覆写——零拷贝、无底层数组扩容，
// 满时最旧条目被顶替即释放，内存恒定为 size 个字符串头；读取按时间顺序遍历。
// 所有方法非并发安全，由调用方持对应锁（logMu / earlyMu）。
type logRing struct {
	buf   []string
	head  int // 下一个写入槽下标（mod len(buf)）
	count int // 有效条目数（≤ len(buf)）
}

// push 追加 msg；容量达到 size 时覆写最旧条目。零拷贝、无重新分配。
func (r *logRing) push(msg string, size int) {
	r.ensureSize(size)
	if len(r.buf) == 0 {
		return
	}
	r.buf[r.head] = msg
	r.head = (r.head + 1) % len(r.buf)
	if r.count < len(r.buf) {
		r.count++
	}
}

// ensureSize 确保环形容量为 size；通常仅首次分配一次，容量变化时才重新分配并按序迁移。
func (r *logRing) ensureSize(size int) {
	if size <= 0 || (r.buf != nil && len(r.buf) == size) {
		return
	}
	nb := make([]string, size)
	k := r.count
	if k > size {
		k = size // 容量缩小：仅保留最新 size 条
	}
	if r.count > 0 && len(r.buf) > 0 {
		start := (r.startIdx() + r.count - k) % len(r.buf)
		for i := 0; i < k; i++ {
			nb[i] = r.buf[(start+i)%len(r.buf)]
		}
	}
	r.buf = nb
	r.head = k % size
	r.count = k
}

// startIdx 返回最旧条目所在槽位下标。
func (r *logRing) startIdx() int {
	if len(r.buf) == 0 || r.count == 0 {
		return 0
	}
	return (r.head - r.count + len(r.buf)) % len(r.buf)
}

// forEach 按时间顺序（最旧 → 最新）遍历有效条目，不产生拷贝分配。
func (r *logRing) forEach(fn func(string)) {
	n := len(r.buf)
	if n == 0 {
		return
	}
	start := r.startIdx()
	for i := 0; i < r.count; i++ {
		fn(r.buf[(start+i)%n])
	}
}

// snapshot 返回按时间顺序排列的有效条目副本。
func (r *logRing) snapshot() []string {
	out := make([]string, r.count)
	n := len(r.buf)
	start := r.startIdx()
	for i := 0; i < r.count; i++ {
		out[i] = r.buf[(start+i)%n]
	}
	return out
}

// reset 清空全部条目并释放底层数组（旧字符串随槽位一并解除引用）。
func (r *logRing) reset() {
	r.buf = nil
	r.head = 0
	r.count = 0
}

// ErrStartInProgress 表示 V2Ray 核心启动流程正在进行中（并发 check-and-set 的
// 失败方）。第二个并发 Start 调用立即返回该错误而不等待首个启动完成；调用方可
// 自行决定稍后重试或放弃。与 service.ErrVPNStarting 的语义一致。
var ErrStartInProgress = errors.New("v2ray core start already in progress")

// ErrStopTimeout 表示 Stop 等待核心关闭超时（10 秒）。核心可能仍在后台关闭，
// 停止状态不确定：调用方不得据此认定"已完全停止"，应向用户明确提示。
var ErrStopTimeout = errors.New("v2ray core close timed out; stop state uncertain")

// V2rayManager 管理 V2Ray 核心在内存中的生命周期（适配 Android 10+ W^X 安全策略）
type V2rayManager struct {
	mu        sync.Mutex
	checkMu   sync.Mutex
	instance  *v2core.Instance
	isRunning bool

	// starting 标记 Start 启动流程进行中（check-and-set 防重入，参照
	// service/vpn_android.go 的 v.starting 模式）。置位期间任何并发 Start 立即
	// 返回 ErrStartInProgress；Stop 在该窗口到达时取消本次启动 ctx。
	// 由 m.mu 保护，成功提交与失败/panic 复位路径都会清除（见 Start）。
	starting bool

	logHandler *uiLogHandler

	// handlerRegistered 保证 v2log.RegisterHandler 全局仅注册一次，
	// 防止 Start/CheckConfig 重复注册导致同一条日志被放大输出 N 次。
	handlerRegistered bool

	closing   bool
	closingCh chan struct{}

	ctx     context.Context
	cancel  context.CancelFunc
	maxLogs int
	// logs 为固定容量环形缓冲：覆写式写入零拷贝，内存恒定 maxLogs 条。
	logs  logRing
	logMu sync.Mutex

	// onLogVal 使用 atomic.Value 存储日志回调，避免 GetManager 更新回调
	// 与 emitLog 调用之间的竞态（旧回调可能在替换后仍被调用）。
	// 存储类型为 func(string)，读取时通过类型断言获取。
	onLogVal atomic.Value // stores func(string)
}

type uiLogHandler struct {
	onLog func(string)
}

func (h *uiLogHandler) Handle(msg v2log.Message) {
	if msg == nil {
		return
	}
	// 静默运行：在 v2ray 日志 handler 入口短路——不做类型断言、
	// 不获取时间戳、不调用 msg.String()（序列化开销），直接丢弃。
	if !logEnabled.Load() {
		return
	}
	// 只保留访问日志（AccessMessage），过滤掉通用诊断日志 ([Info], [Warning] 等 GeneralMessage)。
	if _, ok := msg.(*v2log.AccessMessage); !ok {
		return
	}

	if h.onLog != nil {
		h.onLog(time.Now().Format("2006/01/02 15:04:05") + " " + msg.String())
	}
}

var (
	globalManager *V2rayManager
	managerOnce   sync.Once
)

// GetManager 获取全局 V2rayManager 单例
func GetManager(onLog func(string)) *V2rayManager {
	managerOnce.Do(func() {
		globalManager = &V2rayManager{
			maxLogs: 200,
		}
		if onLog != nil {
			globalManager.onLogVal.Store(onLog)
		}
		globalManager.initLogHandler()
		// 初始化时同步日志开关到 service / jni 包内部副本。
		// （service 日志不再需要单独 hook：统一走标准 log → logWriter 管线。）
		service.SetServiceLogEnabled(logEnabled.Load())
		jni.SetLogEnabled(logEnabled.Load())
		// 标记 manager 已就绪：logWriter.Write 优先检查此标志，
		// 消除 globalManager 赋值与 earlyLogs 消费之间的时序窗口。
		managerReady.Store(true)
	})
	// 使用 atomic.Value 原子更新回调，避免与 emitLog 的竞态。
	// atomic.Value.Store 要求类型一致，因此始终存储 func(string) 类型。
	if onLog != nil {
		globalManager.onLogVal.Store(onLog)
	}

	earlyMu.Lock()
	if earlyLogs.count > 0 {
		// 按时间顺序（最旧 → 最新）逐条转入 manager 日志，随后释放底层缓冲。
		earlyLogs.forEach(func(l string) {
			globalManager.addLog("%s", l)
		})
		earlyLogs.reset()
	}
	earlyMu.Unlock()

	return globalManager
}

// getOnLog 原子读取当前日志回调。返回 nil 表示尚未设置或已被清除。
func (m *V2rayManager) getOnLog() func(string) {
	v := m.onLogVal.Load()
	if v == nil {
		return nil
	}
	fn, ok := v.(func(string))
	if !ok {
		return nil
	}
	return fn
}

func (m *V2rayManager) emitLog(msg string) {
	// 静默运行：源头短路——不输出日志、不触发后续管线。
	if !logEnabled.Load() {
		return
	}
	// 统一日志管线：log.Printf 经 SetupLogCapture 重定向到 logWriter，一次完成
	// goout.log 落盘、内存环形缓冲与 UI 回调推送（addLog→logAndEmit），
	// 确保 Start/Stop 关键事件统一落盘并在 UI 可见，且不重复投递。
	log.Printf("%s", msg)
}

// logAndEmit 写入内存缓存与 UI 回调（v2ray 访问日志与外部 addLog 的入口）。
func (m *V2rayManager) logAndEmit(msg string) {
	// 静默运行：短路内存缓存追加与 UI 回调，避免环形缓冲堆积与重绘开销。
	if !logEnabled.Load() {
		return
	}
	m.logMu.Lock()
	m.appendLogLocked(msg)
	m.logMu.Unlock()
	// UI 回调在此直推；不可复用 emitLog——emitLog 现走日志管线输出，
	// 管线会再次进入 addLog→logAndEmit，形成无限递归。
	if fn := m.getOnLog(); fn != nil {
		fn(msg)
	}
}

func (m *V2rayManager) appendLogLocked(msg string) {
	limit := m.maxLogs
	if limit <= 0 {
		limit = 200
	}
	m.logs.push(msg, limit)
}

func (m *V2rayManager) addLog(format string, args ...any) {
	// 静默运行：惰性求值——先判断开关，关闭时不做 fmt.Sprintf 格式化。
	if !logEnabled.Load() {
		return
	}
	m.logAndEmit(fmt.Sprintf(format, args...))
}

// initLogHandler 初始化并注册 v2ray 日志 handler。幂等设计：
// 重复调用不会重复注册（v2log.RegisterHandler 是追加语义，
// 同一 handler 注册 N 次会导致每条日志被处理 N 次，造成日志放大）。
func (m *V2rayManager) initLogHandler() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handlerRegistered {
		return
	}
	m.logHandler = &uiLogHandler{
		onLog: m.logAndEmit,
	}
	v2log.RegisterHandler(m.logHandler)
	m.handlerRegistered = true
}

// GetLogs 获取内存中的日志缓存（按时间顺序的副本）
func (m *V2rayManager) GetLogs() []string {
	m.logMu.Lock()
	defer m.logMu.Unlock()
	return m.logs.snapshot()
}

// ClearLogs 清空内存中的日志缓存
func (m *V2rayManager) ClearLogs() {
	m.logMu.Lock()
	defer m.logMu.Unlock()
	m.logs.reset()
}

// V2rayManager 管理 V2Ray 核心在内存中的生命周期（适配 Android 10+ W^X 安全策略）

// Start 在内存中启动 V2Ray 实例（带 Panic Recovery、并发保护与完整配置输出）。
//
// 并发语义（管理器层防御，参照 service/vpn_android.go 的 v.starting 模式）：
//   - check-and-set 在同一把锁下原子完成：isRunning/starting 检查与 starting
//     置位于同一个 m.mu 临界区内执行，消除"检查后释放锁再走长流程"的 TOCTOU 窗口。
//   - 启动进行中（starting=true）到达的第二个并发 Start 立即返回 ErrStartInProgress，
//     不等待首个启动完成，确保同一时刻至多一个调用创建实例——杜绝后建实例覆盖
//     先建实例引用、被覆盖者无人 Close 导致的端口占用与 goroutine/内存泄漏。
//     UI 层禁用按钮无法约束编程调用或未来的自动重启逻辑，故防御下沉到本层。
//   - 启动期间收到 Stop：Stop 取消本次启动 ctx；startInstanceWithTimeout 失败走
//     复位路径；若实例恰在 ctx 取消后才创建成功，提交前检查 ctx.Err() 并立即
//     Close 该实例，避免"已停止却仍在运行"的状态分裂。
//   - 任何退出路径（正常/失败/panic）都通过 defer 复位 starting，允许重试。
func (m *V2rayManager) Start(configJSON []byte) (err error) {
	// 复制一份配置快照，防止调用方在启动过程中修改/复用底层字节数组。
	configJSON = append([]byte(nil), configJSON...)

	m.emitLog("Starting V2Ray core instance...")

	m.mu.Lock()
	ch := m.closingCh
	closing := m.closing
	m.mu.Unlock()

	if closing {
		m.emitLog("V2Ray core closing...")
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			m.emitLog("Previous instance close still pending after 5s; starting anyway")
		}
	}

	// check-and-set：isRunning/starting 检查、starting 置位与启动 ctx 创建在
	// 同一把锁下原子完成。第二个并发调用在此立即返回（ErrStartInProgress），
	// 而非等待首个启动完成，从根上保证至多一个 Start 能进入实例创建流程。
	m.mu.Lock()
	if m.isRunning && m.instance != nil {
		m.mu.Unlock()
		return fmt.Errorf("v2ray core instance is already running")
	}
	if m.starting {
		m.mu.Unlock()
		m.emitLog("V2Ray start in progress; concurrent Start call rejected.")
		return ErrStartInProgress
	}
	m.starting = true
	ctx, cancel := context.WithCancel(context.Background())
	m.ctx = ctx
	m.cancel = cancel
	m.mu.Unlock()

	// 兜底复位：无论启动流程以正常、失败还是 panic 退出，都必须清除 starting，
	// 防止一次异常让后续所有 Start 被永久拒绝。成功路径的 isRunning 置位先于本
	// defer 执行（提交块在前），二者短暂共存无副作用。
	defer func() {
		m.mu.Lock()
		m.starting = false
		m.mu.Unlock()
	}()

	m.emitLog("V2Ray core data.EnsureGeositeDat()...")
	data.EnsureGeositeDat()
	m.emitLog("V2Ray core data.EnsureResultJSON()...")
	data.EnsureResultJSON()

	effectiveConfig := ensureV2rayLogEnabled(configJSON)

	// 在启动 V2Ray 核心时将配置摘要输出到日志栏（凭据字段一律掩码，
	// 见 logredact.go；完整配置明文不入日志，防止 goout.log 泄露 UUID/密码）。
	// 静默运行时跳过摘要生成（JSON 解析开销）与字符串拼接。
	if logEnabled.Load() {
		m.emitLog("=== V2Ray Config 摘要 === " + summarizeConfigForLog(effectiveConfig))
	}
	m.emitLog("Starting V2Ray core in-memory instance...")

	var instance *v2core.Instance
	var startErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[V2rayManager] Start panic recovered: %v\n%s", r, debug.Stack())
				if startErr == nil {
					startErr = fmt.Errorf("v2ray core panicked: %v", r)
				}
			}
		}()

		instance, startErr = startV2rayInstance(ctx, effectiveConfig, 20*time.Second)
	}()

	if startErr != nil {
		m.mu.Lock()
		if m.cancel != nil {
			m.cancel()
		}
		m.isRunning = false
		m.instance = nil
		m.mu.Unlock()
		return fmt.Errorf("failed to start v2ray in-memory instance: %w", startErr)
	}

	// 提交成功：同一把锁下先检查启动是否已被并发的 Stop 中断（ctx 已取消）。
	// 若实例恰是在 ctx 取消后才创建成功的，不能暴露为运行态——否则会出现
	// "Stop 已返回、核心却在运行"的状态分裂与无人管理泄漏。
	m.mu.Lock()
	if ctx.Err() != nil {
		m.mu.Unlock()
		if instance != nil {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[V2rayManager] abort-path instance Close panic: %v\n%s", r, debug.Stack())
					}
				}()
				_ = instance.Close()
			}()
		}
		m.emitLog("V2Ray core start aborted by concurrent Stop; instance closed to prevent leak.")
		return fmt.Errorf("v2ray core start aborted: %w", ctx.Err())
	}
	m.instance = instance
	m.isRunning = true
	m.closing = false
	m.mu.Unlock()

	m.emitLog("V2Ray core in-memory instance started successfully.")

	// 注意：不再在此重复注册 logHandler。handler 已在 GetManager →
	// initLogHandler 中全局注册一次，重复注册会导致日志放大。

	return nil
}

// Stop 关闭 V2Ray 内存实例。
//
// 同步语义：调用方在返回前等待实例真正关闭完成（最长 10 秒超时），
// 确保返回后 v2ray 不再产生任何日志（消除异步关闭期间的尾部日志泄漏），
// 且入站端口已释放，下次 Start 不会因端口占用失败。
// 超时后放弃等待并返回，closingCh 由后台 goroutine 在 Close 完成后关闭，
// Start 侧的 closing 等待逻辑会兜底处理端口未释放的情况。
//
// 错误语义：Close 返回错误时包装后返回；等待超时（10s）时返回包装的
// ErrStopTimeout——两种情况均表示停止状态不确定，调用方不得视为"已完全停止"。
// 未运行/启动中取消路径保持幂等返回 nil。
func (m *V2rayManager) Stop() error {
	m.mu.Lock()
	if !m.isRunning {
		// 启动过程中收到 Stop：取消 in-flight 启动 ctx，让正在进行的 Start 尽快
		// 失败并走复位路径（或在提交前检测到 ctx 取消而关闭刚创建的实例），
		// 避免"调用方以为已停止、核心却在运行"的状态分裂。未处于启动/运行状态
		// 时保持 no-op 幂等语义。
		if m.starting && m.cancel != nil {
			m.cancel()
		}
		m.mu.Unlock()
		return nil
	}

	if m.cancel != nil {
		m.cancel()
	}

	inst := m.instance
	m.closing = true
	closingCh := make(chan struct{})
	m.closingCh = closingCh
	m.instance = nil
	m.isRunning = false
	m.mu.Unlock()

	m.emitLog("Stopping V2Ray core in-memory instance...")

	if inst == nil {
		close(closingCh)
		m.emitLog("V2Ray core in-memory instance stopped.")
		return nil
	}

	done := make(chan error, 1)
	// 关闭 closingCh 的唯一职责在后台 goroutine：常规返回与 panic 路径各恰好一次，
	// 保证即使主 select 走了超时放弃分支，通道也会在 Close 完成后被关闭而非永久敞开。
	go func() {
		defer func() {
			if r := recover(); r != nil {
				close(closingCh)
				done <- fmt.Errorf("close panic: %v", r)
			}
		}()
		err := inst.Close()
		close(closingCh)
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			// Close 失败（含后台 goroutine 的 panic 路径）：包装后返回，
			// 调用方不得视为"已完全停止"。
			m.emitLog(fmt.Sprintf("V2Ray instance close error: %v", err))
			return fmt.Errorf("failed to close v2ray core instance: %w", err)
		}
		m.emitLog("V2Ray core in-memory instance stopped.")
		return nil
	case <-time.After(10 * time.Second):
		// 超时：放弃等待并返回 ErrStopTimeout——核心可能仍在后台关闭，
		// 停止状态不确定。后台 goroutine 会在 Close 完成后关闭 closingCh，
		// Start 侧检测到 closing=true 时会等待 closingCh（最多 5s）兜底端口未释放。
		m.emitLog("V2Ray instance close timed out after 10s; stop state uncertain")
		return fmt.Errorf("%w (close still pending in background)", ErrStopTimeout)
	}
}

// IsRunning 检查 V2Ray 内存实例是否在运行
func (m *V2rayManager) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.isRunning
}

// CheckConfig 使用内存中的 V2Ray 核心实例验证配置是否合法
func (m *V2rayManager) CheckConfig(configJSON []byte) (err error) {
	// 复制一份配置快照，防止调用方在校验过程中修改/复用底层字节数组。
	configJSON = append([]byte(nil), configJSON...)

	defer func() {
		if r := recover(); r != nil {
			log.Printf("[V2rayManager] CheckConfig panic recovered: %v\n%s", r, debug.Stack())
			err = fmt.Errorf("v2ray config check panicked: %v", r)
		}
	}()

	m.checkMu.Lock()
	defer m.checkMu.Unlock()

	log.Println("Checking V2Ray configuration in memory...")
	data.EnsureGeositeDat()
	data.EnsureResultJSON()
	return m.checkConfigInMemory(configJSON)
}

func (m *V2rayManager) checkConfigInMemory(configJSON []byte) (err error) {
	var raw map[string]interface{}
	if jsonErr := json.Unmarshal(configJSON, &raw); jsonErr != nil {
		return fmt.Errorf("invalid JSON syntax: %w", jsonErr)
	}

	testConfig := configJSON
	if m.IsRunning() {
		testConfig = stripInboundsForCheck(configJSON)
	}
	effectiveConfig := ensureV2rayLogEnabled(testConfig)

	// 注意：CheckConfig 使用临时实例，不应触碰全局 handler 注册。
	// 原 defer 中的重复 RegisterHandler 已移除（会导致日志放大）。

	checkCtx, checkCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer checkCancel()
	instance, startErr := startInstanceWithTimeout(checkCtx, effectiveConfig, 10*time.Second)
	if startErr != nil {
		return fmt.Errorf("v2ray config check failed: %w", startErr)
	}
	if instance != nil {
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[V2rayManager] CheckConfig instance close panic: %v", r)
				}
			}()
			_ = instance.Close()
		}()
	}
	return nil
}

func stripInboundsForCheck(configJSON []byte) []byte {
	var raw map[string]interface{}
	if err := json.Unmarshal(configJSON, &raw); err != nil {
		return configJSON
	}
	raw["inbounds"] = []interface{}{}
	if modified, err := json.Marshal(raw); err == nil {
		return modified
	}
	return configJSON
}

func ensureV2rayLogEnabled(configJSON []byte) []byte {
	var raw map[string]interface{}
	if err := json.Unmarshal(configJSON, &raw); err != nil {
		return configJSON
	}
	logObj, ok := raw["log"].(map[string]interface{})
	if !ok {
		logObj = make(map[string]interface{})
		raw["log"] = logObj
		logObj["loglevel"] = "none"
	} else if lvl, isStr := logObj["loglevel"].(string); isStr && lvl == "none" {
		// 快路径：loglevel 已是 none（内嵌模板本身即为 none，几乎必中），
		// 直接返回原配置，跳过 map 改写与全量重新序列化。
		return configJSON
	} else {
		logObj["loglevel"] = "none"
	}

	if modified, err := json.Marshal(raw); err == nil {
		return modified
	}
	return configJSON
}

// startV2rayInstance 是 Start 使用的实例创建入口，默认指向 startInstanceWithTimeout。
// 保留一层间接调用便于单元测试注入受控的启动行为（验证并发 check-and-set 语义时
// 不需要依赖真实 v5-result 核心的时序），生产路径行为不变。
var startV2rayInstance = startInstanceWithTimeout

// startInstanceWithTimeout 在指定超时内启动 V2Ray 实例。
// ctx 用于取消：当 ctx 被取消或超时时，若底层 StartInstance 最终成功返回了实例，
// 该实例会被立即 Close 以防止泄漏（无人管理的实例永远无法被 Stop）。
func startInstanceWithTimeout(ctx context.Context, config []byte, timeout time.Duration) (*v2core.Instance, error) {
	done := make(chan struct {
		inst *v2core.Instance
		err  error
	}, 1)

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[V2rayManager] StartInstance goroutine panic: %v\n%s", r, debug.Stack())
				done <- struct {
					inst *v2core.Instance
					err  error
				}{nil, fmt.Errorf("v2ray core panicked: %v", r)}
			}
		}()
		inst, err := v2core.StartInstance("json", config)
		done <- struct {
			inst *v2core.Instance
			err  error
		}{inst, err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res := <-done:
		return res.inst, res.err
	case <-ctx.Done():
		// ctx 被取消：等待底层启动完成（最多再等 5s），若成功则关闭实例防止泄漏。
		select {
		case res := <-done:
			if res.inst != nil {
				log.Printf("[V2rayManager] StartInstance completed after ctx cancellation; closing orphaned instance to prevent leak")
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[V2rayManager] orphaned instance Close panic: %v", r)
						}
					}()
					_ = res.inst.Close()
				}()
			}
			if res.err != nil {
				return nil, res.err
			}
			return nil, fmt.Errorf("v2ray core StartInstance cancelled by context: %w", ctx.Err())
		case <-time.After(5 * time.Second):
			// 放弃等待后仍可能迟到完成：done 缓冲为 1，生产者不会阻塞；
			// 由补偿 goroutine 接管迟到的实例并 Close，杜绝孤儿泄漏。
			log.Printf("[V2rayManager] StartInstance still pending after ctx cancellation + 5s grace; spawning orphan-closer")
			go func() {
				res := <-done
				if res.inst == nil {
					return
				}
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[V2rayManager] orphaned instance Close panic: %v", r)
						}
					}()
					_ = res.inst.Close()
				}()
			}()
			return nil, fmt.Errorf("v2ray core StartInstance cancelled by context: %w", ctx.Err())
		}
	case <-timer.C:
		// 超时：同样等待底层启动完成（最多再等 5s），若成功则关闭实例防止泄漏。
		select {
		case res := <-done:
			if res.inst != nil {
				log.Printf("[V2rayManager] StartInstance completed after timeout; closing orphaned instance to prevent leak")
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[V2rayManager] orphaned instance Close panic: %v", r)
						}
					}()
					_ = res.inst.Close()
				}()
			}
			if res.err != nil {
				return nil, res.err
			}
			return nil, fmt.Errorf("v2ray core StartInstance timed out after %s", timeout)
		case <-time.After(5 * time.Second):
			// 放弃等待后仍可能迟到完成：done 缓冲为 1，生产者不会阻塞；
			// 由补偿 goroutine 接管迟到的实例并 Close，杜绝孤儿泄漏。
			log.Printf("[V2rayManager] StartInstance still pending after timeout + 5s grace; spawning orphan-closer")
			go func() {
				res := <-done
				if res.inst == nil {
					return
				}
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[V2rayManager] orphaned instance Close panic: %v", r)
						}
					}()
					_ = res.inst.Close()
				}()
			}()
			return nil, fmt.Errorf("v2ray core StartInstance timed out after %s", timeout)
		}
	}
}
