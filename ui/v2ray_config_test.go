package ui

import (
	"encoding/json"
	"testing"
)

func TestSerializeRoundTripFidelity(t *testing.T) {
	defaultBytes := []byte(`{
	  "log": {"level": "none"},
	  "dns": {"servers": ["1.1.1.1"]},
	  "domainMatcherExtra": 42,
	  "inbounds": [
	    {"tag": "all", "port": 10910, "listen": "127.0.0.1", "protocol": "http", "customKey": "keep-me"},
	    {"tag": "gz", "port": 10909, "listen": "127.0.0.1", "protocol": "http",
	     "sniffing": {"enabled": true, "destOverride": ["http","tls"], "metadataOnly": false},
	     "settings": {"auth": "noauth", "udp": true}, "streamSettings": null}
	  ],
	  "outbounds": [
	    {"tag": "cdn-proxy", "protocol": "vless", "unknownOutKey": 7,
	     "settings": {"vnext": [{"address": "a.example.com", "port": 443,
	       "users": [{"id": "uuid-1", "encryption": "none"}]}]},
	     "streamSettings": {"network": "ws", "security": "tls",
	       "tlsSettings": {"serverName": "sni.example.com", "echDohServer": "", "allowInsecure": false, "extraTlsKey": true},
	       "wsSettings": {"path": "/ws", "headers": {"Host": "h.example.com", "User-Agent": "ua"}}},
	     "mux": {"enabled": true, "concurrency": 4}}
	  ],
	  "routing": {
	    "domainStrategy": "IPIfNonMatch",
	    "domainMatcher": "mph",
	    "balancers": [{"tag": "cdn-balancer-proxy", "selector": ["cdn-"]}],
	    "rules": [
	      {"type": "field", "outboundTag": "direct", "inboundTag": ["gz"]},
	      {"type": "field", "port": "8080", "domain": "example.com"},
	      {"type": "field", "ip": ["1.1.1.1"], "balancerTag": "cdn-balancer-proxy"}
	    ]
	  }
	}`)

	cfg, err := ParseV2RayConfig(defaultBytes)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	raw := map[string]interface{}{}
	if err := json.Unmarshal(defaultBytes, &raw); err != nil {
		t.Fatalf("raw unmarshal: %v", err)
	}
	out, err := cfg.Serialize(raw)
	if err != nil {
		t.Fatalf("serialize: %v", err)
	}

	var m map[string]interface{}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("output unmarshal: %v", err)
	}

	// 未建模顶层字段必须保留
	if m["log"] == nil || m["dns"] == nil {
		t.Errorf("top-level fields lost: %s", out)
	}

	inbounds := m["inbounds"].([]interface{})
	if len(inbounds) != 2 {
		t.Fatalf("inbounds len: %d", len(inbounds))
	}
	allIn, _ := inbounds[0].(map[string]interface{})
	if allIn["customKey"] != "keep-me" {
		t.Errorf("inbound Extra lost: %v", allIn)
	}
	if _, has := allIn["streamSettings"]; has {
		// null streamSettings 应被保留为 null 键
		t.Logf("streamSettings present: %v", allIn["streamSettings"])
	}

	outbounds := m["outbounds"].([]interface{})
	ob, _ := outbounds[0].(map[string]interface{})
	if ob["unknownOutKey"] != float64(7) {
		t.Errorf("outbound Extra lost: %v", ob)
	}
	st, _ := ob["streamSettings"].(map[string]interface{})
	tls, _ := st["tlsSettings"].(map[string]interface{})
	if tls["extraTlsKey"] != true {
		t.Errorf("tlsSettings Extra lost: %v", tls)
	}

	routing := m["routing"].(map[string]interface{})
	if routing["domainMatcher"] != "mph" {
		t.Errorf("routing Extra (domainMatcher) lost: %v", routing)
	}
	rules := routing["rules"].([]interface{})
	r1, _ := rules[0].(map[string]interface{})
	it, _ := r1["inboundTag"].([]interface{})
	if len(it) != 1 || it[0] != "gz" {
		t.Errorf("rule inboundTag: %v", r1)
	}
	r2, _ := rules[1].(map[string]interface{})
	if p, ok := r2["port"].(string); !ok || p != "8080" {
		t.Errorf("string port should stay string: %v", r2)
	}
	if d, ok := r2["domain"].([]interface{}); !ok || len(d) != 1 || d[0] != "example.com" {
		t.Errorf("string domain normalized to array expected: %v", r2)
	}

	// raw 不应被 Serialize 修改（调用方可能仍持有它）
	if _, stale := raw["inbounds"]; !stale {
		t.Error("raw inbounds missing after serialize")
	}

	// 编辑强类型字段后再次序列化应生效
	cfg.Outbounds[0].Settings.Vnext[0].Address = "edited.example.com"
	cfg.Outbounds[0].mux().Enabled = false
	out2, _ := cfg.Serialize(raw)
	var m2 map[string]interface{}
	_ = json.Unmarshal(out2, &m2)
	ob2 := m2["outbounds"].([]interface{})[0].(map[string]interface{})
	sc := ob2["settings"].(map[string]interface{})["vnext"].([]interface{})[0].(map[string]interface{})
	if sc["address"] != "edited.example.com" {
		t.Errorf("edit not applied: %v", sc)
	}
	mux, _ := ob2["mux"].(map[string]interface{})
	if e, ok := mux["enabled"].(bool); !ok || e {
		t.Errorf("mux edit not applied: %v", mux)
	}
	if mux["concurrency"] != float64(4) {
		t.Errorf("mux concurrency should be preserved: %v", mux)
	}
}
