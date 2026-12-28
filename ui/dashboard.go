// ui/dashboard.go
package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/goout/core"
	"github.com/gzjjjfree/goout/data"
	"github.com/gzjjjfree/goout/service"
	"github.com/gzjjjfree/goout/util"
)

var Version = "1.0.0"

const (
	dashboardMaxLogLines   = 200
	dashboardMaxLineChars  = 4096
	dashboardLogChanCap    = 1024
	dashboardFlushInterval = 250 * time.Millisecond
)

func sanitizeDashboardLine(line string) string {
	cleaned := strings.TrimRight(line, "\r\n")
	if len(cleaned) <= dashboardMaxLineChars {
		return cleaned
	}
	// 按字节上限截断，但在 rune 边界处停止：切点落在多字节字符
	// （如中文）中间时丢弃该残缺字符，避免尾部出现乱码替换符。
	var b strings.Builder
	b.Grow(dashboardMaxLineChars + len("...(截断)"))
	n := 0
	for _, r := range cleaned {
		w := utf8.RuneLen(r)
		if n+w > dashboardMaxLineChars {
			break
		}
		b.WriteRune(r)
		n += w
	}
	return b.String() + "...(截断)"
}

// logRing 固定容量 UI 日志环形缓冲（与 core 的 logRing 同型设计）：buf 恰好持有
// dashboardMaxLogLines 个槽位，head 指向下一个写入槽。push 原位覆写——零拷贝、无底层
// 数组扩容，满时最旧行被顶替即释放；内存恒定上限。方法非并发安全，由调用方持 logMu。
// last 标记末行是否为进度行（可被 replaceLast 原位替换）：进度行覆写不改变行数，
// 语义日志插入后 last 复位，下一条进度自然开启新行，不会误覆盖历史。
type logRing struct {
	buf   []string
	head  int // 下一个写入槽下标（mod len(buf)）
	count int // 有效行数
	last  bool
}

func (r *logRing) push(msg string) {
	if r.buf == nil {
		r.buf = make([]string, dashboardMaxLogLines)
	}
	n := len(r.buf)
	r.buf[r.head] = msg
	r.head = (r.head + 1) % n
	if r.count < n {
		r.count++
	}
	r.last = false
}

// replaceLast 末行是进度行时原位覆写（行数不变），否则追加新行并标记为进度行。
func (r *logRing) replaceLast(msg string) {
	line := sanitizeDashboardLine(msg)
	if line == "" {
		return
	}
	if r.count > 0 && r.last {
		r.buf[(r.head-1+len(r.buf))%len(r.buf)] = line
		return
	}
	r.push(line)
	r.last = true
}

// appendRaw 将 msgs 按换行拆分、逐行 sanitize 后忽略空行，按顺序写入环形缓冲。
func (r *logRing) appendRaw(msgs []string) {
	for _, msg := range msgs {
		for _, part := range strings.Split(msg, "\n") {
			line := sanitizeDashboardLine(part)
			if line == "" {
				continue
			}
			r.push(line)
		}
	}
}

// joined 返回按时间顺序（最旧 → 最新）以换行连接的文本，空缓冲返回空串。
func (r *logRing) joined() string {
	if r.count == 0 {
		return ""
	}
	var b strings.Builder
	n := len(r.buf)
	start := (r.head - r.count + n) % n
	for i := 0; i < r.count; i++ {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(r.buf[(start+i)%n])
	}
	return b.String()
}

// reset 清空全部行并释放底层数组。
func (r *logRing) reset() {
	r.buf = nil
	r.head = 0
	r.count = 0
	r.last = false
}

// drainLogChan 非阻塞地读取并返回 ch 中当前缓冲的全部消息（按读取顺序）；
// 通道为空时立即返回。内部做滑动窗口截断，避免一次性持有过期日志。
func drainLogChan(ch chan string) []string {
	var batch []string
	for {
		select {
		case msg := <-ch:
			batch = append(batch, msg)
			if len(batch) >= dashboardMaxLogLines*2 {
				batch = batch[len(batch)-dashboardMaxLogLines:]
			}
		default:
			return batch
		}
	}
}

// drainLatest 非阻塞读取 ch 中的最后一条消息（进度只保留最新一条，
// 中间过期的渲染片段直接丢弃），通道为空时返回空串。
func drainLatest(ch chan string) string {
	var last string
	for {
		select {
		case msg := <-ch:
			last = msg
		default:
			return last
		}
	}
}

// resolveSharedV2RayConfig 统一解析 V2Ray 配置文件与入站端口，供 V2Ray 与 VPN 共同使用。
// resolveProxyApps 计算最终生效的代理 APP 白名单并同步到 service 层（单一事实来源，
// 供 VPN 启动与设置保存共用）。优先级：Java 侧持久化白名单（AppClassificationStore，
// 用户分类勾选的最终结果）优先；读不到或为空时回退 cfg.ProxyApps。无论最终列表是否为空都调用
// service.SetProxyApps（含空列表），以清空 Java 侧可能残留的旧白名单。平台分发由 service 层
// build-tag 实现收敛：非 Android 上 GetProxyAppsJson 返回空数组、SetProxyApps 为 no-op，
// 本函数自然回退 cfg.ProxyApps 原值且无任何副作用。返回最终生效列表供调用方更新配置。
func resolveProxyApps(cfg *data.Config) []string {
	final := cfg.ProxyApps
	persistedJson, perr := service.GetProxyAppsJson()
	if perr == nil && persistedJson != "" && persistedJson != "[]" {
		var persisted []string
		if jsonErr := json.Unmarshal([]byte(persistedJson), &persisted); jsonErr == nil && len(persisted) > 0 {
			final = persisted
			log.Printf("[ProxyApps] Using persisted whitelist from AppClassificationStore (%d apps)", len(persisted))
		}
	}
	if serr := service.SetProxyApps(final); serr != nil {
		log.Printf("[ProxyApps] SetProxyApps warning: %v", serr)
	}
	return final
}

