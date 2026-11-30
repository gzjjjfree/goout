// service/vpn_stub_test.go
//go:build !windows && !android && !darwin

package service

import (
	"runtime"
	"testing"
)

func TestStubStartVPN_LinuxStubError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux stub test only runs on linux")
	}

	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)
	err := v.StartVPN("127.0.0.1:10908")
	if err == nil {
		t.Errorf("expected error on linux stub StartVPN, got nil")
	}
	if v.IsRunning() {
		t.Errorf("expected IsRunning=false after failed StartVPN")
	}
}

func TestStubStopVPN_NotRunning(t *testing.T) {
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)
	err := v.StopVPN()
	if err != nil {
		t.Errorf("expected nil error when stopping non-running VPN, got %v", err)
	}
	if v.IsRunning() {
		t.Errorf("expected IsRunning=false")
	}
}

func TestStubStartVPN_Idempotent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux stub test only runs on linux")
	}

	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)
	// 第一次 StartVPN 失败（Linux stub），active 保持 false
	_ = v.StartVPN("127.0.0.1:10908")
	// 第二次调用应返回 nil（因为 active 仍为 false，会再次尝试并失败）
	// 但由于 active 为 false，它会再次调用 StartTun2Socks 并返回错误
	err := v.StartVPN("127.0.0.1:10908")
	if err == nil {
		t.Errorf("expected error on second StartVPN attempt, got nil")
	}
}