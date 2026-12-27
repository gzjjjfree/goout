// core/logredact_test.go
package core

import (
	"strings"
	"testing"
)

func TestRedactID(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"abc", "****"},
		// 长度 ≤4 的值整体掩码：避免"前 4 字符 + ****"反而暴露全部原文。
		{"abcd", "****"},
		{"11112222-3333-4444-5555-666677778899", "1111****"},
	}
	for _, c := range cases {
		if got := redactID(c.in); got != c.want {
			t.Errorf("redactID(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRedactAddress(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"1.2.3.4", "1.2.3.****"},
		{"example.com", "example.****"},
		{"127.0.0.1:443", "127.0.0.1:****"},
		{"singlelabel", "****"},
	}
	for _, c := range cases {
		if got := redactAddress(c.in); got != c.want {
			t.Errorf("redactAddress(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestSummarizeConfigForLog 验证摘要输出保留结构信息、掩码全部凭据字段，
// 且任何情况下都不出现明文 UUID/密码。
func TestSummarizeConfigForLog(t *testing.T) {
	cfg := []byte(`{
		"inbounds": [
			{"tag": "in-socks", "protocol": "socks", "listen": "127.0.0.1", "port": 10808}
		],
		"outbounds": [
			{
				"tag": "cdn-vless",
				"protocol": "vless",
				"settings": {
					"vnext": [{
						"address": "1.2.3.4",
						"port": 443,
						"users": [{"id": "11112222-3333-4444-5555-666677778899", "encryption": "none"}]
					}]
				},
				"streamSettings": {
					"tlsSettings": {"serverName": "www.example.com"},
					"wsSettings": {"path": "/ws"}
				}
			},
			{
				"tag": "trojan-out",
				"protocol": "trojan",
				"settings": {
					"servers": [{
						"address": "example.com",
						"port": 443,
						"password": "supersecret-password"
					}]
				}
			}
		]
	}`)

	got := summarizeConfigForLog(cfg)

	// 结构信息保留：tag / protocol / port / listen / sni。
	for _, want := range []string{
		"tag=in-socks", "proto=socks", "listen=127.0.0.1", "port=10808",
		"tag=cdn-vless", "proto=vless", "addr=1.2.3.****", "port=443",
		"sni=www.example.com",
		"tag=trojan-out", "proto=trojan", "addr=example.****",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary missing %q; got: %s", want, got)
		}
	}

	// 凭据必须被掩码，且明文不得出现。
	if !strings.Contains(got, "id=1111****") {
		t.Errorf("summary missing masked id; got: %s", got)
	}
	if !strings.Contains(got, "password=supe****") {
		t.Errorf("summary missing masked password; got: %s", got)
	}
	for _, secret := range []string{
		"11112222-3333-4444-5555-666677778899",
		"supersecret-password",
	} {
		if strings.Contains(got, secret) {
			t.Errorf("summary leaked plaintext credential %q: %s", secret, got)
		}
	}
	// 出站完整地址不得原样出现（末段被掩码）。listen/sni 非凭据，允许原样。
	if strings.Contains(got, "addr=1.2.3.4") || strings.Contains(got, "addr=example.com") {
		t.Errorf("summary leaked full outbound address: %s", got)
	}
}

func TestSummarizeConfigForLog_InvalidJSON(t *testing.T) {
	got := summarizeConfigForLog([]byte(`{invalid`))
	if !strings.Contains(got, "解析失败") {
		t.Errorf("expected parse-failure placeholder, got: %s", got)
	}
	// 解析失败时绝不回退为原文输出。
	if strings.Contains(got, "invalid") {
		t.Errorf("parse failure leaked raw config: %s", got)
	}
}

func TestSummarizeConfigForLog_EmptySections(t *testing.T) {
	got := summarizeConfigForLog([]byte(`{"inbounds":[],"outbounds":[{"tag":"freedom","protocol":"freedom"}]}`))
	if !strings.Contains(got, "(无)") {
		t.Errorf("expected empty inbounds marker, got: %s", got)
	}
	if !strings.Contains(got, "tag=freedom") {
		t.Errorf("expected freedom outbound summary, got: %s", got)
	}
}
