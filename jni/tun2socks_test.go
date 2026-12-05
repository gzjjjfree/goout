// jni/tun2socks_test.go
package jni

import (
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestInitProxyContext_SetsCancelFunc(t *testing.T) {
	InitProxyContext()
	defer CancelProxyContext()

	proxyMutex.Lock()
	defer proxyMutex.Unlock()
	if proxyCancel == nil {
		t.Errorf("expected proxyCancel to be set after InitProxyContext")
	}
	if proxyCtx == nil {
		t.Errorf("expected proxyCtx to be set after InitProxyContext")
	}
}

func TestInitProxyContext_CancelsPrevious(t *testing.T) {
	InitProxyContext()
	proxyMutex.Lock()
	firstCtx := proxyCtx
	proxyMutex.Unlock()

	InitProxyContext()
	defer CancelProxyContext()

	proxyMutex.Lock()
	defer proxyMutex.Unlock()
	if proxyCancel == nil {
		t.Errorf("expected proxyCancel to be set after second InitProxyContext")
	}
	if proxyCtx == firstCtx {
		t.Errorf("expected proxyCtx to be replaced after second InitProxyContext")
	}
}

func TestCancelProxyContext_ClearsCancelFunc(t *testing.T) {
	InitProxyContext()
	CancelProxyContext()

	proxyMutex.Lock()
	defer proxyMutex.Unlock()
	if proxyCancel != nil {
		t.Errorf("expected proxyCancel to be nil after CancelProxyContext")
	}
}

func TestCancelProxyContext_NilSafe(t *testing.T) {
	// 未初始化时调用 CancelProxyContext 不应 panic
	proxyMutex.Lock()
	proxyCancel = nil
	proxyMutex.Unlock()

	CancelProxyContext() // 不应 panic
}

func TestStartTun2Socks_LinuxStubError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux stub test only runs on linux")
	}

	err := StartTun2Socks(-1, "10.0.0.2", "10.0.0.1", "127.0.0.1:10908")
	if err == nil {
		t.Errorf("expected error on linux with fd=-1, got nil")
	}
	if err != nil && !strings.Contains(err.Error(), "linux tun2socks stub") {
		t.Errorf("expected error to contain 'linux tun2socks stub', got: %v", err)
	}
}

// TestStartTun2Socks_ConcurrentLinuxStub 验证并发调用 StartTun2Socks（Linux stub 路径）
// 不会导致 panic 或数据竞争。engineMu 应串行化所有引擎操作。
func TestStartTun2Socks_ConcurrentLinuxStub(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux stub test only runs on linux")
	}

	var wg sync.WaitGroup
	const goroutines = 8
	errCh := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Linux stub 路径：fd=-1 必然返回 stub 错误，但不应 panic。
			errCh <- StartTun2Socks(-1, "10.0.0.2", "10.0.0.1", "127.0.0.1:10908")
		}()
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err == nil {
			t.Errorf("expected stub error on linux, got nil")
		}
	}
}

// TestStopTun2Socks_Idempotent 验证 StopTun2Socks 在未启动时调用是幂等的（不 panic）。
func TestStopTun2Socks_Idempotent(t *testing.T) {
	// 引擎未运行时调用 Stop 应安全返回。
	StopTun2Socks()
	StopTun2Socks() // 再次调用不应 panic
}

// TestStartStopTun2Socks_Concurrent 验证并发 Start/Stop 不会导致 panic。
// engineMu 串行化保证引擎全局状态不被交错操作破坏。
func TestStartStopTun2Socks_Concurrent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux stub test only runs on linux")
	}

	var wg sync.WaitGroup
	const goroutines = 4
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 并发 Start（stub 路径，必然失败但不 panic）
			_ = StartTun2Socks(-1, "10.0.0.2", "10.0.0.1", "127.0.0.1:10908")
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 并发 Stop（引擎未运行，幂等返回）
			StopTun2Socks()
		}()
	}
	wg.Wait()
}

