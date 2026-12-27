// service/vpn_windows.go
//go:build windows

package service

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	// winProxyRegKey 是 HKCU 下 WinINET 代理设置的注册表路径
	// （golang.org/x/sys/windows/registry 写法，不含 HKCU 前缀）。
	winProxyRegKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

	// winProxyOverrideValue 是 GoOut 启用代理时写入的 ProxyOverride 默认值
	// （环回与私网地址不走代理，与原 PowerShell 实现一致）。
	winProxyOverrideValue = `localhost;127.*;10.*;172.16.*;192.168.*;<local>`
)

// windowsMajor 记录运行时检测到的 Windows 主版本号。
// Windows 10/11 的主版本号均为 10（Win11 内部 build >= 22000）；
// 取值 0 表示检测失败。WinINET 仅在 Windows 10+ 支持 "socks=" 代理前缀语法，
// 因此检测失败会被误判为旧版系统而错误回退到裸 host:port 分支。
var windowsMajor = detectWindowsVersion()

// detectWindowsVersion 通过 ntdll 的 RtlGetVersion 获取真实的操作系统主版本号，
// 不使用受应用清单兼容 shim 影响、可能返回伪造版本号的 kernel32.GetVersionExW。
// 实现委托给 golang.org/x/sys/windows：其 OsVersionInfoEx 与 Win32 真实定义一致
// （DWORD×5 + CsdVersion[128]uint16 + WORD×3 + BYTE×2，共约 284 字节），
// dwOSVersionInfoSize 由 x/sys 按真实 unsafe.Sizeof 设置，避免手写结构体尺寸错误。
func detectWindowsVersion() uint32 {
	info := windows.RtlGetVersion()
	if info.MajorVersion == 0 {
		// 防御性回退：RtlGetNtVersionNumbers 不依赖 OSVERSIONINFOEX 结构布局，
		// 避免版本探测异常时静默返回 0、把 Windows 10/11 误判为旧版系统。
		major, _, _ := windows.RtlGetNtVersionNumbers()
		return major
	}
	return info.MajorVersion
}

// isWindows10OrLater 报告运行时是否检测到 Windows 10 或更高版本。
// 低于 Windows 10 时 WinINET 的 ProxyServer 不支持 "socks=" 前缀，
// 该语法会被静默忽略，导致代理不生效但函数仍返回成功。
func isWindows10OrLater() bool {
	return windowsMajor >= 10
}

// openWinProxyKey 打开 HKCU 下的 WinINET 代理注册表键。
// 写操作（SetStringValue/SetDWordValue/DeleteValue）要求句柄以 SET_VALUE 打开
// （RegSetValueEx/RegDeleteValue 的硬性要求），读操作只需 QUERY_VALUE。
func openWinProxyKey(access uint32) (registry.Key, error) {
	return registry.OpenKey(registry.CURRENT_USER, winProxyRegKey, access)
}

// proxyValueState 表示备份到的单个 HKCU 代理项的原始状态。
type proxyValueState int

const (
	// proxyUnknown 表示读取失败：恢复时跳过该项并告警，避免误删用户手动配置的代理。
	proxyUnknown proxyValueState = iota
	// proxyAbsent 表示原本不存在该值：恢复时删除它，确保停止后不残留 GoOut 写入的地址。
	proxyAbsent
	// proxyPresent 表示原本存在（可能为空字符串）：恢复时写回原值。
	proxyPresent
)

// platformState 是 VPNServiceManager 内嵌的平台专属状态（windows 构建）：
// proxyBackup 保存 StartVPN 覆盖系统代理前的 HKCU 原始设置，StopVPN 据此恢复
// 用户手动配置的代理。读写仅在 StartVPN/StopVPN 持有 proxyMu 期间进行
// （两者全程持 proxyMu），无需额外锁；实例作用域避免跨会话共享全局可变状态。
type platformState struct {
	proxyBackup windowsProxyBackup
}

