// service/vpn.go
package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gzjjjfree/goout/data"
	"github.com/gzjjjfree/goout/util"
)

// ErrVPNStarting 表示 VPN 正在启动中（等待系统授权弹窗或 TUN FD），
// 此时并发调用 StartVPN 会直接返回该错误，避免重复弹框 / 重置 fd 通道。
var ErrVPNStarting = errors.New("vpn starting, please retry after authorization")

// CheckHttpInbound checks if an HTTP inbound is configured in the v2ray config file,
// returning whether it's HTTP, along with the proxy host and port.
//
// 配置文件解析顺序：
//  1. 当前工作目录下的 goout.json（兼容测试与开发场景）；
//  2. data.ResolvePath 解析出的可执行文件目录下的同名文件（生产场景，
//     避免依赖进程 CWD，与配置系统保持一致）。
//
// 注意：config_save.json 是 data.Config 结构（应用偏好），不含 v2ray inbound
// 配置，因此不在此搜索范围内。
func CheckHttpInbound(socksAddr string) (bool, string, string) {
	host := "127.0.0.1"
	port := "10909"
	// 使用 net.SplitHostPort 解析，支持 IPv6 地址（如 "[::1]:10909"）。
	if h, p, err := net.SplitHostPort(socksAddr); err == nil && h != "" && p != "" {
		host = h
		port = p
	}

	isHttp := false
	proxyHost := host
	proxyPort := port

	// 去重：CWD 与可执行目录相同时只读一次。
	seen := make(map[string]bool)
	var configPaths []string
	for _, p := range []string{"goout.json", data.ResolvePath("goout.json")} {
		if !seen[p] {
			seen[p] = true
			configPaths = append(configPaths, p)
		}
	}

	for _, path := range configPaths {
		if content, err := os.ReadFile(path); err == nil {
			var raw map[string]interface{}
			if err := json.Unmarshal(content, &raw); err == nil {
				if inbounds, ok := raw["inbounds"].([]interface{}); ok {
					for _, ib := range inbounds {
						if ibMap, ok := ib.(map[string]interface{}); ok {
							if proto, ok := ibMap["protocol"].(string); ok && proto == "http" {
								isHttp = true
								if p := util.ParsePortToInt(ibMap["port"]); p > 0 {
									proxyPort = fmt.Sprintf("%d", p)
								}
								break
							}
						}
					}
				}
			}
		}
	}
	return isHttp, proxyHost, proxyPort
}

// firstConfiguredInboundProtocol 返回 goout.json（CWD 与可执行目录，搜索顺序同 CheckHttpInbound）
// 中第一个入站的协议（小写），无可用入站时返回 ""。供平台相关警告判断实际生效的入站协议使用。
func firstConfiguredInboundProtocol() string {
	seen := make(map[string]bool)
	for _, path := range []string{"goout.json", data.ResolvePath("goout.json")} {
		if seen[path] {
			continue
		}
		seen[path] = true
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var raw map[string]interface{}
		if json.Unmarshal(content, &raw) != nil {
			continue
		}
		inbounds, ok := raw["inbounds"].([]interface{})
		if !ok {
			continue
		}
		for _, ib := range inbounds {
			entry, ok := ib.(map[string]interface{})
			if !ok {
				continue
			}
			proto, _ := entry["protocol"].(string)
			if trimmed := strings.TrimSpace(proto); trimmed != "" {
				return strings.ToLower(trimmed)
			}
		}
	}
	return ""
}

var (
	// serviceLogEnabled 是 service 包内部的日志开关副本（atomic.Bool）。
	// 由 core.SetLogEnabled / GetManager 初始化时通过 SetServiceLogEnabled 同步，
	// 避免 service → core 的循环导入。false 时 emitLog 在源头短路。
	serviceLogEnabled atomic.Bool
)

// SetServiceLogEnabled 同步日志开关到 service 包内部副本。
// 由 core 包在初始化/切换时调用，避免循环导入。
func SetServiceLogEnabled(enabled bool) {
	serviceLogEnabled.Store(enabled)
}

// isServiceLogEnabled 原子读取 service 包内部日志开关。
func isServiceLogEnabled() bool {
	return serviceLogEnabled.Load()
}

