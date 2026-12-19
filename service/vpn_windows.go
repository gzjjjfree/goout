// service/vpn_windows.go
//go:build windows

package service

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	// winProxyRegPath 是 HKCU 下 WinINET 代理设置的注册表路径（PowerShell 写法）。
	winProxyRegPath = `HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	// winProxyRegKey 是同一键在 registry.OpenKey 中使用的路径（不含 HKCU 前缀）。
	winProxyRegKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

	// windowsCmdTimeout 限制单次 powershell 调用的时长：命令虽已移出 v.mu 临界区
	// （proxyMu 串行化），仍可能长时间占用 proxyMu 并拖住调用方 goroutine，
	// 超时兜底避免 UI 按钮长时间处于禁用态（与 darwin 侧一致）。
	windowsCmdTimeout = 15 * time.Second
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

// runHiddenCommand 执行隐藏窗口的命令并返回合并输出，带超时保护。
func runHiddenCommand(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), windowsCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
	}
	return cmd.CombinedOutput()
}

// runHiddenCommandRun 执行隐藏窗口的命令（不捕获输出），带超时保护。
func runHiddenCommandRun(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), windowsCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
	}
	return cmd.Run()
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
type windowsProxyBackup struct {
	server        string
	override      string
	serverState   proxyValueState
	overrideState proxyValueState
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

// backupWindowsProxySettings 读取 HKCU 下 ProxyServer / ProxyOverride 的原始值。
// 直接走注册表 API（golang.org/x/sys/windows/registry）而不再起一个 powershell：
// StartVPN 全程持有 v.mu，避免子进程挂起时把锁一起拖住；同时能区分"值不存在"与
// "读取失败"两种状态，供 StopVPN 决定是删除还是写回原值。
func backupWindowsProxySettings() windowsProxyBackup {
	var b windowsProxyBackup
	key, err := registry.OpenKey(registry.CURRENT_USER, winProxyRegKey, registry.QUERY_VALUE)
	if err != nil {
		// 打开失败：两项均为 proxyUnknown（零值），StopVPN 跳过恢复并告警。
		return b
	}
	defer key.Close()

	b.server, b.serverState = readHKStringValue(key, "ProxyServer")
	b.override, b.overrideState = readHKStringValue(key, "ProxyOverride")
	return b
}

// restoreProxyStatements 按备份状态生成单个 HKCU 代理项的恢复语句。
func (v *VPNServiceManager) restoreProxyStatements(name, value string, state proxyValueState) []string {
	switch state {
	case proxyPresent:
		// 原值来自注册表，属用户可控内容，必须做 PowerShell 单引号转义防注入。
		return []string{fmt.Sprintf("Set-ItemProperty -Path '%s' -Name %s -Value '%s'",
			winProxyRegPath, name, escapePowerShellSingleQuote(value))}
	case proxyAbsent:
		// 原本不存在该值：删除 GoOut 写入的代理串，确保停止后不残留 socks= 地址。
		return []string{fmt.Sprintf("Remove-ItemProperty -Path '%s' -Name %s -ErrorAction SilentlyContinue",
			winProxyRegPath, name)}
	default:
		v.emitLog("[Windows-SystemProxy] WARNING: original %s was not backed up; leaving registry value unchanged", name)
		return nil
	}
}

// escapePowerShellSingleQuote 转义 PowerShell 单引号字符串中的单引号。
// 在 PowerShell 中，单引号字符串内的单引号通过 doubled (”) 表示。
// 此函数用于安全地将用户可控值嵌入 PowerShell -Command 参数字符串。
func escapePowerShellSingleQuote(s string) string {
	return strings.ReplaceAll(s, "'", "''")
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

// isStaleGoOutProxy 报告 ProxyServer 值是否为 GoOut 异常退出后残留的死代理。
// GoOut 在 Windows 10+ 写入 "socks=127.0.0.1:PORT" / "socks=localhost:PORT"；
// 若进程崩溃未执行 StopVPN，该值留在注册表且指向已不存在的本地端口，
// WinINET 会把全部流量发往死端口造成黑洞。用户手动配置 socks= 环回代理极罕见，
// 因此以 "socks=" + 环回主机为启发式判据；裸 host:port（旧版回退）不在此列，
// 避免误删用户手动的 HTTP 代理。
func isStaleGoOutProxy(server string) bool {
	if !strings.HasPrefix(server, "socks=") {
		return false
	}
	rest := server[len("socks="):]
	host, _, ok := strings.Cut(rest, ":")
	if !ok {
		return false
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost":
		return true
	}
	return false
}

// cleanStaleGoOutProxy 在 StartVPN 备份前清除上次崩溃残留的 GoOut 死代理。
// 检测不到残留时为零开销快路径（仅一次注册表读）；检测到则通过 powershell
// 删除 ProxyServer 并关闭 ProxyEnable，使后续备份捕获"原本不存在"状态，
// StopVPN 恢复逻辑无需特殊分支。失败不阻断启动（残留仍在，下次 Start 重试）。
func (v *VPNServiceManager) cleanStaleGoOutProxy() {
	key, err := registry.OpenKey(registry.CURRENT_USER, winProxyRegKey, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	server, state := readHKStringValue(key, "ProxyServer")
	key.Close()
	if state != proxyPresent || !isStaleGoOutProxy(server) {
		return
	}

	v.emitLog("[Windows-SystemProxy] Detected stale GoOut proxy residue (%q) from previous crash; cleaning before backup", server)
	psCmd := strings.Join([]string{
		fmt.Sprintf("Remove-ItemProperty -Path '%s' -Name ProxyServer -ErrorAction SilentlyContinue", winProxyRegPath),
		fmt.Sprintf("Set-ItemProperty -Path '%s' -Name ProxyEnable -Value 0", winProxyRegPath),
	}, "; ")
	if err := runHiddenCommandRun("powershell", "-Command", psCmd); err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to clean stale proxy residue: %v", err)
	}
}

// StartVPN enables Windows System Proxy pointing to the local SOCKS/HTTP proxy address.
func (v *VPNServiceManager) StartVPN(socksAddr string) error {
	// 整段 "备份 → 写代理" 命令序列由 proxyMu 串行化，且不持有 v.mu：
	// powershell（单步可达 15s）不再拖住 v.mu，IsRunning()/updateStatus 仅短暂争锁。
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

	// 对 proxyServerValue 进行 PowerShell 单引号转义，防止命令注入。
	// PowerShell 单引号字符串内的单引号通过 doubled ('') 表示。
	escapedProxy := escapePowerShellSingleQuote(proxyServerValue)
	psCmd := strings.Join([]string{
		fmt.Sprintf("Set-ItemProperty -Path '%s' -Name ProxyEnable -Value 1", winProxyRegPath),
		fmt.Sprintf("Set-ItemProperty -Path '%s' -Name ProxyServer -Value '%s'", winProxyRegPath, escapedProxy),
		fmt.Sprintf("Set-ItemProperty -Path '%s' -Name ProxyOverride -Value 'localhost;127.*;10.*;172.16.*;192.168.*;<local>'", winProxyRegPath),
	}, "; ")

	// 外部命令在不持有 v.mu 的情况下执行（proxyMu 已串行化本序列）。
	err := runHiddenCommandRun("powershell", "-Command", psCmd)
	if err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to set system proxy: %v", err)
		return fmt.Errorf("failed to set windows system proxy: %w", err)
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
func (v *VPNServiceManager) StopVPN() error {
	// 整段 "关代理 → 恢复备份" 命令序列由 proxyMu 串行化，且不持有 v.mu。
	v.proxyMu.Lock()
	defer v.proxyMu.Unlock()

	v.mu.Lock()
	if !v.active {
		v.mu.Unlock()
		return nil
	}
	v.mu.Unlock()

	v.emitLog("[Windows-SystemProxy] Disabling Windows System Proxy...")

	// 关闭代理开关，并按 StartVPN 前的备份恢复用户原有 ProxyServer / ProxyOverride，
	// 避免清除手动配置的代理或残留 GoOut 写入的 socks= 地址。
	// v.proxyBackup 的读写由 proxyMu 串行保护（不再依赖持有 v.mu）。
	stmts := []string{
		fmt.Sprintf("Set-ItemProperty -Path '%s' -Name ProxyEnable -Value 0", winProxyRegPath),
	}
	stmts = append(stmts, v.restoreProxyStatements("ProxyServer", v.proxyBackup.server, v.proxyBackup.serverState)...)
	stmts = append(stmts, v.restoreProxyStatements("ProxyOverride", v.proxyBackup.override, v.proxyBackup.overrideState)...)

	// 外部命令在不持有 v.mu 的情况下执行（proxyMu 已串行化本序列）。
	psCmd := strings.Join(stmts, "; ")
	err := runHiddenCommandRun("powershell", "-Command", psCmd)
	if err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to disable system proxy: %v", err)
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