// windowsProxyBackup 记录 StartVPN 覆盖系统代理前的 HKCU 原始设置，
// StopVPN 据此恢复用户手动配置的代理（对齐 darwin 侧 backupServiceProxy/restoreServiceProxy）。
// 含 ProxyEnable 总开关：用户原本启用代理时 StopVPN 写回原值，而非无条件置 0。
type windowsProxyBackup struct {
	server        string
	override      string
	enable        uint32
	serverState   proxyValueState
	overrideState proxyValueState
	enableState   proxyValueState
}

// readHKStringValue 读取单个字符串型注册表值，并映射为备份状态。
func readHKStringValue(key registry.Key, name string) (string, proxyValueState) {
	val, _, err := key.GetStringValue(name)
	switch {
	case err == nil:
		return val, proxyPresent
	case errors.Is(err, registry.ErrNotExist):
		return "", proxyAbsent
	default:
		// ErrUnexpectedType 等异常：状态未知，恢复时跳过，避免误改用户配置。
		return "", proxyUnknown
	}
}

// readHKDWordValue 读取单个 DWORD 型注册表值（ProxyEnable），并映射为备份状态。
// GetIntegerValue 在值不存在时返回 ErrNotExist，非 DWORD/QWORD 类型返回 ErrUnexpectedType。
func readHKDWordValue(key registry.Key, name string) (uint32, proxyValueState) {
	val, _, err := key.GetIntegerValue(name)
	switch {
	case err == nil:
		// ProxyEnable 按 WinINET 规范恒为 DWORD；QWORD 场景取值截断无实际影响。
		return uint32(val), proxyPresent
	case errors.Is(err, registry.ErrNotExist):
		return 0, proxyAbsent
	default:
		// ErrUnexpectedType 等异常：状态未知，恢复时跳过，避免误改用户配置。
		return 0, proxyUnknown
	}
}

// backupWindowsProxySettings 读取 HKCU 下 ProxyServer / ProxyOverride / ProxyEnable 的原始值。
// 直接走注册表 API（golang.org/x/sys/windows/registry）而不再起一个 powershell：
// 能区分"值不存在"与"读取失败"两种状态，供 StopVPN 决定是删除还是写回原值。
func backupWindowsProxySettings() windowsProxyBackup {
	var b windowsProxyBackup
	key, err := openWinProxyKey(registry.QUERY_VALUE)
	if err != nil {
		// 打开失败：三项均为 proxyUnknown（零值），StopVPN 跳过恢复并告警。
		return b
	}
	defer key.Close()

	b.server, b.serverState = readHKStringValue(key, "ProxyServer")
	b.override, b.overrideState = readHKStringValue(key, "ProxyOverride")
	b.enable, b.enableState = readHKDWordValue(key, "ProxyEnable")
	return b
}

// restoreProxyValue 按备份状态恢复单个 HKCU 代理字符串项（调用方已持有可写句柄）：
//   - proxyPresent：写回用户原有值；
//   - proxyAbsent：删除该值，确保停止后不残留 GoOut 写入的 socks= 地址；
//   - proxyUnknown：跳过并告警，保留注册表现状（备份读取失败时不误删用户配置）。
//
// 返回注册表写入错误，由调用方聚合决定停止失败 / 启动回滚；proxyUnknown 不算错误。
func (v *VPNServiceManager) restoreProxyValue(key registry.Key, name, value string, state proxyValueState) error {
	switch state {
	case proxyPresent:
		return key.SetStringValue(name, value)
	case proxyAbsent:
		// 值本就不存在（或已被删除）时 ErrNotExist 属预期，静默跳过。
		if err := key.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	default:
		v.emitLog("[Windows-SystemProxy] WARNING: original %s was not backed up; leaving registry value unchanged", name)
		return nil
	}
}