// VPNServiceManager handles cross-platform VPN/TUN lifecycle and routing configuration.
type VPNServiceManager struct {
	mu     sync.Mutex
	active bool

	// proxyMu 串行化 Windows/darwin 的 StartVPN/StopVPN "代理设置序列"：
	// darwin 侧 networksetup 外部命令（每步可达 15s）在此锁内执行但**不持有 v.mu**，
	// 避免长时命令阻塞 IsRunning()/updateStatus() 等 v.mu 上的短临界区；
	// Windows 侧已改为注册表 API 直接操作（无子进程），仍共用此锁串行化备份/写入序列。
	proxyMu sync.Mutex

	starting   bool
	generation uint64
	tunIP      string
	gateway    string
	socksHost  string
	socksAddr  string

	// platformState 承载平台专属状态字段，由各平台文件（vpn_android.go / vpn_darwin.go /
	// vpn_windows.go / vpn_stub.go）分别定义并匿名内嵌：共享代码不访问其内部字段，
	// 平台差异收敛在各自 build-tag 文件中，避免共享结构携带跨平台无关的专属字段。
	platformState

	// onStateChange 在 active/starting 状态变化时被调用，用于通知 UI 刷新按钮状态。
	// 调用方应在回调内部通过 fyne.Do 包装 UI 更新，避免在后台 goroutine 中直接操作 UI。
	onStateChange func()

	// onReadoptCore 在 Android 系统杀死并重建 VpnService（START_STICKY 重投）后、
	// Go 侧自动接管新 TUN fd 时调用：宿主用此回调重拉 v2ray 核心，使隧道恢复后代理
	// 立即可用（tun2socks 拨号的 SOCKS 端口必须有存活监听）。返回错误表示核心无法
	// 启动，Go 侧放弃接管（不启动引擎），保持"已停止"一致终态。未注册时跳过重拉。
	onReadoptCore func() error
}

// SetOnStateChange 设置状态变化回调。回调在状态变化后被调用，
// 调用方应在回调内部通过 fyne.Do 包装 UI 更新。
func (v *VPNServiceManager) SetOnStateChange(fn func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.onStateChange = fn
}

// SetOnReadoptCore 设置系统重建隧道后的核心重拉回调（仅 Android 接管路径使用）。
// 回调运行于后台 goroutine，可安全执行耗时的配置解析与核心启动。
func (v *VPNServiceManager) SetOnReadoptCore(fn func() error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.onReadoptCore = fn
}

// notifyStateChange 在状态变化后调用 onStateChange 回调（若存在）。
// 调用方应在持有 v.mu 的情况下调用，回调内部不应再次获取 v.mu。
// 为避免死锁，回调在锁释放后异步执行：先捕获回调引用与当前 generation，
// 释放锁后再调用。回调携带 generation 信息，UI 侧可据此判断状态是否过期。
func (v *VPNServiceManager) notifyStateChange() {
	if v.onStateChange != nil {
		fn := v.onStateChange
		gen := v.generation
		// 异步执行回调，避免在持锁时调用回调导致死锁
		go func() {
			fn()
			// 注：generation 通过闭包捕获，但当前回调签名不携带参数。
			// UI 侧 updateStatus 会重新读取 IsRunning()，因此 generation
			// 主要用于内部状态一致性检查，不直接传递给回调。
			_ = gen
		}()
	}
}

// bumpGeneration increments the generation counter under lock and returns the
// new value. Every lifecycle transition (start/stop) must call this so that any
// in-flight async operation can detect it is targeting a stale generation.
func (v *VPNServiceManager) bumpGeneration() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.generation++
	return v.generation
}

// isActiveForGeneration reports whether this manager is still active and belongs
// to the given generation token. gen must be a value previously returned by
// generationToken (or bumpGeneration). This guards deferred async state writes
// against a stop-then-start race that would otherwise resurrect `active`.
func (v *VPNServiceManager) isActiveForGeneration(gen uint64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.active && v.generation == gen
}

func NewVPNServiceManager(tunIP, gateway string) *VPNServiceManager {
	return &VPNServiceManager{
		tunIP:   tunIP,
		gateway: gateway,
	}
}

func (v *VPNServiceManager) SetTunIP(tunIP string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.tunIP = tunIP
}

func (v *VPNServiceManager) IsRunning() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.active
}

// emitLog 经 Go 标准 log 输出消息：生产环境由 SetupLogCapture 把标准 log 输出
// 重定向到 core 的 logWriter，统一完成 goout.log 落盘、内存环形缓冲与 UI 回调
// 推送（log.Printf → logWriter.Write → addLog 单管线）。不再经 hook/onLog 二路
// 分发，避免同一消息被重复投递到 UI 与环形缓冲。
func (v *VPNServiceManager) emitLog(format string, args ...any) {
	// 静默运行：惰性求值——先判断开关，关闭时不格式化、不输出日志，从源头切断日志产生。
	if !isServiceLogEnabled() {
		return
	}
	log.Printf(format, args...)
}
