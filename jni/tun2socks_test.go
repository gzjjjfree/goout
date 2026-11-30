// jni/tun2socks_test.go
package jni

import (
	"runtime"
	"strings"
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