// restoreProxyEnable 按备份状态恢复 ProxyEnable 总开关（调用方已持有可写句柄）：
//   - proxyPresent：写回用户原有开关值（可能为 1，即用户原本启用代理）；
//   - proxyAbsent：删除该值，确保停止后不残留 GoOut 写入的开关；
//   - proxyUnknown：跳过并告警，保留注册表现状。
func (v *VPNServiceManager) restoreProxyEnable(key registry.Key, value uint32, state proxyValueState) error {
	switch state {
	case proxyPresent:
		return key.SetDWordValue("ProxyEnable", value)
	case proxyAbsent:
		// 值本就不存在（或已被删除）时 ErrNotExist 属预期，静默跳过。
		if err := key.DeleteValue("ProxyEnable"); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	default:
		v.emitLog("[Windows-SystemProxy] WARNING: original ProxyEnable was not backed up; leaving registry value unchanged")
		return nil
	}
}

// rollbackProxyWrites 在 StartVPN 多步写入失败后按备份回滚全部三个代理值
// （句柄已由调用方以 SET_VALUE 权限持有），并返回包装后的原始失败原因。
// 回滚自身的失败仅告警，不掩盖原始错误。
func (v *VPNServiceManager) rollbackProxyWrites(key registry.Key, failedName string, cause error) error {
	v.emitLog("[Windows-SystemProxy] Failed to set %s: %v; rolling back proxy writes to backed-up state", failedName, cause)
	if err := v.restoreProxyEnable(key, v.proxyBackup.enable, v.proxyBackup.enableState); err != nil {
		v.emitLog("[Windows-SystemProxy] WARNING: rollback ProxyEnable failed: %v", err)
	}
	if err := v.restoreProxyValue(key, "ProxyServer", v.proxyBackup.server, v.proxyBackup.serverState); err != nil {
		v.emitLog("[Windows-SystemProxy] WARNING: rollback ProxyServer failed: %v", err)
	}
	if err := v.restoreProxyValue(key, "ProxyOverride", v.proxyBackup.override, v.proxyBackup.overrideState); err != nil {
		v.emitLog("[Windows-SystemProxy] WARNING: rollback ProxyOverride failed: %v", err)
	}
	return fmt.Errorf("failed to set %s: %w", failedName, cause)
}

// CheckVPNPermission 在 Windows 上恒返回 true（系统代理无需额外授权）。
func CheckVPNPermission() bool {
	return true
}

// SetProxyApps 在 Windows 上为 no-op（按 APP 代理仅 Android 支持）。
func SetProxyApps(packageNames []string) error {
	return nil
}

// GetInstalledApps 在 Windows 上返回空列表。
func GetInstalledApps() ([]InstalledApp, error) {
	return []InstalledApp{}, nil
}

// GetProxyAppsJson 在 Windows 上返回空 JSON 数组（按 APP 代理仅 Android 支持）。
func GetProxyAppsJson() (string, error) {
	return "[]", nil
}

// OpenAppClassification 在 Windows 上为 no-op（按 APP 代理设置界面仅 Android 支持）。
func OpenAppClassification() error {
	return nil
}

// parseLoopbackSocksProxy 解析 WinINET 的 "socks=host:port" ProxyServer 值：
// 主机为环回地址（127.0.0.1/localhost，大小写不敏感）时返回 host 与 port，
// 否则 ok=false。裸 host:port（旧版回退）、非环回主机、缺端口均不匹配，
// 避免误判用户手动的 HTTP 代理。
func parseLoopbackSocksProxy(server string) (host, port string, ok bool) {
	if !strings.HasPrefix(server, "socks=") {
		return "", "", false
	}
	rest := server[len("socks="):]
	h, p, found := strings.Cut(rest, ":")
	if !found {
		return "", "", false
	}
	switch strings.ToLower(h) {
	case "127.0.0.1", "localhost":
		return h, p, true
	}
	return "", "", false
}

// isStaleGoOutProxy 报告 ProxyServer 值是否形似 GoOut 崩溃残留（语法判据：
// "socks=" + 环回主机）。GoOut 在 Windows 10+ 写入 "socks=127.0.0.1:PORT" /
// "socks=localhost:PORT"；若进程崩溃未执行 StopVPN，该值留在注册表且指向已
// 不存在的本地端口，WinINET 会把全部流量发往死端口造成黑洞。
// 注意：用户手动配置的存活环回 socks 代理同样命中该语法，是否真为死代理
// 由调用方经端口活性复查决定（见 cleanStaleGoOutProxy）。
func isStaleGoOutProxy(server string) bool {
	_, _, ok := parseLoopbackSocksProxy(server)
	return ok
}

