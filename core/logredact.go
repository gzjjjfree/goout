// core/logredact.go
// 日志凭据脱敏：Start() 输出配置摘要时，凭据类字段（UUID/密码/私钥/短 ID 等）
// 一律掩码，防止 goout.log 明文持久化代理凭据（用户排障打包日志分享即泄露）。
// 摘要只保留排障必需的结构信息：inbounds/outbounds 的 tag、protocol、port、listen，
// 以及 outbounds 的目标地址（address 非凭据，保留以便排查线路/端口问题）。
package core

import (
	"encoding/json"
	"fmt"
	"strings"
)

// redactID 掩码凭据类字符串字段：仅保留前 4 个字符 + "****"。
// 空值返回空串（调用方据此决定是否输出该字段）。
func redactID(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return "****"
	}
	return s[:4] + "****"
}

// redactAddress 保留地址主体、掩码末段（IPv4 最后一段 / 域名最后一段 /
// host:port 的端口段），用于日志中展示"连向哪台服务器"而不暴露完整目标。
func redactAddress(addr string) string {
	if addr == "" {
		return ""
	}
	// 先判 host:port（端口段掩码），再判点分（末段掩码）。
	if i := strings.LastIndexByte(addr, ':'); i > 0 {
		return addr[:i] + ":****"
	}
	if i := strings.LastIndexByte(addr, '.'); i > 0 {
		return addr[:i] + ".****"
	}
	return "****"
}

// summarizeConfigForLog 把生效配置压缩为单行排障摘要：
//
//	inbounds: [tag=xxx proto=socks listen=127.0.0.1 port=10808]
//	outbounds: [tag=cdn-xxx proto=vless addr=1.2.**** port=443 id=abcd**** sni=example.com]
//
// 凭据字段（users[].id、servers[].password、privateKey、shortId、publicKey 等）
// 只输出掩码值；解析失败时返回占位说明，绝不回退为全文输出。
func summarizeConfigForLog(configJSON []byte) string {
	var raw map[string]interface{}
	if err := json.Unmarshal(configJSON, &raw); err != nil {
		return "(配置解析失败，无法生成摘要)"
	}

	var sb strings.Builder
	sb.WriteString("inbounds: ")
	writeInboundSummaries(&sb, raw["inbounds"])
	sb.WriteString(" | outbounds: ")
	writeOutboundSummaries(&sb, raw["outbounds"])
	return sb.String()
}

func writeInboundSummaries(sb *strings.Builder, v interface{}) {
	list, ok := v.([]interface{})
	if !ok || len(list) == 0 {
		sb.WriteString("(无)")
		return
	}
	for i, item := range list {
		entry, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if i > 0 {
			sb.WriteString(" ")
		}
		fmt.Fprintf(sb, "[tag=%v proto=%v listen=%v port=%v]",
			entry["tag"], entry["protocol"], entry["listen"], entry["port"])
	}
}

func writeOutboundSummaries(sb *strings.Builder, v interface{}) {
	list, ok := v.([]interface{})
	if !ok || len(list) == 0 {
		sb.WriteString("(无)")
		return
	}
	for i, item := range list {
		entry, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if i > 0 {
			sb.WriteString(" ")
		}
		tag, _ := entry["tag"].(string)
		proto, _ := entry["protocol"].(string)
		fmt.Fprintf(sb, "[tag=%s proto=%s", tag, proto)

		settings, _ := entry["settings"].(map[string]interface{})
		if settings != nil {
			if vnext, ok := settings["vnext"].([]interface{}); ok && len(vnext) > 0 {
				if vn, ok := vnext[0].(map[string]interface{}); ok {
					addr, _ := vn["address"].(string)
					fmt.Fprintf(sb, " addr=%s port=%v", redactAddress(addr), vn["port"])
					if users, ok := vn["users"].([]interface{}); ok && len(users) > 0 {
						if u, ok := users[0].(map[string]interface{}); ok {
							id, _ := u["id"].(string)
							if masked := redactID(id); masked != "" {
								fmt.Fprintf(sb, " id=%s", masked)
							}
						}
					}
				}
			}
			if servers, ok := settings["servers"].([]interface{}); ok && len(servers) > 0 {
				if sv, ok := servers[0].(map[string]interface{}); ok {
					addr, _ := sv["address"].(string)
					fmt.Fprintf(sb, " addr=%s port=%v", redactAddress(addr), sv["port"])
					if pw, _ := sv["password"].(string); pw != "" {
						fmt.Fprintf(sb, " password=%s", redactID(pw))
					}
				}
			}
		}

		// streamSettings 中的 SNI 与凭据类字段（公钥/短 ID 私钥）同样掩码输出。
		if ss, ok := entry["streamSettings"].(map[string]interface{}); ok {
			if tls, ok := ss["tlsSettings"].(map[string]interface{}); ok {
				if sni, _ := tls["serverName"].(string); sni != "" {
					fmt.Fprintf(sb, " sni=%s", sni)
				}
			}
			writeRedactedKeys(sb, ss, "publicKey", "shortId", "privateKey")
		}
		sb.WriteString("]")
	}
}

// writeRedactedKeys 对指定键输出掩码值（存在时才输出），用于凭据类字段兜底。
func writeRedactedKeys(sb *strings.Builder, m map[string]interface{}, keys ...string) {
	for _, k := range keys {
		if val, ok := m[k].(string); ok && val != "" {
			fmt.Fprintf(sb, " %s=%s", k, redactID(val))
		}
	}
}
