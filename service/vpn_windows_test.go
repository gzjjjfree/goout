// service/vpn_windows_test.go
//go:build windows

package service

import (
	"strings"
	"testing"
	"time"
)

// TestDetectWindowsVersion 断言在 Windows 10/11 上检测到的主版本号必须为 10。
// Win10 与 Win11 均报告 MajorVersion==10（Win11 内部 build >= 22000）。
// 若 RtlGetVersion 探测失败，windowsMajor 会是 0，导致所有 Windows 10/11
// 误走裸 host:port 回退分支，被 WinINET 当作 HTTP 代理而非 SOCKS 解析。
func TestDetectWindowsVersion(t *testing.T) {
	if windowsMajor != 10 {
		t.Fatalf("windowsMajor = %d, want 10 on Windows 10/11 (0 表示 RtlGetVersion 探测失败)", windowsMajor)
	}
}

// TestIsWindows10OrLater 验证 StartVPN 的版本分支判定：
// 本测试仅在 Win10+ 上运行，必须返回 true 并走 "socks=" 前缀分支。
func TestIsWindows10OrLater(t *testing.T) {
	if !isWindows10OrLater() {
		t.Fatalf("isWindows10OrLater() = false (windowsMajor=%d), want true on Windows 10/11", windowsMajor)
	}
}

// TestRestoreProxyStatements 验证 StopVPN 按备份状态生成恢复语句：
//   - proxyPresent：写回用户原有值，且单引号必须被转义（防 PowerShell 注入）；
//   - proxyAbsent：删除该值，避免残留 GoOut 写入的 socks= 地址；
//   - proxyUnknown：不生成任何语句，保留注册表现状（备份读取失败时不误删用户配置）。
func TestRestoreProxyStatements(t *testing.T) {
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1")

	present := v.restoreProxyStatements("ProxyServer", "proxy.example.com:8080", proxyPresent)
	if len(present) != 1 ||
		!strings.Contains(present[0], "-Name ProxyServer") ||
		!strings.Contains(present[0], "Set-ItemProperty") ||
		!strings.Contains(present[0], "proxy.example.com:8080") {
		t.Fatalf("proxyPresent statements = %#v, want single Set-ItemProperty restoring the backed-up value", present)
	}

	quoted := v.restoreProxyStatements("ProxyServer", "ho'st:1", proxyPresent)
	if len(quoted) != 1 || !strings.Contains(quoted[0], "ho''st:1") {
		t.Fatalf("proxyPresent with quote = %#v, want single quote doubled for PowerShell escaping", quoted)
	}

	absent := v.restoreProxyStatements("ProxyOverride", "", proxyAbsent)
	if len(absent) != 1 ||
		!strings.Contains(absent[0], "Remove-ItemProperty") ||
		!strings.Contains(absent[0], "-Name ProxyOverride") {
		t.Fatalf("proxyAbsent statements = %#v, want Remove-ItemProperty clearing the value GoOut created", absent)
	}

	if got := v.restoreProxyStatements("ProxyServer", "", proxyUnknown); len(got) != 0 {
		t.Fatalf("proxyUnknown statements = %#v, want no statement so the registry value is left unchanged", got)
	}
}

// TestBackupWindowsProxySettingsState 验证备份读取 HKCU 实际值时的状态映射：
// 仅断言状态合法且与取值自洽（proxyAbsent 必须为空串），不假设用户的具体代理配置。
func TestBackupWindowsProxySettingsState(t *testing.T) {
	b := backupWindowsProxySettings()

	for _, item := range []struct {
		name  string
		value string
		state proxyValueState
	}{
		{"ProxyServer", b.server, b.serverState},
		{"ProxyOverride", b.override, b.overrideState},
	} {
		switch item.state {
		case proxyPresent, proxyAbsent, proxyUnknown:
		default:
			t.Fatalf("%s state = %d, want a valid proxyValueState", item.name, item.state)
		}
		if item.state == proxyAbsent && item.value != "" {
			t.Fatalf("%s absent backup carried value %q, want empty string", item.name, item.value)
		}
	}
}

// TestWindowsCmdTimeout 断言 powershell 调用带超时上限：命令已移出 v.mu 临界区，
// 但仍可能长时间占用 proxyMu，超时兜底避免 UI 按钮长时间处于禁用态。
func TestWindowsCmdTimeout(t *testing.T) {
	if windowsCmdTimeout <= 0 || windowsCmdTimeout > 30*time.Second {
		t.Fatalf("windowsCmdTimeout = %v, want a positive bounded timeout (<= 30s)", windowsCmdTimeout)
	}
}
