// core/manager_test.go
package core

import (
	"strings"
	"sync"
	"testing"

	"github.com/gzjjjfree/goout/data"
	v2log "github.com/gzjjjfree/v5-result/common/log"
)

// defaultConfigWithPlaceholderID 返回内嵌默认模板并把空 UUID 替换为格式合法的
// 占位 UUID。默认模板刻意不含真实凭据（S1 安全修复），而 v5-result 核心在
// Build 阶段会校验 VLESS UUID 格式，因此测试需要一个占位值来验证核心启动
// 机制本身；占位 UUID 不会被用于任何真实连接。
func defaultConfigWithPlaceholderID() []byte {
	b := data.GetDefaultConfigBytes()
	return []byte(strings.Replace(string(b), `"id": ""`, `"id": "11112222-3333-4444-5555-666677778899"`, 1))
}

func TestV2rayManagerLifecycle(t *testing.T) {
	logCalled := false
	mgr := GetManager(func(msg string) {
		logCalled = true
		t.Logf("[V2Ray Log] %s", msg)
	})
	defer func() {
		// 通过 atomic.Value 清除回调，避免测试间相互干扰。
		mgr.onLogVal.Store(func(string) {})
	}()

	if mgr.IsRunning() {
		t.Errorf("Expected manager to not be running initially")
	}

	// 测试传入非法配置（应当优雅报错，不应导致 Panic 或 UI 崩溃）
	invalidConfig := []byte(`{invalid json}`)
	err := mgr.Start(invalidConfig)
	if err == nil {
		t.Errorf("Expected error when starting with invalid config, got nil")
	}

	if mgr.IsRunning() {
		t.Errorf("Expected manager to not be running after failed start")
	}

	// 测试 CheckConfig
	checkErr := mgr.CheckConfig(invalidConfig)
	if checkErr == nil {
		t.Errorf("Expected error when checking invalid config, got nil")
	}

	t.Logf("Log callback successfully verified, received logs: %v", logCalled)
}

func TestV2rayManagerWithDefaultConfigAndGeosite(t *testing.T) {
	configBytes := defaultConfigWithPlaceholderID()

	mgr := GetManager(func(msg string) {
		t.Logf("[V2Ray Log] %s", msg)
	})
	defer func() {
		// 通过 atomic.Value 清除回调，避免测试间相互干扰。
		mgr.onLogVal.Store(func(string) {})
	}()

	// 测试 CheckConfig (合法默认配置)
	if checkErr := mgr.CheckConfig(configBytes); checkErr != nil {
		t.Errorf("Failed to check valid default config: %v", checkErr)
	}

	err := mgr.Start(configBytes)
	if err != nil {
		t.Fatalf("Failed to start v2ray with default config (geosite test): %v", err)
	}

	if !mgr.IsRunning() {
		t.Errorf("Expected manager to be running")
	}

	err = mgr.Stop()
	if err != nil {
		t.Errorf("Failed to stop manager: %v", err)
	}

	if mgr.IsRunning() {
		t.Errorf("Expected manager to not be running after stop")
	}
}

// TestAccessMessageFiltering 验证 uiLogHandler 只放行 AccessMessage，过滤 GeneralMessage。
func TestAccessMessageFiltering(t *testing.T) {
	// 确保日志开关开启，否则 handler 会在入口短路。
	SetLogEnabled(true)
	defer SetLogEnabled(false)

	var received []string
	h := &uiLogHandler{onLog: func(msg string) { received = append(received, msg) }}

	// AccessMessage 应当被放行。
	h.Handle(&v2log.AccessMessage{
		From:   "10.0.0.2:12345",
		To:     "example.com:443",
		Status: v2log.AccessAccepted,
		Detour: "main->backup",
	})
	if len(received) != 1 {
		t.Errorf("Expected AccessMessage to be passed through, got %d messages (%v)", len(received), received)
	}

	// GeneralMessage 应当被过滤。
	h.Handle(&v2log.GeneralMessage{Severity: v2log.Severity_Info, Content: "diagnostic info"})
	if len(received) != 1 {
		t.Errorf("Expected GeneralMessage to be filtered out, got %d messages (%v)", len(received), received)
	}

	// nil 消息应当被安全忽略。
	h.Handle(nil)
	if len(received) != 1 {
		t.Errorf("Expected nil message to be ignored, got %d messages (%v)", len(received), received)
	}
}

// TestV2rayManager_ConcurrentStartStop 验证并发 Start/Stop 不会导致 panic 或状态损坏。
// 使用非法配置（启动必然失败）避免真实启动 V2Ray 核心，聚焦于锁与状态机的并发安全。
func TestV2rayManager_ConcurrentStartStop(t *testing.T) {
	mgr := GetManager(func(msg string) {})
	defer func() {
		mgr.onLogVal.Store(func(string) {})
	}()

	invalidConfig := []byte(`{invalid json}`)

	var wg sync.WaitGroup
	const goroutines = 8
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 并发 Start：非法配置会失败，但不应 panic。
			_ = mgr.Start(invalidConfig)
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 并发 Stop：未运行时返回 nil，不应 panic。
			_ = mgr.Stop()
		}()
	}
	wg.Wait()

	// 最终状态应当一致且可安全查询。
	if mgr.IsRunning() {
		// 所有 Start 都因非法配置失败，最终不应处于运行状态。
		t.Errorf("expected manager not running after concurrent start/stop with invalid config")
	}
	// 再次 Stop 应当幂等。
	if err := mgr.Stop(); err != nil {
		t.Errorf("expected idempotent Stop to return nil, got %v", err)
	}
}

// TestV2rayManager_ConcurrentCheckConfig 验证并发 CheckConfig 不会导致 panic 或数据竞争。
func TestV2rayManager_ConcurrentCheckConfig(t *testing.T) {
	mgr := GetManager(func(msg string) {})
	defer func() {
		mgr.onLogVal.Store(func(string) {})
	}()

	invalidConfig := []byte(`{invalid json}`)
	validConfig := defaultConfigWithPlaceholderID()

	var wg sync.WaitGroup
	const goroutines = 4
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 非法配置：期望报错但不 panic。
			if err := mgr.CheckConfig(invalidConfig); err == nil {
				t.Errorf("expected error for invalid config")
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			// 合法配置：期望通过（checkMu 串行化，避免并发启动核心实例）。
			if err := mgr.CheckConfig(validConfig); err != nil {
				t.Errorf("expected no error for valid config: %v", err)
			}
		}()
	}
	wg.Wait()
}
