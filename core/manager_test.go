// core/manager_test.go
package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gzjjjfree/goout/data"
	v2core "github.com/gzjjjfree/v5-result"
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

// TestV2rayManager_ConcurrentStartGuard 验证 Start 的 check-and-set 防重入：
// 首个 Start 进入实例创建流程（starting=true）期间，其余并发调用必须立即得到
// ErrStartInProgress，而不是各自创建实例造成双实例/引用覆盖；失败后状态复位，
// 后续 Start 仍可再次通过检查进入创建流程（允许重试）。通过注入受控的
// startV2rayInstance 实现确定性验证，不依赖真实 v5-result 核心的启动时序。
func TestV2rayManager_ConcurrentStartGuard(t *testing.T) {
	mgr := GetManager(func(msg string) {})
	defer func() {
		mgr.onLogVal.Store(func(string) {})
	}()

	orig := startV2rayInstance
	release := make(chan struct{})
	startedCh := make(chan struct{})
	var createMu sync.Mutex
	createdCount := 0
	firstNotified := false
	startV2rayInstance = func(ctx context.Context, cfg []byte, timeout time.Duration) (*v2core.Instance, error) {
		createMu.Lock()
		createdCount++
		isFirst := createdCount == 1 && !firstNotified
		if isFirst {
			firstNotified = true
		}
		createMu.Unlock()
		if isFirst {
			close(startedCh)
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, fmt.Errorf("injected start failure")
	}
	defer func() { startV2rayInstance = orig }()

	const goroutines = 6
	errCh := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		go func() { errCh <- mgr.Start([]byte(`{}`)) }()
	}

	// 等待首个 Start 通过 check-and-set 并进入实例创建入口（starting 已置位）。
	select {
	case <-startedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("first Start never reached the instance creation entry")
	}

	// 其余并发调用必须立即返回 ErrStartInProgress，不得阻塞或各自创建实例。
	for i := 1; i < goroutines; i++ {
		select {
		case err := <-errCh:
			if !errors.Is(err, ErrStartInProgress) {
				t.Errorf("concurrent Start #%d: expected ErrStartInProgress, got %v", i, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("concurrent Start #%d blocked instead of returning immediately", i)
		}
	}

	close(release)
	// 首个调用最终以注入错误失败；必须走"failed to start"复位路径。
	err := <-errCh
	if err == nil || !strings.Contains(err.Error(), "failed to start v2ray in-memory instance") {
		t.Errorf("first Start: expected wrapped start failure, got %v", err)
	}

	createMu.Lock()
	count := createdCount
	createMu.Unlock()
	if count != 1 {
		t.Errorf("expected exactly 1 instance creation attempt during concurrent starts, got %d", count)
	}

	mgr.mu.Lock()
	starting := mgr.starting
	isRunning := mgr.isRunning
	mgr.mu.Unlock()
	if starting || isRunning {
		t.Errorf("after failed start expected starting=false and isRunning=false, got starting=%v isRunning=%v", starting, isRunning)
	}

	// 失败复位后重试：新的 Start 应能再次通过 check-and-set 进入创建流程。
	if err := mgr.Start([]byte(`{}`)); err == nil {
		t.Errorf("expected injected start failure on retry, got nil")
	}
	createMu.Lock()
	count = createdCount
	createMu.Unlock()
	if count != 2 {
		t.Errorf("expected retry to pass the gate and reach creation again, createdCount=%d", count)
	}
}

// TestV2rayManager_StopDuringStartCancelsCtx 验证启动窗口到达的 Stop 会取消
// in-flight 启动 ctx：首个 Start 感知取消后立即失败复位，不会产生运行态实例；
// Stop 本身保持幂等返回 nil。
func TestV2rayManager_StopDuringStartCancelsCtx(t *testing.T) {
	mgr := GetManager(func(msg string) {})
	defer func() {
		mgr.onLogVal.Store(func(string) {})
	}()

	orig := startV2rayInstance
	startedCh := make(chan struct{})
	var createOnce sync.Once
	startV2rayInstance = func(ctx context.Context, cfg []byte, timeout time.Duration) (*v2core.Instance, error) {
		createOnce.Do(func() { close(startedCh) })
		<-ctx.Done()
		return nil, ctx.Err()
	}
	defer func() { startV2rayInstance = orig }()

	errCh := make(chan error, 1)
	go func() { errCh <- mgr.Start([]byte(`{}`)) }()

	select {
	case <-startedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("first Start never reached the instance creation entry")
	}

	if err := mgr.Stop(); err != nil {
		t.Errorf("expected Stop during start to return nil, got %v", err)
	}

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected in-flight Start to fail after concurrent Stop cancelled ctx")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("in-flight Start did not return after Stop cancelled its ctx")
	}

	if mgr.IsRunning() {
		t.Errorf("expected manager not running after Stop-during-start")
	}
	mgr.mu.Lock()
	starting := mgr.starting
	mgr.mu.Unlock()
	if starting {
		t.Errorf("expected starting=false after aborted start (retry must be possible)")
	}
}

// TestLogWriter_WriteFailureRecorded 验证日志文件写入失败不再被静默忽略：
// 失败状态被记录（writeErrCount / lastWriteErr）、告警按限速输出到 logErrOutput、
// 失败字节不计入轮转计数，且首次成功写入清除失败状态。
func TestLogWriter_WriteFailureRecorded(t *testing.T) {
	SetLogEnabled(true)
	defer SetLogEnabled(false)

	// 注入告警输出目标，避免污染测试进程 stderr；测试结束后恢复。
	origOut := logErrOutput
	var buf bytes.Buffer
	logErrOutput = &buf
	defer func() { logErrOutput = origOut }()

	// 构造"必然写失败"的文件句柄：创建临时文件后立即关闭，
	// 后续 Write 返回 file already closed 错误。
	f, err := os.CreateTemp(t.TempDir(), "goout-bad-*.log")
	if err != nil {
		t.Fatalf("create temp log file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close temp log file: %v", err)
	}
	w := &logWriter{file: f}

	// 临时把 w 注册为全局写入器，验证 LogFileWriteError 查询路径。
	origWriter := globalLogWriter
	globalLogWriter = w
	defer func() { globalLogWriter = origWriter }()

	// 第一次写入失败：记录状态 + 发出告警。Write 对调用方仍返回成功
	//（日志管线容错：单条落盘失败不阻断内存缓存与 UI 分发）。
	if _, werr := w.Write([]byte("first line\n")); werr != nil {
		t.Fatalf("Write should not surface file errors to caller: %v", werr)
	}
	if w.writeErrCount != 1 || w.lastWriteErr == nil {
		t.Errorf("expected writeErrCount=1 and non-nil lastWriteErr, got count=%d err=%v", w.writeErrCount, w.lastWriteErr)
	}
	if w.size != 0 {
		t.Errorf("failed write must not count toward rotation size, got size=%d", w.size)
	}
	if !strings.Contains(buf.String(), "日志文件写入失败") {
		t.Errorf("expected failure warning on logErrOutput, got %q", buf.String())
	}
	if count, lastErr := LogFileWriteError(); count != 1 || lastErr == nil {
		t.Errorf("LogFileWriteError: expected (1, non-nil), got (%d, %v)", count, lastErr)
	}

	// 限速窗口内的第二次写入失败：状态累计，但不重复告警。
	if _, werr := w.Write([]byte("second line\n")); werr != nil {
		t.Fatalf("Write should not surface file errors to caller: %v", werr)
	}
	if w.writeErrCount != 2 {
		t.Errorf("expected writeErrCount=2 after second failure, got %d", w.writeErrCount)
	}
	if n := strings.Count(buf.String(), "日志文件写入失败"); n != 1 {
		t.Errorf("expected warning rate-limited to 1 emission, got %d", n)
	}

	// 换用健康文件句柄：成功写入清除失败状态并正常计数。
	good, err := os.CreateTemp(t.TempDir(), "goout-good-*.log")
	if err != nil {
		t.Fatalf("create temp log file: %v", err)
	}
	defer func() { _ = good.Close() }()
	w.file = good

	okLine := "ok line\n"
	if _, werr := w.Write([]byte(okLine)); werr != nil {
		t.Fatalf("Write to healthy file: %v", werr)
	}
	if w.writeErrCount != 0 || w.lastWriteErr != nil {
		t.Errorf("expected failure state cleared after successful write, got count=%d err=%v", w.writeErrCount, w.lastWriteErr)
	}
	if w.size != int64(len(okLine)) {
		t.Errorf("expected size=%d after successful write, got %d", len(okLine), w.size)
	}
	if count, lastErr := LogFileWriteError(); count != 0 || lastErr != nil {
		t.Errorf("LogFileWriteError after recovery: expected (0, nil), got (%d, %v)", count, lastErr)
	}
}