// portListening 报告 addr 能否在 timeout 内建立 TCP 连接。
// 用于区分"崩溃残留的死端口"与"用户存活的手动代理"。
func portListening(addr string, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// cleanStaleGoOutProxy 在 StartVPN 备份前清除上次崩溃残留的 GoOut 死代理。
// 检测不到残留时为零开销快路径（仅一次注册表读 + 一次环回端口探测）；
// 语法命中后再做端口活性复查：端口仍在监听说明是用户存活的手动 socks 代理，
// 保留不动；仅当端口已死（崩溃残留的典型特征）才经注册表 API 删除
// ProxyServer 并关闭 ProxyEnable，使后续备份捕获"原本不存在"状态，
// StopVPN 恢复逻辑无需特殊分支。失败不阻断启动（残留仍在，下次 Start 重试）。
func (v *VPNServiceManager) cleanStaleGoOutProxy() {
	key, err := openWinProxyKey(registry.QUERY_VALUE)
	if err != nil {
		return
	}
	server, state := readHKStringValue(key, "ProxyServer")
	key.Close()
	if state != proxyPresent {
		return
	}
	host, port, ok := parseLoopbackSocksProxy(server)
	if !ok {
		return
	}
	// 活性复查：端口仍被监听 → 用户存活的手动 socks 代理（如 v2rayN/clash），
	// 不是崩溃残留，保留；端口已死才清理。端口非法时保守视为非残留
	// （GoOut 残留必为合法端口，非法值不可能是其写入的）。
	p, convErr := strconv.Atoi(port)
	if convErr != nil || p <= 0 || p > 65535 {
		return
	}
	dialHost := host
	if strings.EqualFold(host, "localhost") {
		dialHost = "127.0.0.1"
	}
	if portListening(fmt.Sprintf("%s:%d", dialHost, p), 500*time.Millisecond) {
		v.emitLog("[Windows-SystemProxy] ProxyServer %q points to a live loopback port; keeping it (user-configured proxy)", server)
		return
	}

	v.emitLog("[Windows-SystemProxy] Detected stale GoOut proxy residue (%q) from previous crash; cleaning before backup", server)
	wkey, err := openWinProxyKey(registry.SET_VALUE)
	if err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to open proxy registry key for cleanup: %v", err)
		return
	}
	defer wkey.Close()
	if err := wkey.DeleteValue("ProxyServer"); err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to delete stale ProxyServer: %v", err)
	}
	if err := wkey.SetDWordValue("ProxyEnable", 0); err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to disable ProxyEnable after cleanup: %v", err)
	}
}

