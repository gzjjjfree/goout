// service/vpn_windows.go
//go:build windows

package service

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

// windowsMajor 记录运行时检测到的 Windows 主版本号。
// Windows 10/11 的主版本号均为 10；低于 10 表示旧版系统，
// 其 WinINET 不支持 "socks=" 代理前缀语法（仅 Windows 10+ 支持）。
var windowsMajor = detectWindowsVersion()

// detectWindowsVersion 通过 ntdll.RtlGetVersion 获取准确的操作系统主版本号。
// 不使用已废弃且受应用清单兼容 shim 影响的 kernel32.GetVersionExW，
// 以便在 Windows 8.1 及更新版本上均返回真实主版本号。
func detectWindowsVersion() uint32 {
	ntdll, err := syscall.LoadLibrary("ntdll.dll")
	if err != nil {
		return 0
	}
	defer syscall.FreeLibrary(ntdll)

	rtlGetVersion, err := syscall.GetProcAddress(ntdll, "RtlGetVersion")
	if err != nil {
		return 0
	}

	// OSVERSIONINFOEXW: dwMajorVersion(4) dwMinorVersion(8) dwBuildNumber(12)
	var info struct {
		dwLength       uint32
		dwMajorVersion uint32
		dwMinorVersion uint32
		dwBuildNumber  uint32
		dwPlatformId   uint32
		cszServicePack [152]uint16 // wServicePackMajor/Minor + cszSpString(W)
	}
	info.dwLength = uint32(unsafe.Sizeof(info))

	const statusSuccess = 0
	rc, _, _ := syscall.Syscall(uintptr(rtlGetVersion), 1,
		uintptr(unsafe.Pointer(&info)), 0, 0)
	if rc != statusSuccess {
		return 0
	}
	return info.dwMajorVersion
}

// isWindows10OrLater 报告运行时是否检测到 Windows 10 或更高版本。
// 低于 Windows 10 时 WinINET 的 ProxyServer 不支持 "socks=" 前缀，
// 该语法会被静默忽略，导致代理不生效但函数仍返回成功。
func isWindows10OrLater() bool {
	return windowsMajor >= 10
}

func runHiddenCommand(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
	}
	return cmd.CombinedOutput()
}

func runHiddenCommandRun(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
	}
	return cmd.Run()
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

// StartVPN enables Windows System Proxy pointing to the local SOCKS/HTTP proxy address.
func (v *VPNServiceManager) StartVPN(socksAddr string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.active {
		return nil
	}

	v.emitLog("[Windows-SystemProxy] Enabling Windows System Proxy: %s", socksAddr)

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
		v.emitLog(warning)
		proxyServerValue = socksAddr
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
	psCmd := fmt.Sprintf(
		"Set-ItemProperty -Path 'HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings' -Name ProxyEnable -Value 1; "+
			"Set-ItemProperty -Path 'HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings' -Name ProxyServer -Value '%s'; "+
			"Set-ItemProperty -Path 'HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings' -Name ProxyOverride -Value 'localhost;127.*;10.*;172.16.*;192.168.*;<local>'",
		escapedProxy,
	)

	err := runHiddenCommandRun("powershell", "-Command", psCmd)
	if err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to set system proxy: %v", err)
		return fmt.Errorf("failed to set windows system proxy: %w", err)
	}

	v.socksHost = socksAddr
	v.active = true
	v.notifyStateChange()
	v.emitLog("[Windows-SystemProxy] Windows System Proxy enabled successfully.")
	return nil
}

// StopVPN disables Windows System Proxy and restores direct connection.
func (v *VPNServiceManager) StopVPN() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if !v.active {
		return nil
	}

	v.emitLog("[Windows-SystemProxy] Disabling Windows System Proxy...")

	// StopVPN 的命令不包含用户可控值，无需转义。
	// 若未来需要添加动态参数，请使用 escapePowerShellSingleQuote() 进行转义。
	psCmd := "Set-ItemProperty -Path 'HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings' -Name ProxyEnable -Value 0"
	err := runHiddenCommandRun("powershell", "-Command", psCmd)
	if err != nil {
		v.emitLog("[Windows-SystemProxy] Failed to disable system proxy: %v", err)
	}

	v.active = false
	v.notifyStateChange()
	v.emitLog("[Windows-SystemProxy] Windows System Proxy disabled successfully.")
	return nil
}