func resolveSharedV2RayConfig(cfg *data.Config) (string, []byte, int, error) {
	configPath := data.ResolvePath(strings.TrimSpace(cfg.V2RayConfigPath))
	cfg.V2RayConfigPath = configPath

	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			// 文件不存在：创建目录并写入默认配置
			dir := filepath.Dir(configPath)
			if dir != "" && dir != "." {
				_ = os.MkdirAll(dir, 0755)
			}
			defaultBytes := data.GetDefaultConfigBytes()
			if writeErr := data.WriteFileAtomic(configPath, defaultBytes); writeErr != nil {
				return configPath, nil, cfg.SocksPort, fmt.Errorf("写入默认配置文件失败 %s：%w", configPath, writeErr)
			}
			configBytes, err = os.ReadFile(configPath)
			if err != nil {
				return configPath, nil, cfg.SocksPort, err
			}
		} else {
			// 读取失败（权限、IO 错误等）：提示而非覆写
			return configPath, nil, cfg.SocksPort, fmt.Errorf("读取配置文件失败：%w", err)
		}
	}

	socksPort := cfg.SocksPort
	var rawCfg map[string]interface{}
	if jsonErr := json.Unmarshal(configBytes, &rawCfg); jsonErr == nil {
		if inbounds, ok := rawCfg["inbounds"].([]interface{}); ok {
			for _, ib := range inbounds {
				if ibMap, ok := ib.(map[string]interface{}); ok {
					if p := util.ParsePortToInt(ibMap["port"]); p > 0 {
						socksPort = p
						break
					}
				}
			}
		}
	}
	if socksPort <= 0 {
		socksPort = 10909
	}
	cfg.SocksPort = socksPort

	// Android 平台归一化入站协议为 socks（TUN→tun2socks 仅说 SOCKS5）；非 Android 原样返回。
	return configPath, data.NormalizeInboundsProtocol(configBytes), socksPort, nil
}

