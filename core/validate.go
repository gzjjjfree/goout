// core/validate.go
package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrProxyNotConfigured 是配置校验的哨兵错误：表示配置中没有任何可用的
// 代理出站（或代理出站缺少凭据）。调用方应使用 errors.Is(err,
// ErrProxyNotConfigured) 识别"用户尚未配置节点"，从而给出引导提示，
// 而不是启动核心去连接无效节点。
var ErrProxyNotConfigured = errors.New("proxy not configured")

// proxyProtocols 是需要凭据的代理出站协议集合。freedom/blackhole/dns
// 等出站无需凭据，不参与校验。
var proxyProtocols = map[string]bool{
	"vless":  true,
	"vmess":  true,
	"trojan": true,
}

// ValidateProxyConfig 校验 V2Ray 配置中的代理出站是否已填写有效凭据。
//
// 规则：
//   - 配置中必须至少存在一个 vless/vmess/trojan 代理出站；
//   - vless/vmess 出站的 users[0].id（UUID）不能为空；
//   - trojan 出站的 servers[0].password 不能为空；
//   - 出站 address 不能为空，但 tag 以 "cdn-" 开头的模板除外——该模板的
//     地址会在核心解析时由 result/result.json 优选 IP 池动态注入
//     （见 v5-result infra/conf 的 cdn- 前缀展开逻辑）。
//
// 返回 ErrProxyNotConfigured（或其包装错误）时，调用方应引导用户填写
// 节点信息或导入订阅，而不是启动核心。
func ValidateProxyConfig(configJSON []byte) error {
	var raw struct {
		Outbounds []interface{} `json:"outbounds"`
	}
	if err := json.Unmarshal(configJSON, &raw); err != nil {
		return fmt.Errorf("配置 JSON 解析失败: %w", err)
	}

	found := false
	for _, item := range raw.Outbounds {
		outMap, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		tag, _ := outMap["tag"].(string)
		proto, _ := outMap["protocol"].(string)
		if !proxyProtocols[strings.ToLower(proto)] {
			continue
		}
		found = true

		isCdnTemplate := strings.HasPrefix(strings.ToLower(tag), "cdn-")
		settings, _ := outMap["settings"].(map[string]interface{})
		if settings == nil {
			return fmt.Errorf("%w: 出站 %q (%s) 缺少 settings，无法连接", ErrProxyNotConfigured, tag, proto)
		}

		switch strings.ToLower(proto) {
		case "vless", "vmess":
			vnext, _ := settings["vnext"].([]interface{})
			if len(vnext) == 0 {
				return fmt.Errorf("%w: VLESS/VMess 出站 %q 缺少 vnext 目标", ErrProxyNotConfigured, tag)
			}
			vn, ok := vnext[0].(map[string]interface{})
			if !ok {
				return fmt.Errorf("%w: 出站 %q 的 vnext[0] 不是有效对象", ErrProxyNotConfigured, tag)
			}
			address, _ := vn["address"].(string)
			if strings.TrimSpace(address) == "" && !isCdnTemplate {
				return fmt.Errorf("%w: 出站 %q (%s) 的 address 为空，请填写服务器地址（或导入订阅配置）", ErrProxyNotConfigured, tag, proto)
			}
			id := firstStringField(vn["users"], "id")
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("%w: VLESS/VMess 出站 %q 的 UUID（ID）为空，请在设置中填写节点 ID 或导入订阅配置", ErrProxyNotConfigured, tag)
			}
		case "trojan":
			servers, _ := settings["servers"].([]interface{})
			if len(servers) == 0 {
				return fmt.Errorf("%w: Trojan 出站 %q 缺少 servers 目标", ErrProxyNotConfigured, tag)
			}
			sv, ok := servers[0].(map[string]interface{})
			if !ok {
				return fmt.Errorf("%w: 出站 %q 的 servers[0] 不是有效对象", ErrProxyNotConfigured, tag)
			}
			address, _ := sv["address"].(string)
			if strings.TrimSpace(address) == "" && !isCdnTemplate {
				return fmt.Errorf("%w: 出站 %q (trojan) 的 address 为空，请填写服务器地址（或导入订阅配置）", ErrProxyNotConfigured, tag)
			}
			password, _ := sv["password"].(string)
			if strings.TrimSpace(password) == "" {
				return fmt.Errorf("%w: Trojan 出站 %q 的 password 为空，请填写节点密码或导入订阅配置", ErrProxyNotConfigured, tag)
			}
		}
	}

	if !found {
		return fmt.Errorf("%w: 配置中没有任何 vless/vmess/trojan 代理出站，请在设置中填写节点信息或导入订阅配置", ErrProxyNotConfigured)
	}
	return nil
}

// firstStringField 从 JSON 数组（如 users/servers）中取第一个对象的指定字符串字段。
func firstStringField(list interface{}, field string) string {
	arr, ok := list.([]interface{})
	if !ok || len(arr) == 0 {
		return ""
	}
	m, ok := arr[0].(map[string]interface{})
	if !ok {
		return ""
	}
	s, _ := m[field].(string)
	return s
}
