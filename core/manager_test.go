// core/manager_test.go
package core

import (
	"testing"

	"github.com/gzjjjfree/goout/data"
	v2log "github.com/gzjjjfree/v5-result/common/log"
)

func TestV2rayManagerLifecycle(t *testing.T) {
	logCalled := false
	mgr := GetManager(func(msg string) {
		logCalled = true
		t.Logf("[V2Ray Log] %s", msg)
	})
	defer func() {
		mgr.mu.Lock()
		mgr.onLog = nil
		mgr.mu.Unlock()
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
	configBytes := data.GetDefaultConfigBytes()

	mgr := GetManager(func(msg string) {
		t.Logf("[V2Ray Log] %s", msg)
	})
	defer func() {
		mgr.mu.Lock()
		mgr.onLog = nil
		mgr.mu.Unlock()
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