// writeGooutLineSelection 是 line_selection 写入 v2ray 配置（goout.json）的唯一入口：
// 读取文件、替换/设置 line_selection 字段并原子写回。初始化同步（syncLineSelectionToConfig）
// 与用户主动切换线路共用本函数，消除两处手工对齐的重复 JSON 操作；字段值已一致时跳过
// 写盘（抑制冗余 IO）。goout.json 是生效事实来源（data.EnsureResultJSON / SetLineSelectionAndWriteResult
// 均据此选择 result 文件），cfg.LineSelection 仅为 UI/持久化镜像，在同一变更点同步更新。
func writeGooutLineSelection(configPath, lineSelection string) error {
	content, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("读取配置文件失败: %w", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(content, &raw); err != nil {
		return fmt.Errorf("解析配置文件失败 %s: %w", configPath, err)
	}
	if current, ok := raw["line_selection"].(string); ok && current == lineSelection {
		return nil
	}
	raw["line_selection"] = lineSelection
	outBytes, err := json.MarshalIndent(raw, "", "    ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	return data.WriteFileAtomic(configPath, outBytes)
}

func syncLineSelectionToConfig(cfg *data.Config) {
	configPath := data.ResolvePath(strings.TrimSpace(cfg.V2RayConfigPath))
	cfg.V2RayConfigPath = configPath

	lineSelection := strings.TrimSpace(cfg.LineSelection)
	if lineSelection == "" {
		lineSelection = "移动线路"
	}

	if err := writeGooutLineSelection(configPath, lineSelection); err != nil {
		log.Printf("[LineSync] 同步 line_selection 失败 path=%s err=%v", configPath, err)
	}
}

func SetupDashboard(w fyne.Window) {
	cfg, err := data.LoadConfig("config_save.json")
	if err != nil {
		// LoadConfig 在文件不存在/损坏时仍会返回可用的默认配置（回退语义），
		// 这里只需记录日志；仅当 cfg 为 nil（极端情况）时才使用硬编码兜底。
		log.Printf("[Dashboard] LoadConfig warning: %v", err)
		if cfg == nil {
			cfg = &data.Config{
				V2RayConfigPath: "goout.json",
				SocksPort:       10909,
				TunIP:           "10.0.0.2",
				ServerAddress:   "127.0.0.1",
				ServerPort:      10809,
				Subscriptions:   []string{},
				RoutingBypass:   []string{"10.0.0.0/8", "192.168.0.0/16"},
			}
		}
	}
	// configNotReady 标记当前配置尚未填写有效的代理节点凭据（首次安装/空模板）。
	var configNotReady bool
	if _, configBytes, _, cfgErr := resolveSharedV2RayConfig(cfg); cfgErr != nil {
		// 初始化阶段配置解析失败不阻断启动（用户点"启动"时仍会再次校验并报错），
		// 但必须记录日志，避免配置损坏时用户毫无感知。
		log.Printf("[Dashboard] resolveSharedV2RayConfig warning: %v", cfgErr)
	} else if validateErr := core.ValidateProxyConfig(configBytes); validateErr != nil {
		// 首次启动/空模板：内置默认配置的地址与 UUID 为空，属于"未配置节点"。
		// 在日志区给出清晰引导，避免用户直接点启动后连接无效节点或看到晦涩错误。
		log.Printf("[Dashboard] proxy config not ready: %v", validateErr)
		configNotReady = true
	}
	syncLineSelectionToConfig(cfg)

	var logMu sync.Mutex
	initLogLines := []string{
		"GoOut 初始化成功 (内存 V2Ray 核心)。",
	}
	if configNotReady {
		initLogLines = append(initLogLines,
			"⚠ 检测到代理节点未配置：内置模板的服务器地址与 UUID 为空。",
			"请先在「设置 → 配置」中手动填写 VLESS 节点的 Address / Port / ID（UUID），",
			"或导入你自己的订阅/配置文件到 goout.json，然后再启动 V2Ray 核心。",
			"未配置时启动会被拦截，不会尝试连接无效节点。")
	}
	initLogLines = append(initLogLines, "准备启动代理...")
	var logLines logRing
	logLines.appendRaw(initLogLines)
	logLabel := widget.NewLabel(logLines.joined())
	logLabel.Wrapping = fyne.TextWrapWord

	// 日志滚动区设置固定最小高度：保证日志框有足够展示空间，
	// 同时不会把整个窗口撑高（窗口高度由 w.Resize 控制）。
	scroll := container.NewVScroll(logLabel)
	scroll.SetMinSize(fyne.NewSize(0, 320))

	logChan := make(chan string, dashboardLogChanCap)
	// progressChan 专供 cf-scanner 进度片段：容量 1 且只保留最新一条，
	// 由 flushLogsToUI 经 logRing.replaceLast 原位更新日志区（不新增行）。
	progressChan := make(chan string, 1)
	var flushScheduled atomic.Bool
	var lastRenderedText string

	flushLogsToUI := func(force bool) {
		// 静默运行：短路 UI 刷新——不读取 logChan、不拼接文本、
		// 不触发 SetText/ScrollToBottom，避免重绘开销。
		if !core.IsLogEnabled() {
			return
		}
		batch := drainLogChan(logChan)
		prog := drainLatest(progressChan)
		logMu.Lock()
		if len(batch) > 0 {
			logLines.appendRaw(batch)
		}
		if prog != "" {
			logLines.replaceLast(prog)
		}
		nextText := logLines.joined()
		if !force && nextText == lastRenderedText {
			logMu.Unlock()
			return
		}
		lastRenderedText = nextText
		logMu.Unlock()

		fyne.Do(func() {
			logLabel.SetText(nextText)
			scroll.ScrollToBottom()
		})
	}

	scheduleFlush := func() {
		if !flushScheduled.CompareAndSwap(false, true) {
			return
		}
		time.AfterFunc(dashboardFlushInterval, func() {
			flushScheduled.Store(false)
			flushLogsToUI(false)
		})
	}

	clearLogQueue := func() {
		drainLogChan(logChan) // 丢弃全部缓冲日志，只保留下方的清空状态
		drainLatest(progressChan)
		logMu.Lock()
		logLines.reset()
		lastRenderedText = ""
		logMu.Unlock()

		fyne.Do(func() {
			logLabel.SetText("")
		})
	}

	var v2rayMgr *core.V2rayManager
	onLog := func(msg string) {
		// 静默运行：短路 UI 推送——不向 logChan 投递消息、不触发刷新调度。
		if !core.IsLogEnabled() {
			return
		}
		select {
		case logChan <- msg:
			scheduleFlush()
		default:
			// 高并发下队列满时丢弃最旧一条再写入最新日志，防止阻塞和卡死
			select {
			case <-logChan:
			default:
			}
			select {
			case logChan <- msg:
			default:
			}
			scheduleFlush()
		}
	}

	v2rayMgr = core.GetManager(onLog)

	// onProgress 把 cf-scanner 进度片段送入 progressChan：只保留最新一条，
	// 由 flushLogsToUI 经 logRing.replaceLast 原位更新日志区（覆写上一条进度行，
	// 不新增行）。语义日志仍走 onLog 正常追加。
	onProgress := func(msg string) {
		if !core.IsLogEnabled() {
			return
		}
		select {
		case <-progressChan:
		default:
		}
		select {
		case progressChan <- msg:
		default:
		}
		scheduleFlush()
	}
	// VPN 日志不再单独传 onLog 回调：统一走标准 log → logWriter 管线，
	// 经 core manager 的同一 onLog 闭包送达 UI（与上面一致）。
	vpnMgr := service.NewVPNServiceManager(cfg.TunIP, "10.0.0.1")

	// Android：系统重建隧道后的无缝恢复——宿主重拉 v2ray 核心（与手动启动同源的
	// 配置解析与凭据校验），Go 侧在收到 START_STICKY 重投的新 TUN fd 时自动接管
	// （service.readoptTunnel）。回调运行于后台 goroutine，不阻塞 JNI 线程。
	if platform.android {
		vpnMgr.SetOnReadoptCore(func() error {
			configPath, configBytes, _, err := resolveSharedV2RayConfig(cfg)
			if err != nil {
				return fmt.Errorf("重建隧道重拉核心失败（配置解析）：%w", err)
			}
			if validateErr := core.ValidateProxyConfig(configBytes); validateErr != nil {
				return fmt.Errorf("重建隧道重拉核心被拦截（节点未配置）：%w", validateErr)
			}
			log.Printf("[Dashboard] Re-adopt resurrected VPN: restarting V2Ray core from %s", configPath)
			return v2rayMgr.Start(configBytes)
		})
	}

	statusLabel := widget.NewLabel("状态: 已停止")
	var v2rayBtn *widget.Button
	var vpnBtn *widget.Button
	var configBtn *widget.Button

	// customLineScanning 标记「自定义线路」cf-scanner 优选进行中：
	// 扫描期间 updateStatus 直接返回，不恢复按钮状态，防止异步状态回调
	// （VPN 状态变化等）在扫描中途解锁 UI，造成并发操作。
	var customLineScanning atomic.Bool

	// setControlsEnabled 在优选扫描期间统一锁定/解锁仪表盘控件。
	// 具体实现在 themeSelect 创建后赋值（需要引用它）；lineSelect 的
	// OnChanged 闭包在用户交互时才执行，届时变量已完成赋值。
	var setControlsEnabled func(bool)

	updateStatus := func() {
		if customLineScanning.Load() {
			// 优选扫描进行中：UI 已锁定，跳过状态刷新避免中途解锁。
			return
		}
		if v2rayBtn == nil || vpnBtn == nil {
			return
		}
		v2Run := v2rayMgr.IsRunning()
		vpnRun := vpnMgr.IsRunning()
		log.Printf("[Dashboard] updateStatus called: v2Run=%v vpnRun=%v", v2Run, vpnRun)
		if v2Run && vpnRun {
			statusLabel.SetText("状态: V2Ray 运行中 | VPN 运行中")
			v2rayBtn.SetText("停止 V2Ray 核心")
			vpnBtn.SetText("停止 VPN")
			if configBtn != nil {
				configBtn.Disable()
			}
		} else if v2Run {
			statusLabel.SetText("状态: V2Ray 运行中 | VPN 已停止")
			v2rayBtn.SetText("停止 V2Ray 核心")
			vpnBtn.SetText("启动 VPN")
			if configBtn != nil {
				configBtn.Disable()
			}
		} else if vpnRun {
			statusLabel.SetText("状态: V2Ray 已停止 | VPN 运行中")
			v2rayBtn.SetText("启动 V2Ray 核心")
			vpnBtn.SetText("停止 VPN")
			if configBtn != nil {
				configBtn.Enable()
			}
		} else {
			statusLabel.SetText("状态: 已停止")
			v2rayBtn.SetText("启动 V2Ray 核心")
			vpnBtn.SetText("启动 VPN")
			if configBtn != nil {
				configBtn.Enable()
			}
		}
		// 平台策略：Android 上 VPN 未启动时禁用 v2ray 按钮（必须先启动 VPN）；其他平台保持可用。
		if platform.v2rayDisabledWithoutVpn && !vpnRun {
			v2rayBtn.Disable()
		} else {
			v2rayBtn.Enable()
		}
		statusLabel.Refresh()
		v2rayBtn.Refresh()
		vpnBtn.Refresh()
	}

	// 状态变化回调：在 VPN 状态变化时通过 fyne.Do 刷新 UI 按钮状态。
	// 回调在后台 goroutine 中被调用，必须通过 fyne.Do 包装 UI 更新。
	// Android 不变式：VPN 已停止时核心不得继续运行。系统回收 Service、撤销授权、
	// tun2socks 启动失败等外部终止路径只复位 VPN 状态而不停核心，过去会形成
	// "v2ray 运行中 | VPN 已停止"的状态分裂（核心空转、SOCKS 端口空占）。
	// 在此统一执行：先停核心再刷新 UI，保证标签显示真实终态。回调运行于后台
	// goroutine（notifyStateChange 异步派发），Stop 阻塞不触碰 UI 线程；Stop 幂等，
	// 与 vpnBtn 手动停止路径的强制停核心重复调用无副作用。
	vpnMgr.SetOnStateChange(func() {
		if platform.stopCoreBeforeVpnStop && !vpnMgr.IsRunning() && v2rayMgr.IsRunning() {
			log.Printf("[Dashboard] VPN stopped externally while core running; stopping V2Ray core to keep state consistent")
			if err := v2rayMgr.Stop(); err != nil {
				// 停止失败/超时：核心状态不确定，记录日志供排查（此回调无 UI 上下文）。
				log.Printf("[Dashboard] V2Ray core stop after external VPN stop failed or state uncertain: %v", err)
			}
		}
		fyne.Do(func() {
			updateStatus()
		})
	})

	v2rayBtn = PrimaryButton("启动 V2Ray 核心", func() {
		v2rayBtn.Disable()
		go func() {
			defer fyne.Do(func() {
				v2rayBtn.Enable()
				updateStatus()
			})

			if !v2rayMgr.IsRunning() {
				fyne.Do(func() {
					statusLabel.SetText("状态: V2Ray 启动中...")
				})

				configPath, configBytes, socksPort, err := resolveSharedV2RayConfig(cfg)
				if err != nil {
					fyne.Do(func() {
						dialog.ShowError(err, w)
					})
					return
				}
				// 启动前校验代理凭据：空模板/未填写节点时拦截启动，
				// 引导用户先配置，避免核心连向无效节点或因空值出错。
				if validateErr := core.ValidateProxyConfig(configBytes); validateErr != nil {
					log.Printf("[Dashboard] V2Ray start blocked: %v", validateErr)
					fyne.Do(func() {
						dialog.ShowError(validateErr, w)
					})
					return
				}
				_ = data.SaveConfig("config_save.json", cfg)

				log.Printf("[Dashboard] Starting V2Ray with shared config=%s (socksPort=%d)", configPath, socksPort)
				log.Printf("[Dashboard] Reading config path=%s", configPath)
				err = v2rayMgr.Start(configBytes)
				if err != nil {
					log.Printf("[Dashboard] V2Ray start failed: %v", err)
					fyne.Do(func() {
						dialog.ShowError(err, w)
					})
					return
				}
				flushLogsToUI(true)
				log.Printf("[Dashboard] V2Ray core started successfully.")
			} else {
				fyne.Do(func() {
					statusLabel.SetText("状态: V2Ray 停止中...")
				})
				if err := v2rayMgr.Stop(); err != nil {
					// Close 失败或等待超时：核心可能仍在后台关闭，停止状态不确定。
					// 明确提示用户，不得误报"已停止"。
					log.Printf("[Dashboard] V2Ray core stop failed or state uncertain: %v", err)
					fyne.Do(func() {
						dialog.ShowError(fmt.Errorf("停止状态不确定：停止 V2Ray 核心时出现问题：%v\n核心可能仍在后台关闭，请确认其已完全退出后再重试启动。", err), w)
					})
					return
				}
				flushLogsToUI(true)
				log.Printf("[Dashboard] V2Ray core stopped.")
			}
		}()
	})

	vpnBtn = PrimaryButton("启动 VPN", func() {
		vpnBtn.Disable()
		go func() {
			defer fyne.Do(func() {
				vpnBtn.Enable()
				log.Printf("[Dashboard] VPN button defer: calling updateStatus after StartVPN returned")
				updateStatus()
			})

			defer func() {
				if r := recover(); r != nil {
					log.Printf("[Dashboard] VPN 启动 panic 已恢复: %v\n%s", r, debug.Stack())
					fyne.Do(func() {
						dialog.ShowError(fmt.Errorf("VPN 启动异常: %v", r), w)
					})
				}
			}()

			log.Printf("[Dashboard] VPN button clicked, vpnMgr.IsRunning()=%v", vpnMgr.IsRunning())
			if !vpnMgr.IsRunning() {
				// 平台策略：非 Android（macOS/Windows 系统代理）时，系统代理指向本地 v2ray 端口，
				// 若 v2ray 核心未运行，开启系统代理会导致全部流量黑洞（代理端口无进程监听）。
				// 因此强制要求先启动 V2Ray 核心，再启动 VPN。
				if platform.coreFirstRequired && !v2rayMgr.IsRunning() {
					log.Printf("[Dashboard] VPN start blocked: V2Ray core not running (system proxy requires a live core)")
					fyne.Do(func() {
						dialog.ShowError(fmt.Errorf("请先启动 V2Ray 核心，再启动 VPN（否则系统代理将指向未运行的代理端口，导致无法上网）"), w)
					})
					return
				}

				// Android：启动前先查询系统 VPN 授权状态。
				// - 已授权：直接 StartVPN（Java 侧建立 TUN 并回传 FD）。
				// - 未授权：StartVPN 内部会拉起系统授权弹窗，用户授权后 Java 侧自动启动服务并回传 FD，无需再次点击。
				if platform.android {
					if service.CheckVPNPermission() {
						log.Printf("[Dashboard] Android VPN permission already granted, starting directly")
					} else {
						log.Printf("[Dashboard] Android VPN permission NOT granted, will prompt system authorization dialog")
					}
				}

				fyne.Do(func() {
					statusLabel.SetText("状态: VPN 启动中...")
				})

				configPath, _, socksPort, err := resolveSharedV2RayConfig(cfg)
				if err != nil {
					log.Printf("[Dashboard] Resolve config for VPN warning: %v", err)
				}
				_ = data.SaveConfig("config_save.json", cfg)

				// Android：启动 VPN 前同步代理 APP 白名单（单一事实来源 resolveProxyApps）：
				// 持久化白名单优先、回退 cfg.ProxyApps，始终调用 SetProxyApps（含空列表）
				// 清空 Java 侧可能残留的旧白名单；非 Android 为 no-op（按 APP 代理仅 Android 支持）。
				resolveProxyApps(cfg)

				socksAddr := fmt.Sprintf("127.0.0.1:%d", socksPort)
				log.Printf("[Dashboard] Starting VPN manager with shared config=%s, SOCKS addr=%s", configPath, socksAddr)
				err = vpnMgr.StartVPN(socksAddr)
				if err != nil {
					// 正在启动中（等待系统授权弹窗或 TUN FD）时并发点击会返回 ErrVPNStarting，
					// 此时仅记录日志，不弹错误框，避免误报。
					if errors.Is(err, service.ErrVPNStarting) {
						log.Printf("[Dashboard] VPN already starting (permission dialog pending), ignoring duplicate click")
					} else {
						log.Printf("[Dashboard] VPN start failed: %v", err)
						fyne.Do(func() {
							dialog.ShowError(err, w)
						})
						return
					}
				}
				flushLogsToUI(true)
				log.Printf("[Dashboard] VPN started successfully. vpnMgr.IsRunning()=%v", vpnMgr.IsRunning())
			} else {
				fyne.Do(func() {
					statusLabel.SetText("状态: VPN 停止中...")
				})
				// 平台策略：Android 关闭 VPN 前先强制关闭 v2ray，确保核心不会在 VPN 已停止后继续运行
				if platform.stopCoreBeforeVpnStop && v2rayMgr.IsRunning() {
					log.Printf("[Dashboard] Android: stopping V2Ray before VPN stop")
					if err := v2rayMgr.Stop(); err != nil {
						// 核心停止失败/超时：状态不确定，提示用户但不阻断 VPN 停止流程
						//（阻断会让 VPN 残留运行，风险更高）。
						log.Printf("[Dashboard] V2Ray core stop before VPN stop failed or state uncertain: %v", err)
						fyne.Do(func() {
							dialog.ShowError(fmt.Errorf("停止状态不确定：停止 V2Ray 核心时出现问题：%v\n核心可能仍在后台关闭。", err), w)
						})
					} else {
						log.Printf("[Dashboard] V2Ray core stopped (forced before VPN stop).")
					}
				}
				if err := vpnMgr.StopVPN(); err != nil {
					// 注册表恢复失败：StopVPN 保持 active=true 并保留备份，
					// 用户可重试停止；此处提示错误，不误报"已停止"。
					log.Printf("[Dashboard] VPN stop failed: %v", err)
					fyne.Do(func() {
						dialog.ShowError(err, w)
					})
					return
				}
				log.Printf("[Dashboard] VPN stopped.")
			}
		}()
	})

	// mainContent 保存主面板内容，供设置界面返回时恢复（前向引用占位）。
	var mainContent fyne.CanvasObject

	configBtn = SecondaryButton("设置", func() {
		if v2rayMgr.IsRunning() {
			dialog.ShowInformation("提示", "V2Ray 运行中，无法打开设置", w)
			return
		}
		// 在原窗口内切换到设置界面（不新开窗口）；返回时恢复主面板。
		showSettingsDialog(w, cfg, vpnMgr, func() {
			if mainContent != nil {
				w.SetContent(mainContent)
			}
		})
	})

	updateStatus()

	clearBtn := SecondaryButton("清除日志", func() {
		clearLogQueue()
		v2rayMgr.ClearLogs()
	})

	// 静默运行开关：控制日志输出开启/关闭，降低 Android 耗电与资源消耗。
	// 初始值从持久化配置读取（默认开启，与历史行为一致）。
	// 切换后立即生效：同步到 core/service/jni 内部开关，并持久化到 config_save.json。
	silentCheck := widget.NewCheck("静默运行（关闭日志）", func(checked bool) {
		// checked=true 表示用户选择"静默运行"，即日志关闭。
		logEnabled := !checked
		core.SetLogEnabled(logEnabled)
		cfg.LogEnabled = logEnabled
		if err := data.SaveConfig("config_save.json", cfg); err != nil {
			log.Printf("[Dashboard] 保存日志开关失败: %v", err)
		}
		// 无论开启还是关闭日志，都清空 UI 日志框与内存缓冲：
		// - 关闭时清空：避免残留旧日志造成误解；
		// - 开启时防御性清空：确保重新开启后不会把关闭期间残留的
		//   旧数据（或异步关闭尾部的日志）重新渲染出来。
		clearLogQueue()
		v2rayMgr.ClearLogs()
	})
	silentCheck.SetChecked(!cfg.LogEnabled)

	appVersion := Version
	if app := fyne.CurrentApp(); app != nil {
		if ver := app.Metadata().Version; ver != "" && ver != "0.0.0" {
			appVersion = ver
		}
	}
	if appVersion == "" || appVersion == "0.0.0" {
		appVersion = Version
	}

	// lineSelectReady 标记初始化是否完成：SetSelected 初始化时也会触发 OnChanged，
	// 此时不应执行切换逻辑、更不应弹窗提示。只有用户主动切换线路时才弹窗。
	lineSelectReady := false

	// lineReverting 守护「回退选择」路径：用户取消自定义线路弹窗或优选失败时，
	// 用 SetSelected 回退到旧线路；此时 OnChanged 只同步镜像、不写盘不弹窗，
	// 避免把回退动作误当成一次真实的线路切换。
	var lineReverting bool

	// lineSelect 先声明后赋值：revertLineSelection 闭包需要引用它，
	// 而该闭包定义在 NewSelect 之前（Go 闭包只能引用词法作用域内已声明的变量）。
	var lineSelect *widget.Select

	// revertLineSelection 把下拉框回退到 prev 线路（不触发切换副作用）。
	// 只能在 UI 线程调用（弹窗回调与 fyne.Do 内均满足）。
	revertLineSelection := func(prev string) {
		lineReverting = true
		lineSelect.SetSelected(prev)
		lineReverting = false
	}

	lineSelect = widget.NewSelect([]string{"移动线路", "联通线路", data.CustomLineSelection}, func(s string) {
		if s == "" {
			return
		}
		// 初始化阶段（SetSelected）也会触发 OnChanged，此时不应执行切换逻辑、
		// 更不应弹窗提示。只有用户主动切换线路时才弹窗。
		if !lineSelectReady {
			cfg.LineSelection = s
			return
		}
		if lineReverting {
			// 回退选择（取消/优选失败回退）：仅同步镜像，不写盘、不弹窗。
			cfg.LineSelection = s
			return
		}
		if s == cfg.LineSelection {
			// 选择的线路与当前一致，无需切换，也不弹窗。
			return
		}

		// ---- 自定义线路：弹出 cf-scanner 优选配置，确认后后台扫描 ----
		if s == data.CustomLineSelection {
			prev := cfg.LineSelection
			def := defaultCFScanParams(cfg)
			showCustomLineDialog(w, def, func(ok bool, p cfScanParams) {
				if !ok {
					// 取消：回退到旧线路，不写盘。
					revertLineSelection(prev)
					return
				}
				// 确认：锁定 UI，后台执行优选扫描。
				customLineScanning.Store(true)
				setControlsEnabled(false)
				onLog("开始执行 cf-scanner 优选 IP（自定义线路）...")
				go func() {
					ips, scanErr := runCustomLineScan(context.Background(), p, onLog, onProgress)
					fyne.Do(func() {
						customLineScanning.Store(false)
						if scanErr != nil {
							onLog(fmt.Sprintf("自定义线路优选失败: %v", scanErr))
							dialog.ShowError(fmt.Errorf("cf-scanner 优选 IP 失败：%w", scanErr), w)
							revertLineSelection(prev)
							setControlsEnabled(true)
							return
						}
						if len(ips) == 0 {
							onLog("自定义线路优选结束，但没有 IP 通过测试。")
							dialog.ShowError(errors.New("没有 IP 通过连通性/延迟测试，请调整参数后重试"), w)
							revertLineSelection(prev)
							setControlsEnabled(true)
							return
						}
						// 优选成功：保留「自定义线路」。result/result.json 已由
						// 扫描流程写入（SaveToJSON），SetLineSelectionAndWriteResult
						// 对自定义线路为空操作（data 层守卫），不会用模板覆盖。
						onLog(fmt.Sprintf("自定义线路优选完成，保留 %d 个 IP: %s", len(ips), strings.Join(ips, ", ")))
						cfg.LineSelection = data.CustomLineSelection
						configPath := data.ResolvePath(strings.TrimSpace(cfg.V2RayConfigPath))
						cfg.V2RayConfigPath = configPath
						if wErr := writeGooutLineSelection(configPath, data.CustomLineSelection); wErr != nil {
							log.Printf("[CustomLine] 写入 line_selection 失败 err=%v", wErr)
							dialog.ShowError(fmt.Errorf("写入 line_selection 失败：%w", wErr), w)
						}
						if sErr := data.SaveConfig("config_save.json", cfg); sErr != nil {
							log.Printf("[CustomLine] 保存 config_save.json 失败 err=%v", sErr)
						}
						if rErr := data.SetLineSelectionAndWriteResult(data.CustomLineSelection); rErr != nil {
							log.Printf("[CustomLine] 写入 result.json 失败 err=%v", rErr)
						}
						setControlsEnabled(true)
						dialog.ShowInformation("提示", "已切换线路为「自定义线路」，必须重启 v2ray 才能生效！", w)
					})
				}()
			})
			return
		}

		cfg.LineSelection = s
		configPath := data.ResolvePath(strings.TrimSpace(cfg.V2RayConfigPath))
		cfg.V2RayConfigPath = configPath

		// line_selection 经唯一写入口同步到 goout.json（v2ray 配置），而不是写入 Config 结构。
		// 任何一步失败都记录错误并在 UI 中提示用户，避免静默失败。
		switchErr := writeGooutLineSelection(configPath, s)
		if switchErr == nil {
			if sErr := data.SaveConfig("config_save.json", cfg); sErr != nil {
				log.Printf("[LineSwitch] 保存 config_save.json 失败 err=%v", sErr)
				switchErr = fmt.Errorf("保存 config_save.json 失败: %w", sErr)
			}
		}
		if switchErr == nil {
			if rErr := data.SetLineSelectionAndWriteResult(s); rErr != nil {
				log.Printf("[LineSwitch] 写入 result.json 失败 err=%v", rErr)
				switchErr = fmt.Errorf("写入 result.json 失败: %w", rErr)
			}
		}

		if switchErr != nil {
			dialog.ShowError(fmt.Errorf("切换线路失败：%v", switchErr), w)
			return
		}
		dialog.ShowInformation("提示", "已切换线路为「"+s+"」，必须重启 v2ray 才能生效！", w)
	})
	switch cfg.LineSelection {
	case "联通线路", data.CustomLineSelection:
		lineSelect.SetSelected(cfg.LineSelection)
	default:
		lineSelect.SetSelected("移动线路")
	}
	// 初始化完成后才允许切换逻辑与弹窗提示生效。
	lineSelectReady = true

	// ---- 主题切换：默认明亮，用户可切换明亮/深暗 ----
	// 设计意图：Fyne v2 的亮暗变体由 FYNE_THEME 环境变量驱动，
	// 切换时更新该变量并调用 app.Settings().SetTheme 触发全窗口重绘；
	// 选择持久化到 config_save.json（theme_mode），重启后保持。
	themeSelect := widget.NewSelect([]string{"明亮", "深暗"}, func(s string) {
		if s == "" {
			return
		}
		mode := "light"
		if s == "深暗" {
			mode = "dark"
		}
		if mode == cfg.ThemeMode {
			return // 与当前一致，无需切换
		}
		cfg.ThemeMode = mode
		if err := data.SaveConfig("config_save.json", cfg); err != nil {
			log.Printf("[Theme] 保存主题偏好失败: %v", err)
		}
		// 切换全局主题变体并触发全窗口重绘：
		// SetTheme 会让 Fyne 重新向所有控件请求颜色，自定义主题按新变体返回令牌。
		SetAppThemeDark(mode == "dark")
		if a := fyne.CurrentApp(); a != nil {
			a.Settings().SetTheme(a.Settings().Theme())
		}
	})
	if cfg.ThemeMode == "dark" {
		themeSelect.SetSelected("深暗")
	} else {
		themeSelect.SetSelected("明亮")
	}

	// setControlsEnabled 的实现：锁定/解锁仪表盘全部交互控件。
	// 解锁时按钮状态统一交给 updateStatus 按真实运行状态恢复
	// （v2rayBtn/vpnBtn/configBtn 的启停取决于核心与 VPN 的运行状态）。
	setControlsEnabled = func(enabled bool) {
		if enabled {
			lineSelect.Enable()
			silentCheck.Enable()
			themeSelect.Enable()
			// updateStatus 只修正按钮文字与按运行状态的启停，本身不会
			// Enable 按钮（扫描锁定前按钮从未被它管理过）；这里先统一
			// 恢复可用，再由 updateStatus 按真实运行状态收紧禁用项。
			v2rayBtn.Enable()
			vpnBtn.Enable()
			configBtn.Enable()
			updateStatus()
		} else {
			lineSelect.Disable()
			silentCheck.Disable()
			themeSelect.Disable()
			v2rayBtn.Disable()
			vpnBtn.Disable()
			configBtn.Disable()
		}
	}

	// ---- 视觉重构：卡片化布局（仅改结构，不动业务逻辑）----
	// 设计意图：
	// 1. 标题区独立成卡片，建立页面顶部焦点；
	// 2. 控制区（按钮 + 线路 + 开关 + 主题）合并为一张卡片，减少视觉噪音；
	// 3. 日志区包成卡片面并加内边距，与上方控制区形成清晰边界。

	// 标题卡片：标题保持居中显示，右侧放「帮助」按钮。
	// 居中实现：左侧放置与帮助按钮等宽的透明占位（Spacer），使中间区域
	// 相对卡片左右对称；标题再用 NewCenter 在剩余区域内水平垂直居中，
	// 避免 Border 布局把标题挤向一侧或顶部对齐。
	titleLabel := widget.NewLabelWithStyle(
		fmt.Sprintf("GoOut 控制面板 v%s (内存版)", appVersion),
		fyne.TextAlignCenter,
		fyne.TextStyle{Bold: true},
	)
	// 帮助按钮使用原生按钮：Fyne 原生渲染器自带正确的文字居中测量，
	// 避免自绘控件因估算字宽导致文字偏移。
	helpBtn := SecondaryButton("帮助", func() {
		showHelpPanel(w, func() {
			if mainContent != nil {
				w.SetContent(mainContent)
			}
		})
	})
	helpSize := helpBtn.MinSize()
	titleCard := Card(container.NewBorder(
		nil, nil,
		NewSpacer(helpSize.Width, helpSize.Height),
		helpBtn,
		container.NewCenter(titleLabel),
	))

	// 状态行与主题行同行并列：Border 布局，左侧状态文字、右侧主题下拉框。
	statusThemeRow := container.NewBorder(nil, nil, statusLabel, themeSelect, nil)

	controlCard := Card(container.NewVBox(
		statusThemeRow,
		container.NewHBox(v2rayBtn, vpnBtn, configBtn),
		FormRow("线路选择:", lineSelect),
		SwitchRow("静默运行（关闭日志）", !cfg.LogEnabled, silentCheck.OnChanged),
	))

	// 日志区头部：标题 + 清除按钮一行，置于卡片内顶部。
	logHeader := container.NewBorder(nil, nil, HintText("日志:"), clearBtn, nil)
	// 卡片内用 Border 而非 VBox：VBox 布局只把子控件排到各自 MinSize 高度，
	// scroll（MinSize 高 320）不会随卡片拉伸，底部会留白；Border 把 scroll
	// 作为中心对象填满卡片剩余空间，日志区才能一直延伸到窗口底部。
	logCard := Card(container.NewBorder(logHeader, nil, nil, nil, scroll))

	topContent := PageContainer(titleCard, controlCard)
	// Border 布局：上方控制区固定，下方日志卡片占据剩余空间。
	mainContent = container.NewBorder(topContent, nil, nil, nil, logCard)

	w.SetContent(mainContent)
	w.Resize(fyne.NewSize(450, 650))
}