// StartVPN enables Windows System Proxy pointing to the local SOCKS/HTTP proxy address.
// 全部经 golang.org/x/sys/windows/registry 直接操作 HKCU，不再冷启动 powershell
// 子进程：消除 shell 拼接注入面，且免去 0.5~2s 的进程冷启动开销。
func (v *VPNServiceManager) StartVPN(socksAddr string) error {
	// 整段 "备份 → 写代理" 序列由 proxyMu 串行化，且不持有 v.mu：
	// IsRunning()/updateStatus 仅短暂争锁。
	v.proxyMu.Lock()
	defer v.proxyMu.Unlock()

	v.mu.Lock()
	if v.active {
		v.mu.Unlock()
		return nil
	}
	v.mu.Unlock()

	v.emitLog("[Windows-SystemProxy] Enabling Windows System Proxy: %s", socksAddr)

	// 崩溃恢复：先清除上次异常退出残留的 GoOut 死代理（socks=127.0.0.1:PORT），
	// 使下方备份捕获"原本不存在"状态；否则残留值会被当作"用户原值"备份并在
	// StopVPN 时恢复，永久固化黑洞代理。
	v.cleanStaleGoOutProxy()

	// 覆盖系统代理前备份用户原有设置，StopVPN 据此恢复，避免清除手动配置的代理。
	// 备份失败不阻断启动流程，仅在恢复阶段跳过对应项并告警。
	// v.proxyBackup 的读写由 proxyMu 串行保护（不再依赖持有 v.mu）。
	v.proxyBackup = backupWindowsProxySettings()

	// Windows 10+ 的 WinINET 支持 "socks=" 前缀；旧版会静默忽略该语法，
	// 因此仅在新版系统上使用 socks=，旧版回退为裸 host:port 并记录警告。
	var proxyServerValue string
	if isWindows10OrLater() {
		proxyServerValue = fmt.Sprintf("socks=%s", socksAddr)
	} else {
		warning := "[Windows-SystemProxy] Detected Windows < 10 (major=" +
			fmt.Sprintf("%d", windowsMajor) + "). " +
			"The 'socks=' proxy scheme is not supported before Windows 10 and would be silently ignored. " +
			"Falling back to a plain host:port system proxy; SOCKS routing may not take effect."
		v.emitLog("%s", warning)
		proxyServerValue = socksAddr
		// WinINET 在 Windows < 10 只认裸 host:port（按 HTTP 代理处理）；入站为 socks 时
		// 浏览器发出的 HTTP 请求会被 SOCKS 服务器判为畸形而失败，流量实际不走代理。
		if proto := firstConfiguredInboundProtocol(); proto != "" && proto != "http" {
			v.emitLog("[Windows-SystemProxy] WARNING: inbound protocol %q cannot be routed via WinINET system proxy on Windows < 10; traffic will bypass the proxy. Use an http inbound or upgrade to Windows 10+.", proto)
		}
	}

	isHttp, host, port := CheckHttpInbound(socksAddr)
	if isHttp {
		// 校验 host/port 非空且格式合法，避免构造出无效代理地址。
		if host == "" || port == "" {
			v.emitLog("[Windows-SystemProxy] Invalid HTTP inbound host/port (host=%q port=%q), falling back to SOCKS address", host, port)
		} else {
			proxyServerValue = fmt.Sprintf("%s:%s", host, port)
		}
	}

	// 直接写注册表：ProxyEnable=1、ProxyServer、ProxyOverride。
	// 写句柄需 SET_VALUE 权限（RegSetValueEx 的硬性要求）。
	key, err := openWinProxyKey(registry.SET_VALUE)
	if err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to open proxy registry key: %v", err)
		return fmt.Errorf("failed to open windows proxy registry key: %w", err)
	}
	defer key.Close()

	// 多步写入非原子：任一步失败即按备份回滚已写入项，避免留下半启用状态
	// （如 ProxyEnable=1 但 ProxyServer 仍是用户旧值，或残留 GoOut 地址）。
	if err := key.SetDWordValue("ProxyEnable", 1); err != nil {
		return v.rollbackProxyWrites(key, "ProxyEnable", err)
	}
	if err := key.SetStringValue("ProxyServer", proxyServerValue); err != nil {
		return v.rollbackProxyWrites(key, "ProxyServer", err)
	}
	if err := key.SetStringValue("ProxyOverride", winProxyOverrideValue); err != nil {
		return v.rollbackProxyWrites(key, "ProxyOverride", err)
	}

	// 短临界区提交状态；notifyStateChange 在锁内调用（其回调异步执行，不会死锁）。
	v.mu.Lock()
	v.socksHost = socksAddr
	v.active = true
	v.notifyStateChange()
	v.mu.Unlock()
	v.emitLog("[Windows-SystemProxy] Windows System Proxy enabled successfully.")
	return nil
}

