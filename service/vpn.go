// service/vpn.go
package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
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

var (
	serviceLogHookMu     sync.Mutex
	globalServiceLogHook func(string)

	// serviceLogEnabled 是 service 包内部的日志开关副本（atomic.Bool）。
	// 由 core.GetManager 在初始化时通过 SetServiceLogEnabled 同步，
	// 避免 service → core 的循环导入。false 时 emitLog 在源头短路。
	serviceLogEnabled atomic.Bool
)

// SetGlobalServiceLogHook 设置全局服务日志钩子（例如接入 core.V2rayManager.addLog 统一过滤与缓存）
func SetGlobalServiceLogHook(fn func(string)) {
	serviceLogHookMu.Lock()
	globalServiceLogHook = fn
	serviceLogHookMu.Unlock()
}

// SetServiceLogEnabled 同步日志开关到 service 包内部副本。
// 由 core 包在初始化/切换时调用，避免循环导入。
func SetServiceLogEnabled(enabled bool) {
	serviceLogEnabled.Store(enabled)
}

// isServiceLogEnabled 原子读取 service 包内部日志开关。
func isServiceLogEnabled() bool {
	return serviceLogEnabled.Load()
}

// darwinProxyBackup 记录单个网络服务上用户原有的代理配置，
// 用于 StopVPN 时恢复，避免 GoOut 退出后用户手动配置的代理被永久清除。
// 仅 darwin 平台使用（备份/恢复逻辑见 vpn_darwin.go）。
type darwinProxyBackup struct {
	service string
	// 以下字段为备份时的原始状态；nil 表示备份失败（恢复时跳过该项）。
	webEnabled       *bool
	webHost          *string
	webPort          *string
	secureWebEnabled *bool
	secureWebHost    *string
	secureWebPort    *string
	socksEnabled     *bool
	socksHost        *string
	socksPort        *string
	ftpEnabled       *bool
	ftpHost          *string
	ftpPort          *string
}

// VPNServiceManager handles cross-platform VPN/TUN lifecycle and routing configuration.
type VPNServiceManager struct {
	mu         sync.Mutex
	active     bool
	starting   bool
	generation uint64
	tunIP      string
	gateway    string
	socksHost  string
	socksAddr  string
	onLog      func(string)

	// proxyBackups 保存 macOS 路径下启动前各网络服务的原始代理配置，
	// StopVPN 时用于恢复用户手动配置的代理。仅 darwin 平台使用，
	// 元素类型为 darwinProxyBackup（定义于 vpn_darwin.go）。
	proxyBackups []darwinProxyBackup

	// onStateChange 在 active/starting 状态变化时被调用，用于通知 UI 刷新按钮状态。
	// 调用方应在回调内部通过 fyne.Do 包装 UI 更新，避免在后台 goroutine 中直接操作 UI。
	onStateChange func()

	// tunDoneCh 在 Android 路径下由 StartVPN 创建，供 tun2socks 启动 goroutine
	// 完成后回传结果（nil=成功，非 nil=错误）。StartVPN 必须等该通道关闭后
	// 才返回，从而保证 active 反映真实状态，避免 UI 在中间态刷新导致 v2ray 按钮
	// 停留在禁用态。非 Android 平台不使用该字段。
	tunDoneCh chan error
}

// SetOnStateChange 设置状态变化回调。回调在状态变化后被调用，
// 调用方应在回调内部通过 fyne.Do 包装 UI 更新。
func (v *VPNServiceManager) SetOnStateChange(fn func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.onStateChange = fn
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

func NewVPNServiceManager(tunIP, gateway string, onLog func(string)) *VPNServiceManager {
	return &VPNServiceManager{
		tunIP:   tunIP,
		gateway: gateway,
		onLog:   onLog,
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

// emitLog 通过全局日志钩子或 onLog 回调把消息推入统一日志系统与 UI 日志栏。
// 同时保留 Go 标准 log 输出，确保 goout.log 文件仍记录完整日志。
func (v *VPNServiceManager) emitLog(format string, args ...any) {
	// 静默运行：惰性求值——先判断开关，关闭时不做 fmt.Sprintf 格式化、
	// 不写 goout.log、不触发钩子/回调，从源头切断日志产生。
	if !isServiceLogEnabled() {
		return
	}
	msg := fmt.Sprintf(format, args...)
	log.Printf("%s", msg)

	serviceLogHookMu.Lock()
	hook := globalServiceLogHook
	serviceLogHookMu.Unlock()

	if hook != nil {
		hook(msg)
	} else if v.onLog != nil {
		v.onLog(msg)
	}
}
