// service/vpn_test.go
package service

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// writeTempConfig 在临时目录中写入 goout.json，并返回该目录路径。
func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "goout.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}
	return tmpDir
}

func TestCheckHttpInbound_NoConfigFile(t *testing.T) {
	t.Chdir(t.TempDir())

	isHttp, host, port := CheckHttpInbound("127.0.0.1:10908")
	if isHttp {
		t.Errorf("expected isHttp=false when no config file exists")
	}
	if host != "127.0.0.1" {
		t.Errorf("expected host 127.0.0.1, got %s", host)
	}
	if port != "10908" {
		t.Errorf("expected port 10908, got %s", port)
	}
}

func TestCheckHttpInbound_SocksInbound(t *testing.T) {
	tmpDir := writeTempConfig(t, `{
		"inbounds": [
			{"tag": "gz", "port": 10909, "listen": "127.0.0.1", "protocol": "socks"}
		]
	}`)
	t.Chdir(tmpDir)

	isHttp, host, port := CheckHttpInbound("127.0.0.1:10909")
	if isHttp {
		t.Errorf("expected isHttp=false for socks inbound")
	}
	if host != "127.0.0.1" {
		t.Errorf("expected host 127.0.0.1, got %s", host)
	}
	if port != "10909" {
		t.Errorf("expected port 10909 (from socksAddr), got %s", port)
	}
}

func TestCheckHttpInbound_HttpInbound(t *testing.T) {
	tmpDir := writeTempConfig(t, `{
		"inbounds": [
			{"tag": "http-in", "port": 8080, "listen": "127.0.0.1", "protocol": "http"}
		]
	}`)
	t.Chdir(tmpDir)

	isHttp, host, port := CheckHttpInbound("127.0.0.1:10908")
	if !isHttp {
		t.Errorf("expected isHttp=true for http inbound")
	}
	if host != "127.0.0.1" {
		t.Errorf("expected host 127.0.0.1, got %s", host)
	}
	if port != "8080" {
		t.Errorf("expected port 8080 (from http inbound), got %s", port)
	}
}

func TestCheckHttpInbound_HttpInboundWithStringPort(t *testing.T) {
	tmpDir := writeTempConfig(t, `{
		"inbounds": [
			{"tag": "http-in", "port": "9090", "listen": "127.0.0.1", "protocol": "http"}
		]
	}`)
	t.Chdir(tmpDir)

	isHttp, _, port := CheckHttpInbound("127.0.0.1:10908")
	if !isHttp {
		t.Errorf("expected isHttp=true")
	}
	if port != "9090" {
		t.Errorf("expected port 9090, got %s", port)
	}
}

func TestCheckHttpInbound_InvalidJSON(t *testing.T) {
	tmpDir := writeTempConfig(t, `{invalid json}`)
	t.Chdir(tmpDir)

	isHttp, host, port := CheckHttpInbound("127.0.0.1:10908")
	if isHttp {
		t.Errorf("expected isHttp=false for invalid json")
	}
	if host != "127.0.0.1" {
		t.Errorf("expected host 127.0.0.1, got %s", host)
	}
	if port != "10908" {
		t.Errorf("expected port 10908, got %s", port)
	}
}

func TestCheckHttpInbound_CustomSocksAddr(t *testing.T) {
	t.Chdir(t.TempDir())

	isHttp, host, port := CheckHttpInbound("192.168.1.100:1080")
	if isHttp {
		t.Errorf("expected isHttp=false")
	}
	if host != "192.168.1.100" {
		t.Errorf("expected host 192.168.1.100, got %s", host)
	}
	if port != "1080" {
		t.Errorf("expected port 1080, got %s", port)
	}
}

func TestCheckHttpInbound_MalformedSocksAddr(t *testing.T) {
	t.Chdir(t.TempDir())

	// 不含冒号的地址：应回退到默认 host/port
	isHttp, host, port := CheckHttpInbound("invalid-addr")
	if isHttp {
		t.Errorf("expected isHttp=false")
	}
	if host != "127.0.0.1" {
		t.Errorf("expected host 127.0.0.1, got %s", host)
	}
	if port != "10908" {
		t.Errorf("expected port 10908, got %s", port)
	}
}

func TestVPNServiceManager_InitialState(t *testing.T) {
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)
	if v.IsRunning() {
		t.Errorf("expected IsRunning=false initially")
	}
	if v.tunIP != "10.0.0.2" {
		t.Errorf("expected tunIP 10.0.0.2, got %s", v.tunIP)
	}
	if v.gateway != "10.0.0.1" {
		t.Errorf("expected gateway 10.0.0.1, got %s", v.gateway)
	}
}

func TestVPNServiceManager_SetTunIP(t *testing.T) {
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)
	v.SetTunIP("10.0.0.3")
	if v.tunIP != "10.0.0.3" {
		t.Errorf("expected tunIP 10.0.0.3, got %s", v.tunIP)
	}
}

func TestVPNServiceManager_EmitLog_OnLogCallback(t *testing.T) {
	var mu sync.Mutex
	var logs []string
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", func(msg string) {
		mu.Lock()
		logs = append(logs, msg)
		mu.Unlock()
	})

	v.emitLog("test message %d", 42)

	mu.Lock()
	defer mu.Unlock()
	if len(logs) != 1 {
		t.Fatalf("expected 1 log message, got %d", len(logs))
	}
	if !strings.Contains(logs[0], "test message 42") {
		t.Errorf("expected log to contain 'test message 42', got %s", logs[0])
	}
}

func TestVPNServiceManager_EmitLog_GlobalHookOverridesOnLog(t *testing.T) {
	var mu sync.Mutex
	var globalLogs []string
	var onLogLogs []string

	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", func(msg string) {
		mu.Lock()
		onLogLogs = append(onLogLogs, msg)
		mu.Unlock()
	})

	SetGlobalServiceLogHook(func(msg string) {
		mu.Lock()
		globalLogs = append(globalLogs, msg)
		mu.Unlock()
	})
	defer SetGlobalServiceLogHook(nil)

	v.emitLog("global hook test")

	mu.Lock()
	defer mu.Unlock()
	if len(globalLogs) != 1 {
		t.Errorf("expected global hook to be called once, got %d", len(globalLogs))
	}
	if len(onLogLogs) != 0 {
		t.Errorf("expected onLog to NOT be called when global hook is set, got %d calls", len(onLogLogs))
	}
}

func TestSetGlobalServiceLogHook_Nil(t *testing.T) {
	// 设置 nil 钩子不应 panic
	SetGlobalServiceLogHook(nil)
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1", nil)
	v.emitLog("should not panic")
}

func TestProtectDialerControl_DefaultProtectSocketFD(t *testing.T) {
	// 默认 protectSocketFD 返回 true，ProtectDialerControl 应返回 nil
	// 但需要一个真实的 syscall.RawConn，这里只验证默认 protectSocketFD 行为
	if !protectSocketFD(0) {
		t.Errorf("expected default protectSocketFD to return true")
	}
}