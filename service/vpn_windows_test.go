// service/vpn_windows_test.go
//go:build windows

package service

import "testing"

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
