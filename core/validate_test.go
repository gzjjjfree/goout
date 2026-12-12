// core/validate_test.go
package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/gzjjjfree/goout/data"
)

// TestValidateProxyConfig_DefaultTemplateUnconfigured 验证内置默认模板
// （address 与 UUID 为空）被判定为未配置，启动应被拦截引导用户填写。
func TestValidateProxyConfig_DefaultTemplateUnconfigured(t *testing.T) {
	err := ValidateProxyConfig(data.GetDefaultConfigBytes())
	if err == nil {
		t.Fatalf("expected error for empty-template default config, got nil")
	}
	if !errors.Is(err, ErrProxyNotConfigured) {
		t.Errorf("expected ErrProxyNotConfigured, got %v", err)
	}
}

func TestValidateProxyConfig_ConfiguredVless(t *testing.T) {
	cfg := []byte(`{
		"outbounds": [
			{"tag": "proxy", "protocol": "vless", "settings": {"vnext": [{"address": "example.com", "port": 443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none"}]}]}},
			{"tag": "direct", "protocol": "freedom"},
			{"tag": "adblock", "protocol": "blackhole"}
		]
	}`)
	if err := ValidateProxyConfig(cfg); err != nil {
		t.Errorf("expected valid config to pass, got %v", err)
	}
}

// TestValidateProxyConfig_CdnTemplateEmptyAddressAllowed 验证 cdn- 前缀模板
// 允许 address 为空（核心解析时由 result.json IP 池注入），但 UUID 必填。
func TestValidateProxyConfig_CdnTemplateEmptyAddressAllowed(t *testing.T) {
	cfg := []byte(`{
		"outbounds": [
			{"tag": "cdn-proxy", "protocol": "vless", "settings": {"vnext": [{"address": "", "port": 443, "users": [{"id": "abcd1234-5678-90ab-cdef-1234567890ab", "encryption": "none"}]}]}}
		]
	}`)
	if err := ValidateProxyConfig(cfg); err != nil {
		t.Errorf("expected cdn template with UUID to pass, got %v", err)
	}

	noUUID := []byte(`{
		"outbounds": [
			{"tag": "cdn-proxy", "protocol": "vless", "settings": {"vnext": [{"address": "", "port": 443, "users": [{"id": "", "encryption": "none"}]}]}}
		]
	}`)
	err := ValidateProxyConfig(noUUID)
	if !errors.Is(err, ErrProxyNotConfigured) {
		t.Errorf("expected ErrProxyNotConfigured for cdn template without UUID, got %v", err)
	}
}

func TestValidateProxyConfig_NoProxyOutbounds(t *testing.T) {
	cfg := []byte(`{"outbounds": [{"tag": "direct", "protocol": "freedom"}]}`)
	err := ValidateProxyConfig(cfg)
	if !errors.Is(err, ErrProxyNotConfigured) {
		t.Errorf("expected ErrProxyNotConfigured when no proxy outbounds, got %v", err)
	}
}

func TestValidateProxyConfig_MissingAddress(t *testing.T) {
	cfg := []byte(`{
		"outbounds": [
			{"tag": "proxy", "protocol": "vless", "settings": {"vnext": [{"address": "", "port": 443, "users": [{"id": "abcd1234-5678-90ab-cdef-1234567890ab"}]}]}}
		]
	}`)
	err := ValidateProxyConfig(cfg)
	if !errors.Is(err, ErrProxyNotConfigured) || !strings.Contains(err.Error(), "address") {
		t.Errorf("expected ErrProxyNotConfigured mentioning address, got %v", err)
	}
}

func TestValidateProxyConfig_TrojanMissingPassword(t *testing.T) {
	cfg := []byte(`{
		"outbounds": [
			{"tag": "proxy", "protocol": "trojan", "settings": {"servers": [{"address": "example.com", "port": 443, "password": ""}]}}
		]
	}`)
	err := ValidateProxyConfig(cfg)
	if !errors.Is(err, ErrProxyNotConfigured) || !strings.Contains(err.Error(), "password") {
		t.Errorf("expected ErrProxyNotConfigured mentioning password, got %v", err)
	}
}

func TestValidateProxyConfig_InvalidJSON(t *testing.T) {
	if err := ValidateProxyConfig([]byte(`{invalid`)); err == nil {
		t.Errorf("expected parse error for invalid JSON, got nil")
	}
}
