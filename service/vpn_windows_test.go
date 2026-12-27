// service/vpn_windows_test.go
//go:build windows

package service

import (
	"errors"
	"net"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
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

// TestIsStaleGoOutProxy 验证崩溃残留死代理的语法判据：
// 仅 "socks=" + 环回主机（127.0.0.1/localhost，大小写不敏感）命中；
// 裸 host:port（旧版回退）、非环回主机、缺端口、其他 scheme 均不命中，
// 避免误判用户手动的 HTTP 代理。命中后是否真为死代理由 cleanStaleGoOutProxy
// 的端口活性复查决定（见 TestPortListening）。
func TestIsStaleGoOutProxy(t *testing.T) {
	cases := []struct {
		server string
		want   bool
	}{
		{"socks=127.0.0.1:108080", true},
		{"socks=localhost:108080", true},
		{"socks=LOCALHOST:108080", true},
		{"socks=10.0.0.2:108080", false},
		{"127.0.0.1:108080", false},
		{"socks=127.0.0.1", false},
		{"socks=", false},
		{"", false},
		{"http=proxy.example.com:8080", false},
	}
	for _, c := range cases {
		if got := isStaleGoOutProxy(c.server); got != c.want {
			t.Errorf("isStaleGoOutProxy(%q) = %v, want %v", c.server, got, c.want)
		}
	}
}

// TestPortListening 验证 cleanStaleGoOutProxy 活性复查的基础原语：
// 有本地监听器的端口必须判定为存活；非法地址返回 false 而不 panic。
func TestPortListening(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen on loopback (restricted environment?): %v", err)
	}
	defer ln.Close()

	addr := ln.Addr().String()
	if !portListening(addr, 2*time.Second) {
		t.Errorf("portListening(%q) = false, want true for a live listener", addr)
	}
	if portListening("127.0.0.1:notaport", 2*time.Second) {
		t.Errorf("portListening with invalid address = true, want false")
	}
}

// TestRestoreProxyValue 在 HKCU 下的临时测试键上验证 StopVPN 的恢复语义：
//   - proxyPresent：写回用户原有值；
//   - proxyAbsent：删除该值，避免残留 GoOut 写入的 socks= 地址；
//   - proxyUnknown：不改动注册表（备份读取失败时不误删用户配置）。
func TestRestoreProxyValue(t *testing.T) {
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1")

	const testKeyPath = `Software\GoOutRestoreProxyTest`
	key, _, err := registry.CreateKey(registry.CURRENT_USER, testKeyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Skipf("cannot create test registry key (restricted environment?): %v", err)
	}
	defer func() {
		key.Close()
		registry.DeleteKey(registry.CURRENT_USER, testKeyPath)
	}()

	// proxyPresent：写回备份的原值。
	if err := key.SetStringValue("ProxyServer", "old-user-value:8080"); err != nil {
		t.Fatalf("seed ProxyServer: %v", err)
	}
	if err := v.restoreProxyValue(key, "ProxyServer", "restored:1", proxyPresent); err != nil {
		t.Fatalf("restoreProxyValue(proxyPresent) = %v, want nil", err)
	}
	got, _, err := key.GetStringValue("ProxyServer")
	if err != nil || got != "restored:1" {
		t.Fatalf("ProxyServer after proxyPresent restore = %q (err=%v), want %q", got, err, "restored:1")
	}

	// proxyAbsent：删除该值（GoOut 写入的地址不应残留）。
	if err := key.SetStringValue("ProxyOverride", "socks=127.0.0.1:1"); err != nil {
		t.Fatalf("seed ProxyOverride: %v", err)
	}
	if err := v.restoreProxyValue(key, "ProxyOverride", "", proxyAbsent); err != nil {
		t.Fatalf("restoreProxyValue(proxyAbsent) = %v, want nil", err)
	}
	if _, _, err := key.GetStringValue("ProxyOverride"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("ProxyOverride after proxyAbsent restore: err=%v, want registry.ErrNotExist", err)
	}

	// proxyUnknown：保持注册表现状，不做任何写/删。
	if err := v.restoreProxyValue(key, "ProxyServer", "", proxyUnknown); err != nil {
		t.Fatalf("restoreProxyValue(proxyUnknown) = %v, want nil", err)
	}
	got, _, err = key.GetStringValue("ProxyServer")
	if err != nil || got != "restored:1" {
		t.Fatalf("ProxyServer after proxyUnknown = %q (err=%v), want unchanged %q", got, err, "restored:1")
	}

	// ProxyEnable（DWORD）恢复语义与字符串项一致：present 写回 / absent 删除 / unknown 不改动。
	if err := key.SetDWordValue("ProxyEnable", 1); err != nil {
		t.Fatalf("seed ProxyEnable: %v", err)
	}
	if err := v.restoreProxyEnable(key, 0, proxyPresent); err != nil {
		t.Fatalf("restoreProxyEnable(proxyPresent) = %v, want nil", err)
	}
	if enable, _, err := key.GetIntegerValue("ProxyEnable"); err != nil || enable != 0 {
		t.Fatalf("ProxyEnable after proxyPresent restore = %d (err=%v), want 0", enable, err)
	}
	if err := v.restoreProxyEnable(key, 0, proxyAbsent); err != nil {
		t.Fatalf("restoreProxyEnable(proxyAbsent) = %v, want nil", err)
	}
	if _, _, err := key.GetIntegerValue("ProxyEnable"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("ProxyEnable after proxyAbsent restore: err=%v, want registry.ErrNotExist", err)
	}
	if err := v.restoreProxyEnable(key, 1, proxyUnknown); err != nil {
		t.Fatalf("restoreProxyEnable(proxyUnknown) = %v, want nil", err)
	}
	if _, _, err := key.GetIntegerValue("ProxyEnable"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("ProxyEnable after proxyUnknown restore: err=%v, want still ErrNotExist (unchanged)", err)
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

	// ProxyEnable（DWORD）状态同样必须合法；absent 时取值必须为 0。
	switch b.enableState {
	case proxyPresent, proxyAbsent, proxyUnknown:
	default:
		t.Fatalf("ProxyEnable state = %d, want a valid proxyValueState", b.enableState)
	}
	if b.enableState == proxyAbsent && b.enable != 0 {
		t.Fatalf("ProxyEnable absent backup carried value %d, want 0", b.enable)
	}
}