// StopVPN disables Windows System Proxy and restores direct connection.
// 全部经注册表 API 直接操作，不再冷启动 powershell 子进程。
// 注册表恢复失败时向调用方返回错误，并保持 active=true、保留备份供重试：
// 避免 UI 显示"已停止"而系统代理仍指向 GoOut 死端口（流量黑洞）。
func (v *VPNServiceManager) StopVPN() error {
	// 整段 "关代理 → 恢复备份" 序列由 proxyMu 串行化，且不持有 v.mu。
	v.proxyMu.Lock()
	defer v.proxyMu.Unlock()

	v.mu.Lock()
	if !v.active {
		v.mu.Unlock()
		return nil
	}
	v.mu.Unlock()

	v.emitLog("[Windows-SystemProxy] Disabling Windows System Proxy...")

	// 按 StartVPN 前的备份恢复用户原有 ProxyServer / ProxyOverride / ProxyEnable，
	// 避免清除手动配置的代理或残留 GoOut 写入的 socks= 地址。
	// 恢复句柄需 QUERY_VALUE|SET_VALUE（DeleteValue 同样要求 SET_VALUE）。
	// v.proxyBackup 的读写由 proxyMu 串行保护（不再依赖持有 v.mu）。
	key, err := openWinProxyKey(registry.QUERY_VALUE | registry.SET_VALUE)
	if err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to open proxy registry key: %v", err)
		return fmt.Errorf("failed to open windows proxy registry key: %w", err)
	}
	defer key.Close()

	// 恢复顺序：先 ProxyServer / ProxyOverride，最后才动 ProxyEnable 总开关。
	// 开关最后翻转：仅当服务器地址已正确恢复才重新启用用户代理，
	// 避免"开关打开 + ProxyServer 仍指向 GoOut 死端口"的黑洞状态。
	var restoreErrs []error
	if err := v.restoreProxyValue(key, "ProxyServer", v.proxyBackup.server, v.proxyBackup.serverState); err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to restore ProxyServer: %v", err)
		restoreErrs = append(restoreErrs, err)
	}
	if err := v.restoreProxyValue(key, "ProxyOverride", v.proxyBackup.override, v.proxyBackup.overrideState); err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to restore ProxyOverride: %v", err)
		restoreErrs = append(restoreErrs, err)
	}

	// ProxyEnable 按备份写回用户原有开关值（可能为 1）；仅当 ProxyServer 已正确
	// 恢复（present/absent 均算恢复成功，unknown 表示不知用户原服务器地址）时才执行，
	// 否则强制关闭开关，切断指向 GoOut 死端口的流量。
	if len(restoreErrs) == 0 && v.proxyBackup.serverState != proxyUnknown {
		if err := v.restoreProxyEnable(key, v.proxyBackup.enable, v.proxyBackup.enableState); err != nil {
			v.emitLog("[Windows-SystemProxy] Failed to restore ProxyEnable: %v", err)
			restoreErrs = append(restoreErrs, err)
		}
	} else {
		if err := key.SetDWordValue("ProxyEnable", 0); err != nil {
			v.emitLog("[Windows-SystemProxy] Failed to disable ProxyEnable: %v", err)
			restoreErrs = append(restoreErrs, err)
		}
	}

	if len(restoreErrs) > 0 {
		// 注册表恢复失败：保持 active=true 且不清空备份，调用方可重试停止；
		// 避免 UI 显示"已停止"而系统代理仍指向 GoOut 死端口。
		joined := errors.Join(restoreErrs...)
		v.emitLog("[Windows-SystemProxy] ERROR: failed to restore system proxy: %v", joined)
		return fmt.Errorf("failed to restore windows system proxy: %w", joined)
	}

	// 备份已使用完毕即清空（对齐 darwin 侧恢复后置空 proxyBackups）；
	// 下次 StartVPN 会在写入前重新读取当前 HKCU 值，不依赖残留缓存。
	v.proxyBackup = windowsProxyBackup{}

	// 短临界区提交状态；notifyStateChange 在锁内调用（其回调异步执行，不会死锁）。
	v.mu.Lock()
	v.active = false
	v.notifyStateChange()
	v.mu.Unlock()
	v.emitLog("[Windows-SystemProxy] Windows System Proxy disabled successfully.")
	return nil
}
