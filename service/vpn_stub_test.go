// service/vpn_stub_test.go
//go:build !windows && !android && !darwin

package service

import (
	"runtime"
	"sync"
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

// TestStubStartVPN_Concurrent 验证并发 StartVPN/StopVPN 不会导致 panic 或状态损坏。
// Linux stub 平台上 StartVPN 必然失败（无真实 TUN fd），聚焦于锁与状态机的并发安全。
func TestStubStartVPN_Concurrent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux stub test only runs on linux")
	}

	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)

	var wg sync.WaitGroup
	const goroutines = 8
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 并发 Start：stub 平台必然失败，但不应 panic。
			_ = v.StartVPN("127.0.0.1:10908")
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 并发 Stop：未运行时返回 nil，不应 panic。
			_ = v.StopVPN()
		}()
	}
	wg.Wait()

	// 最终状态应当一致且可安全查询。
	if v.IsRunning() {
		t.Errorf("expected IsRunning=false after concurrent start/stop on stub platform")
	}
	// 再次 Stop 应当幂等。
	if err := v.StopVPN(); err != nil {
		t.Errorf("expected idempotent StopVPN to return nil, got %v", err)
	}
}

// TestStubStopVPN_Concurrent 验证并发 StopVPN 幂等且无数据竞争。
func TestStubStopVPN_Concurrent(t *testing.T) {
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)

	var wg sync.WaitGroup
	const goroutines = 8
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := v.StopVPN(); err != nil {
				t.Errorf("expected nil error from concurrent StopVPN, got %v", err)
			}
		}()
	}
	wg.Wait()

	if v.IsRunning() {
		t.Errorf("expected IsRunning=false after concurrent StopVPN")
	}
}
