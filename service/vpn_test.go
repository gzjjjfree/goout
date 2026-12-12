// service/vpn_test.go
package service

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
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
	if port != "10909" {
		t.Errorf("expected port 10909, got %s", port)
	}
}

func TestVPNServiceManager_InitialState(t *testing.T) {
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1")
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
	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1")
	v.SetTunIP("10.0.0.3")
	if v.tunIP != "10.0.0.3" {
		t.Errorf("expected tunIP 10.0.0.3, got %s", v.tunIP)
	}
}

func TestVPNServiceManager_EmitLog_WritesThroughStdLog(t *testing.T) {
	// 确保日志开关开启，否则 emitLog 会在源头短路。
	SetServiceLogEnabled(true)
	defer SetServiceLogEnabled(false)

	// 捕获标准 log 输出：生产环境经 SetupLogCapture 重定向到 logWriter，统一完成
	// goout.log 落盘、内存环形缓冲与 UI 推送；此处直接断言其经过标准 log 通道。
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1")
	v.emitLog("test message %d", 42)

	if !strings.Contains(buf.String(), "test message 42") {
		t.Errorf("expected emitLog to write through standard log output, got %q", buf.String())
	}
}

func TestVPNServiceManager_EmitLog_DisabledShortCircuits(t *testing.T) {
	// 日志开关关闭：emitLog 源头短路，不产生任何输出。
	SetServiceLogEnabled(false)

	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	v := NewVPNServiceManager("10.0.0.2", "10.0.0.1")
	v.emitLog("should not appear %d", 1)

	if buf.Len() != 0 {
		t.Errorf("expected no output when log disabled, got %q", buf.String())
	}
}
