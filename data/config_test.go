// data/config_test.go
package data

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestResolvePath 验证 ResolvePath 的执行目录归一与逃逸防护：
// 目录内绝对路径原样返回（含 "..config" 这类合法路径，不得被误判为逃逸），
// 逃逸目录的绝对路径回退到执行目录下的同名文件；
// 相对路径同样受契约约束——拼接后经 ../ 逃逸的必须回退，不得返回目录外路径。
func TestResolvePath(t *testing.T) {
	dir := getTargetDir()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty defaults to goout.json", "", filepath.Join(dir, "goout.json")},
		{"relative plain", "a.json", filepath.Join(dir, "a.json")},
		{"relative nested", filepath.Join("sub", "a.json"), filepath.Join(dir, "sub", "a.json")},
		{"abs inside dir", filepath.Join(dir, "x.json"), filepath.Join(dir, "x.json")},
		// 回归：旧实现 HasPrefix(rel, "..") 会把 "..config" 误判为逃逸。
		{"abs dotdot-config name", filepath.Join(dir, "..config"), filepath.Join(dir, "..config")},
		{"abs dotdot-config nested", filepath.Join(dir, "..config", "a.json"), filepath.Join(dir, "..config", "a.json")},
		// 逃逸防护：父目录文件必须回退到执行目录下的同名文件。
		{"abs outside parent", filepath.Join(dir, "..", "evil.json"), filepath.Join(dir, "evil.json")},
		{"abs outside deep", filepath.Join(dir, "..", "sub", "evil.json"), filepath.Join(dir, "evil.json")},
		// 相对路径穿越防护：../ 拼接后逃逸执行目录，必须回退到同名文件。
		{"relative parent traversal", ".." + string(os.PathSeparator) + "evil.json", filepath.Join(dir, "evil.json")},
		{"relative deep traversal", filepath.Join("..", "..", "evil.json"), filepath.Join(dir, "evil.json")},
		{"relative traversal via subdir", filepath.Join("sub", "..", "..", "evil.json"), filepath.Join(dir, "evil.json")},
		// 回归：合法的 "..config" 相对路径不得被误判为穿越。
		{"relative dotdot-config name", "..config" + string(os.PathSeparator) + "a.json", filepath.Join(dir, "..config", "a.json")},
		// Join 的 Clean 语义：目录内自收敛路径正常返回。
		{"relative self-clean", filepath.Join("sub", "..", "a.json"), filepath.Join(dir, "a.json")},
		// 退化输入："." / ".." 不得返回目录外路径。
		{"relative dot", ".", dir},
		{"relative dotdot only", "..", dir},
	}
	for _, c := range cases {
		if got := ResolvePath(c.in); got != c.want {
			t.Errorf("%s: ResolvePath(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestConfigSaveAndLoad(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "goout-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	configPath := filepath.Join(tmpDir, "config.json")

	cfg, err := DefaultConfig()
	if err != nil {
		t.Fatalf("failed to create default config: %v", err)
	}
	cfg.ServerAddress = "test.proxy.com"
	cfg.ServerPort = 9999

	if err := SaveConfig(configPath, cfg); err != nil {
		t.Fatalf("failed to save config: %v", err)
	}

	loaded, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if loaded.ServerAddress != "test.proxy.com" {
		t.Errorf("expected ServerAddress 'test.proxy.com', got '%s'", loaded.ServerAddress)
	}

	if loaded.ServerPort != 9999 {
		t.Errorf("expected ServerPort 9999, got %d", loaded.ServerPort)
	}
}

func TestWriteFileIfContentChanged(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "goout-writeifchanged-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	p := filepath.Join(tmpDir, "asset.dat")
	content := []byte("geosite-like payload v1")

	// 文件不存在：直接写入。
	if err := writeFileIfContentChanged(p, content); err != nil {
		t.Fatalf("write on missing file failed: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != string(content) {
		t.Fatalf("file content mismatch after first write: got %q err %v", got, err)
	}

	// 内容一致（长度相等 + SHA-256 相同）：必须跳过写入，mtime 不变。
	before, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}
	if err := writeFileIfContentChanged(p, content); err != nil {
		t.Fatalf("skip-write call failed: %v", err)
	}
	after, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat after skip failed: %v", err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Errorf("expected write to be skipped (mtime unchanged), but file was rewritten")
	}

	// 长度相同但内容不同：哈希不一致，必须覆写。
	changed := []byte("geosite-like payload v2") // 同长度
	if err := writeFileIfContentChanged(p, changed); err != nil {
		t.Fatalf("overwrite call failed: %v", err)
	}
	got, err = os.ReadFile(p)
	if err != nil || string(got) != string(changed) {
		t.Fatalf("expected overwrite with new content, got %q err %v", got, err)
	}

	// 长度不同：走 Stat 快路径直接覆写。
	shorter := []byte("v3")
	if err := writeFileIfContentChanged(p, shorter); err != nil {
		t.Fatalf("size-diff write failed: %v", err)
	}
	got, err = os.ReadFile(p)
	if err != nil || string(got) != string(shorter) {
		t.Fatalf("expected content %q, got %q err %v", shorter, got, err)
	}

	// 文件损坏（读取失败路径不可模拟，但 Stat 成功 + 内容不同已覆盖）：
	// 覆写后再次以相同内容调用应稳定跳过。
	if err := writeFileIfContentChanged(p, shorter); err != nil {
		t.Fatalf("second idempotent call failed: %v", err)
	}
	before2, _ := os.Stat(p)
	if err := writeFileIfContentChanged(p, shorter); err != nil {
		t.Fatalf("third idempotent call failed: %v", err)
	}
	after2, _ := os.Stat(p)
	if !before2.ModTime().Equal(after2.ModTime()) {
		t.Errorf("expected idempotent skip on repeated identical content")
	}
}

func TestMergeConfigTemplate(t *testing.T) {
	baseBytes := GetDefaultConfigBytes()
	userJSON := []byte(`{
		"inbounds": [
			{
				"tag": "gz",
				"port": 10819,
				"listen": "127.0.0.1",
				"protocol": "socks"
			}
		]
	}`)

	merged, err := MergeConfigTemplate(baseBytes, userJSON)
	if err != nil {
		t.Fatalf("failed to merge config template: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(merged, &parsed); err != nil {
		t.Fatalf("failed to parse merged json: %v", err)
	}

	inbounds, ok := parsed["inbounds"].([]interface{})
	if !ok || len(inbounds) == 0 {
		t.Fatalf("inbounds missing or invalid")
	}

	ib := inbounds[0].(map[string]interface{})
	if ib["port"] != float64(10819) {
		t.Errorf("expected port 10819, got %v", ib["port"])
	}
	if ib["sniffing"] == nil {
		t.Errorf("expected sniffing field to be preserved from template")
	}
	if ib["settings"] == nil {
		t.Errorf("expected settings field to be preserved from template")
	}
}

// TestMergeConfigTemplateNoPositionalFallback 验证 tag 未命中时绝按下标兜底配对：
// 用户条目必须原样透传，不得把模板首条（"gz"）的 sniffing/settings 等字段合入。
func TestMergeConfigTemplateNoPositionalFallback(t *testing.T) {
	baseBytes := GetDefaultConfigBytes()
	userJSON := []byte(`{
		"inbounds": [
			{"tag": "custom-entry", "port": 20000, "protocol": "socks"}
		]
	}`)

	merged, err := MergeConfigTemplate(baseBytes, userJSON)
	if err != nil {
		t.Fatalf("failed to merge config template: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(merged, &parsed); err != nil {
		t.Fatalf("failed to parse merged json: %v", err)
	}

	inbounds, ok := parsed["inbounds"].([]interface{})
	if !ok || len(inbounds) != 1 {
		t.Fatalf("expected exactly one merged inbound, got %v", parsed["inbounds"])
	}

	ib := inbounds[0].(map[string]interface{})
	if ib["tag"] != "custom-entry" {
		t.Errorf("expected tag 'custom-entry', got %v", ib["tag"])
	}
	if ib["port"] != float64(20000) {
		t.Errorf("expected port 20000, got %v", ib["port"])
	}
	if _, exists := ib["sniffing"]; exists {
		t.Errorf("unmatched entry must pass through verbatim; template 'sniffing' field leaked via positional pairing")
	}
	if _, exists := ib["settings"]; exists {
		t.Errorf("unmatched entry must pass through verbatim; template 'settings' field leaked via positional pairing")
	}
}

// TestMergeConfigTemplateOutbounds 验证 outbounds 按 tag 精确合并：
// 命中条目的可修改字段被用户覆盖、其余模板字段保留；未命中条目原样透传。
func TestMergeConfigTemplateOutbounds(t *testing.T) {
	baseBytes := GetDefaultConfigBytes()
	userJSON := []byte(`{
		"outbounds": [
			{"tag": "extra-direct", "protocol": "freedom"},
			{
				"tag": "cdn-proxy",
				"settings": {"vnext": [{"address": "1.2.3.4", "port": 443, "users": [{"id": "user-id"}]}]},
				"mux": {"enabled": true}
			}
		]
	}`)

	merged, err := MergeConfigTemplate(baseBytes, userJSON)
	if err != nil {
		t.Fatalf("failed to merge config template: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(merged, &parsed); err != nil {
		t.Fatalf("failed to parse merged json: %v", err)
	}

	outbounds, ok := parsed["outbounds"].([]interface{})
	if !ok || len(outbounds) != 2 {
		t.Fatalf("expected two merged outbounds, got %v", parsed["outbounds"])
	}

	// 未命中模板的条目原样透传：不得与模板首条（"cdn-proxy"）按下标错配合并。
	extra := outbounds[0].(map[string]interface{})
	if extra["protocol"] != "freedom" {
		t.Errorf("expected passthrough protocol 'freedom', got %v", extra["protocol"])
	}
	for _, field := range []string{"settings", "streamSettings", "mux"} {
		if _, exists := extra[field]; exists {
			t.Errorf("unmatched outbound must pass through verbatim; template %q field leaked via positional pairing", field)
		}
	}

	// 命中 tag 的条目：settings/mux 被用户覆盖，protocol/streamSettings 保留模板值。
	cdn := outbounds[1].(map[string]interface{})
	if cdn["protocol"] != "vless" {
		t.Errorf("expected template protocol 'vless' preserved, got %v", cdn["protocol"])
	}
	settings, ok := cdn["settings"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected settings to be an object, got %v", cdn["settings"])
	}
	vnext, ok := settings["vnext"].([]interface{})
	if !ok || len(vnext) == 0 {
		t.Fatalf("expected overridden vnext list, got %v", settings["vnext"])
	}
	first := vnext[0].(map[string]interface{})
	if first["address"] != "1.2.3.4" {
		t.Errorf("expected overridden address '1.2.3.4', got %v", first["address"])
	}
	streamSettings, ok := cdn["streamSettings"].(map[string]interface{})
	if !ok || streamSettings["network"] != "ws" {
		t.Errorf("expected template streamSettings.network 'ws' preserved, got %v", cdn["streamSettings"])
	}
	mux, ok := cdn["mux"].(map[string]interface{})
	if !ok || mux["enabled"] != true {
		t.Errorf("expected overridden mux.enabled=true, got %v", mux)
	}
}

// TestNormalizeInboundsProtocol 验证 Android 平台入站协议归一为 socks、其余字段保留，
// 非 Android 平台原样透传；损坏 JSON / 无 inbounds 时不静默改写。
func TestNormalizeInboundsProtocol(t *testing.T) {
	httpCfg := []byte(`{
		"inbounds": [
			{"tag": "gz", "port": 10909, "listen": "127.0.0.1", "protocol": "http"},
			{"tag": "all", "port": 10910, "listen": "127.0.0.1", "protocol": "http"}
		],
		"dns": {"servers": ["localhost"]}
	}`)

	// Android：全部入站归一为 socks，tag/port/listen 保留。
	out := normalizeInboundsProtocol(httpCfg, true)
	var parsed map[string]interface{}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("normalized output must be valid JSON: %v", err)
	}
	inbounds, ok := parsed["inbounds"].([]interface{})
	if !ok || len(inbounds) != 2 {
		t.Fatalf("expected two inbounds after normalization, got %v", parsed["inbounds"])
	}
	for i, item := range inbounds {
		ib := item.(map[string]interface{})
		if ib["protocol"] != "socks" {
			t.Errorf("inbound[%d]: expected protocol 'socks', got %v", i, ib["protocol"])
		}
		if ib["tag"] == nil || ib["port"] == nil || ib["listen"] == nil {
			t.Errorf("inbound[%d]: tag/port/listen must be preserved, got %v", i, ib)
		}
	}
	if _, exists := parsed["dns"]; !exists {
		t.Errorf("unrelated top-level fields must be preserved")
	}

	// 幂等：已为 socks 时不再重复改写。
	out2 := normalizeInboundsProtocol(out, true)
	if string(out2) != string(out) {
		t.Errorf("expected idempotent no-op on already-normalized config")
	}

	// 非 Android：原样返回（含 http 协议）。
	same := normalizeInboundsProtocol(httpCfg, false)
	if string(same) != string(httpCfg) {
		t.Errorf("non-Android platform must pass config through verbatim")
	}

	// 损坏 JSON / 缺失 inbounds：原样返回，不静默改写。
	bad := []byte(`{incomplete`)
	if got := normalizeInboundsProtocol(bad, true); string(got) != string(bad) {
		t.Errorf("malformed config must pass through unchanged")
	}
	noInbounds := []byte(`{"dns": {"servers": ["localhost"]}}`)
	if got := normalizeInboundsProtocol(noInbounds, true); string(got) != string(noInbounds) {
		t.Errorf("config without inbounds must pass through unchanged")
	}
}
