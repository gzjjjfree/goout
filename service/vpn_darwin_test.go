// service/vpn_darwin_test.go
//go:build darwin

package service

import (
	"testing"
	"time"
)

// TestParseProxyState_Enabled 验证 -getwebproxy/-getsocksfirewallproxy 等输出中
// "Enabled: Yes/Server/Port" 三行被正确解析：备份逻辑据此在 StopVPN 时恢复用户原有代理。
func TestParseProxyState_Enabled(t *testing.T) {
	enabled, host, port := parseProxyState("Enabled: Yes\nServer: proxy.example.com\nPort: 8080")
	if !enabled || host != "proxy.example.com" || port != "8080" {
		t.Fatalf("parseProxyState(enabled) = (%v, %q, %q), want (true, \"proxy.example.com\", \"8080\")", enabled, host, port)
	}
}

// TestParseProxyState_Disabled 验证未配置代理时的典型输出（Enabled: No、Server/Port 为空）：
// 备份应记录 disabled+空值，恢复时仅关 state、不写回任何代理地址。
func TestParseProxyState_Disabled(t *testing.T) {
	enabled, host, port := parseProxyState("Enabled: No\nServer:\nPort:")
	if enabled || host != "" || port != "" {
		t.Fatalf("parseProxyState(disabled) = (%v, %q, %q), want (false, \"\", \"\")", enabled, host, port)
	}
}

// TestParseProxyState_CaseAndWhitespace 验证大小写混排与前后空格不影响解析
// （networksetup 输出格式在不同 macOS 版本间存在大小写/空白差异）。
func TestParseProxyState_CaseAndWhitespace(t *testing.T) {
	enabled, host, port := parseProxyState("  ENABLED: YES  \n  server : 127.0.0.1 \n port: 10908")
	if !enabled || host != "127.0.0.1" || port != "10908" {
		t.Fatalf("parseProxyState(case/whitespace) = (%v, %q, %q), want (true, \"127.0.0.1\", \"10908\")", enabled, host, port)
	}
}

// TestNumPrefixRe 验证服务名解析的两条过滤规则：
//   - 数字序号前缀（如 "1. Wi-Fi"）被剥离；
//   - 正常名称（含内部数字，如 "Thunderbolt 2"）与说明行不受影响。
func TestNumPrefixRe(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"1. Wi-Fi", "Wi-Fi"},
		{"12. Ethernet", "Ethernet"},
		{"Thunderbolt 2", "Thunderbolt 2"},
		{"An asterisk (*) denotes that a network service is disabled.", "An asterisk (*) denotes that a network service is disabled."},
	}
	for _, c := range cases {
		if got := numPrefixRe.ReplaceAllString(c.in, ""); got != c.want {
			t.Errorf("numPrefixRe(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestBoolToOnOff 验证恢复备份时布尔值到 networksetup on/off 参数的映射。
func TestBoolToOnOff(t *testing.T) {
	if boolToOnOff(true) != "on" || boolToOnOff(false) != "off" {
		t.Fatalf("boolToOnOff = (%q, %q), want (\"on\", \"off\")", boolToOnOff(true), boolToOnOff(false))
	}
}

// TestDarwinCmdTimeout 断言 networksetup 调用带超时上限：命令已移出 v.mu 临界区，
// 但仍可能长时间占用 proxyMu，超时兜底避免 UI 按钮长时间处于禁用态。
func TestDarwinCmdTimeout(t *testing.T) {
	if darwinCmdTimeout <= 0 || darwinCmdTimeout > 30*time.Second {
		t.Fatalf("darwinCmdTimeout = %v, want a positive bounded timeout (<= 30s)", darwinCmdTimeout)
	}
}
