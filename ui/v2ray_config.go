// ui/v2ray_config.go
package ui

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// ============================================================================
// V2Ray 配置强类型模型
//
// 设置界面只建模会被编辑的三个区块：inbounds / outbounds / routing。
// 其余顶层字段（dns、log、stats、reverse、transport 等）不建模，
// 由 Serialize 通过原始 raw map 原样保留。
//
// 保真策略：每个对象类型的 Extra 字段收集 JSON 中未被结构体标签匹配的键，
// 反序列化时原样保留、序列化时回填（同名字段以强类型值优先）。这保证订阅
// 导入或模板中出现的额外字段（如 routing.domainMatcher）不会被静默丢弃。
// ============================================================================

// V2RayConfig 是 V2Ray 配置文件中可编辑区块的强类型视图。
type V2RayConfig struct {
	Inbounds  []*Inbound  `json:"inbounds"`
	Outbounds []*Outbound `json:"outbounds"`
	Routing   *Routing    `json:"routing,omitempty"`
}

// configSections 序列化时仅输出三个强类型区块，其余顶层字段来自 raw map。
type configSections struct {
	Inbounds  []*Inbound  `json:"inbounds"`
	Outbounds []*Outbound `json:"outbounds"`
	Routing   *Routing    `json:"routing,omitempty"`
}

func (c *V2RayConfig) sections() configSections {
	return configSections{Inbounds: c.Inbounds, Outbounds: c.Outbounds, Routing: c.Routing}
}

// ParseV2RayConfig 把配置文件字节解析为强类型 V2RayConfig。
func ParseV2RayConfig(data []byte) (*V2RayConfig, error) {
	var cfg V2RayConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析 V2Ray 配置失败: %w", err)
	}
	return &cfg, nil
}

// Serialize 把 Inbounds/Outbounds/Routing 写回 raw（其余顶层字段原样保留），
// 返回带缩进的完整 JSON 字节。raw 本身不被修改，避免调用方持有过期引用。
func (c *V2RayConfig) Serialize(raw map[string]interface{}) ([]byte, error) {
	sectionsBytes, err := json.Marshal(c.sections())
	if err != nil {
		return nil, fmt.Errorf("序列化 V2Ray 配置区块失败: %w", err)
	}
	var sectionMap map[string]interface{}
	if err := json.Unmarshal(sectionsBytes, &sectionMap); err != nil {
		return nil, fmt.Errorf("展开 V2Ray 配置区块失败: %w", err)
	}
	out := make(map[string]interface{}, len(raw)+len(sectionMap))
	for k, v := range raw {
		out[k] = v
	}
	for k, v := range sectionMap {
		out[k] = v
	}
	outBytes, err := json.MarshalIndent(out, "", "    ")
	if err != nil {
		return nil, fmt.Errorf("JSON 序列化失败: %w", err)
	}
	return outBytes, nil
}

// EnsureRouting 确保存在可用的 routing（settings 初始化与保存时都会调用）。
func (c *V2RayConfig) EnsureRouting() *Routing {
	if c.Routing == nil {
		c.Routing = &Routing{}
	}
	return c.Routing
}

// ============================================================================
// Extra 保真辅助：未建模键的收集与回填
// ============================================================================

// jsonKnownNames 收集 typ 映射的全部 JSON 字段名（含内嵌结构体提升的字段），
// 用于识别 JSON 对象中未被结构体覆盖的未知键。
func jsonKnownNames(typ reflect.Type) map[string]bool {
	names := make(map[string]bool)
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for t != nil && t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t == nil || t.Kind() != reflect.Struct {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag, hasTag := f.Tag.Lookup("json")
			name := strings.Split(tag, ",")[0]
			if hasTag && name == "-" {
				continue
			}
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if f.Anonymous && (ft.Kind() == reflect.Struct || name == "") {
				walk(ft)
				continue
			}
			if hasTag && name != "" {
				names[name] = true
			} else if !f.Anonymous && f.IsExported() {
				names[f.Name] = true
			}
		}
	}
	walk(typ)
	return names
}

// collectExtraKeys 解析 JSON 对象，返回其中未被 typ 字段覆盖的键（原样保留）。
func collectExtraKeys(b []byte, typ reflect.Type) map[string]json.RawMessage {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return nil
	}
	known := jsonKnownNames(typ)
	extra := make(map[string]json.RawMessage)
	for k, v := range all {
		if !known[k] {
			extra[k] = v
		}
	}
	if len(extra) == 0 {
		return nil
	}
	return extra
}

// mergeRawKeys 把保留的未知键回填进已序列化的 JSON 对象；同名键以强类型值优先。
func mergeRawKeys(base []byte, extra map[string]json.RawMessage) ([]byte, error) {
	if len(extra) == 0 {
		return base, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(base, &obj); err != nil {
		return nil, err
	}
	for k, v := range extra {
		if _, exists := obj[k]; !exists {
			obj[k] = v
		}
	}
	return json.Marshal(obj)
}

// ============================================================================
// 灵活字段：兼容 JSON 数字/字符串、单值/数组两种写法
// ============================================================================

// flexStrings 兼容 rules 中 inboundTag/domain/ip 的字符串或数组写法；
// 序列化时统一输出字符串数组（nil 时由 omitempty 省略）。
type flexStrings []string

func (fs *flexStrings) UnmarshalJSON(b []byte) error {
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "null" {
		*fs = nil
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var one string
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		if one == "" {
			*fs = nil
		} else {
			*fs = flexStrings{one}
		}
		return nil
	}
	var raw []interface{}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := make(flexStrings, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		*fs = nil
	} else {
		*fs = out
	}
	return nil
}

func (fs flexStrings) MarshalJSON() ([]byte, error) {
	if fs == nil {
		return []byte("null"), nil
	}
	return json.Marshal([]string(fs))
}

// flexPort 兼容 rules 中 port 的数字或字符串写法，序列化时保持原类型。
type flexPort struct {
	Num   int
	Str   string
	IsStr bool
}

func (p *flexPort) UnmarshalJSON(b []byte) error {
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		p.Str = s
		p.IsStr = true
		return nil
	}
	if n, err := strconv.Atoi(trimmed); err == nil {
		p.Num = n
		return nil
	}
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("port 值无法解析: %s", trimmed)
	}
	p.Num = int(f)
	return nil
}

func (p flexPort) MarshalJSON() ([]byte, error) {
	if p.IsStr {
		return json.Marshal(p.Str)
	}
	return []byte(strconv.Itoa(p.Num)), nil
}

// String 返回用于 UI 展示的端口文本。
func (p *flexPort) String() string {
	if p == nil {
		return ""
	}
	if p.IsStr {
		return p.Str
	}
	return strconv.Itoa(p.Num)
}

// ============================================================================
// inbounds
// ============================================================================

// Inbound 是单个入站。UI 仅编辑 Tag/Port/Listen/Protocol，其余字段原样保留。
type Inbound struct {
	Tag      string                     `json:"tag,omitempty"`
	Listen   string                     `json:"listen,omitempty"`
	Port     int                        `json:"port,omitempty"`
	Protocol string                     `json:"protocol,omitempty"`
	Sniffing *InboundSniffing           `json:"sniffing,omitempty"`
	Settings map[string]interface{}     `json:"settings,omitempty"`
	Stream   json.RawMessage            `json:"streamSettings,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

func (ib *Inbound) UnmarshalJSON(b []byte) error {
	type alias Inbound
	if err := json.Unmarshal(b, (*alias)(ib)); err != nil {
		return err
	}
	ib.Extra = collectExtraKeys(b, reflect.TypeOf(*ib))
	return nil
}

func (ib Inbound) MarshalJSON() ([]byte, error) {
	type alias Inbound
	base, err := json.Marshal(alias(ib))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, ib.Extra)
}

// InboundSniffing 入站嗅探设置（新增入站的默认值与模板字段一致）。
type InboundSniffing struct {
	Enabled      bool                       `json:"enabled"`
	DestOverride []string                   `json:"destOverride,omitempty"`
	MetadataOnly bool                       `json:"metadataOnly"`
	Extra        map[string]json.RawMessage `json:"-"`
}

func (s *InboundSniffing) UnmarshalJSON(b []byte) error {
	type alias InboundSniffing
	if err := json.Unmarshal(b, (*alias)(s)); err != nil {
		return err
	}
	s.Extra = collectExtraKeys(b, reflect.TypeOf(*s))
	return nil
}

func (s InboundSniffing) MarshalJSON() ([]byte, error) {
	type alias InboundSniffing
	base, err := json.Marshal(alias(s))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, s.Extra)
}

// ============================================================================
// outbounds
// ============================================================================

// Outbound 是单个出站。UI 编辑 tag/protocol/address/port/id/serverName/ech/path/host/UA/mux。
type Outbound struct {
	Tag            string                     `json:"tag,omitempty"`
	Protocol       string                     `json:"protocol,omitempty"`
	Mux            *MuxConfig                 `json:"mux,omitempty"`
	Settings       *OutboundSettings          `json:"settings,omitempty"`
	StreamSettings *StreamSettings            `json:"streamSettings,omitempty"`
	Extra          map[string]json.RawMessage `json:"-"`
}

func (ob *Outbound) UnmarshalJSON(b []byte) error {
	type alias Outbound
	if err := json.Unmarshal(b, (*alias)(ob)); err != nil {
		return err
	}
	ob.Extra = collectExtraKeys(b, reflect.TypeOf(*ob))
	return nil
}

func (ob Outbound) MarshalJSON() ([]byte, error) {
	type alias Outbound
	base, err := json.Marshal(alias(ob))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, ob.Extra)
}

// ---- 惰性访问器：替代原先在 OnChanged 回调中反复手写嵌套 map 判空重建的样板代码 ----

// settings 确保出站存在 settings 子结构。
func (ob *Outbound) settings() *OutboundSettings {
	if ob.Settings == nil {
		ob.Settings = &OutboundSettings{}
	}
	return ob.Settings
}

// vnext 确保 settings.vnext 至少有一个可用条目（UI 只编辑第一个）。
func (s *OutboundSettings) vnext() *ServerConfig {
	if len(s.Vnext) == 0 || s.Vnext[0] == nil {
		sc := &ServerConfig{}
		if len(s.Vnext) > 0 {
			s.Vnext[0] = sc
		} else {
			s.Vnext = append(s.Vnext, sc)
		}
	}
	return s.Vnext[0]
}

// user 确保 vnext 条目存在第一个用户（新建时补 encryption=none，与原逻辑一致）。
func (sc *ServerConfig) user() *UserConfig {
	if len(sc.Users) == 0 || sc.Users[0] == nil {
		u := &UserConfig{Encryption: "none"}
		if len(sc.Users) > 0 {
			sc.Users[0] = u
		} else {
			sc.Users = append(sc.Users, u)
		}
	}
	return sc.Users[0]
}

// tlsSettings 确保 streamSettings.tlsSettings 存在。
func (ob *Outbound) tlsSettings() *TLSConfig {
	if ob.StreamSettings == nil {
		ob.StreamSettings = &StreamSettings{}
	}
	if ob.StreamSettings.TLS == nil {
		ob.StreamSettings.TLS = &TLSConfig{}
	}
	return ob.StreamSettings.TLS
}

// wsSettings 确保 streamSettings.wsSettings 存在。
func (ob *Outbound) wsSettings() *WebSocketSettings {
	if ob.StreamSettings == nil {
		ob.StreamSettings = &StreamSettings{}
	}
	if ob.StreamSettings.WS == nil {
		ob.StreamSettings.WS = &WebSocketSettings{}
	}
	return ob.StreamSettings.WS
}

// headers 确保 wsSettings.headers 存在。
func (ws *WebSocketSettings) headers() *WSHeaders {
	if ws.Headers == nil {
		ws.Headers = &WSHeaders{}
	}
	return ws.Headers
}

// mux 确保 mux 子结构存在。
func (ob *Outbound) mux() *MuxConfig {
	if ob.Mux == nil {
		ob.Mux = &MuxConfig{}
	}
	return ob.Mux
}

// OutboundSettings 出站 settings（当前仅建模 vless 的 vnext）。
type OutboundSettings struct {
	Vnext []*ServerConfig            `json:"vnext,omitempty"`
	Extra map[string]json.RawMessage `json:"-"`
}

func (s *OutboundSettings) UnmarshalJSON(b []byte) error {
	type alias OutboundSettings
	if err := json.Unmarshal(b, (*alias)(s)); err != nil {
		return err
	}
	s.Extra = collectExtraKeys(b, reflect.TypeOf(*s))
	return nil
}

func (s OutboundSettings) MarshalJSON() ([]byte, error) {
	type alias OutboundSettings
	base, err := json.Marshal(alias(s))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, s.Extra)
}

// ServerConfig vnext 中的单个服务器条目。
type ServerConfig struct {
	Address string                     `json:"address,omitempty"`
	Port    int                        `json:"port,omitempty"`
	Users   []*UserConfig              `json:"users,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`
}

func (sc *ServerConfig) UnmarshalJSON(b []byte) error {
	type alias ServerConfig
	if err := json.Unmarshal(b, (*alias)(sc)); err != nil {
		return err
	}
	sc.Extra = collectExtraKeys(b, reflect.TypeOf(*sc))
	return nil
}

func (sc ServerConfig) MarshalJSON() ([]byte, error) {
	type alias ServerConfig
	base, err := json.Marshal(alias(sc))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, sc.Extra)
}

// UserConfig vnext 服务器中的单个用户凭据。
type UserConfig struct {
	ID         string                     `json:"id"`
	Encryption string                     `json:"encryption"`
	Extra      map[string]json.RawMessage `json:"-"`
}

func (u *UserConfig) UnmarshalJSON(b []byte) error {
	type alias UserConfig
	if err := json.Unmarshal(b, (*alias)(u)); err != nil {
		return err
	}
	u.Extra = collectExtraKeys(b, reflect.TypeOf(*u))
	return nil
}

func (u UserConfig) MarshalJSON() ([]byte, error) {
	type alias UserConfig
	base, err := json.Marshal(alias(u))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, u.Extra)
}

// StreamSettings 出站传输层设置。UI 编辑 tls/ws 两类，其余字段原样保留。
type StreamSettings struct {
	Network  string                     `json:"network,omitempty"`
	Security string                     `json:"security,omitempty"`
	TLS      *TLSConfig                 `json:"tlsSettings,omitempty"`
	WS       *WebSocketSettings         `json:"wsSettings,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

func (st *StreamSettings) UnmarshalJSON(b []byte) error {
	type alias StreamSettings
	if err := json.Unmarshal(b, (*alias)(st)); err != nil {
		return err
	}
	st.Extra = collectExtraKeys(b, reflect.TypeOf(*st))
	return nil
}

func (st StreamSettings) MarshalJSON() ([]byte, error) {
	type alias StreamSettings
	base, err := json.Marshal(alias(st))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, st.Extra)
}

// TLSConfig tlsSettings（serverName / echDohServer 由 UI 编辑）。
type TLSConfig struct {
	ServerName    string                     `json:"serverName,omitempty"`
	EchDohServer  string                     `json:"echDohServer,omitempty"`
	AllowInsecure bool                       `json:"allowInsecure,omitempty"`
	Extra         map[string]json.RawMessage `json:"-"`
}

func (t *TLSConfig) UnmarshalJSON(b []byte) error {
	type alias TLSConfig
	if err := json.Unmarshal(b, (*alias)(t)); err != nil {
		return err
	}
	t.Extra = collectExtraKeys(b, reflect.TypeOf(*t))
	return nil
}

func (t TLSConfig) MarshalJSON() ([]byte, error) {
	type alias TLSConfig
	base, err := json.Marshal(alias(t))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, t.Extra)
}

// WebSocketSettings wsSettings。
type WebSocketSettings struct {
	Path    string                     `json:"path,omitempty"`
	Headers *WSHeaders                 `json:"headers,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`
}

func (ws *WebSocketSettings) UnmarshalJSON(b []byte) error {
	type alias WebSocketSettings
	if err := json.Unmarshal(b, (*alias)(ws)); err != nil {
		return err
	}
	ws.Extra = collectExtraKeys(b, reflect.TypeOf(*ws))
	return nil
}

func (ws WebSocketSettings) MarshalJSON() ([]byte, error) {
	type alias WebSocketSettings
	base, err := json.Marshal(alias(ws))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, ws.Extra)
}

// WSHeaders websocket 握手头（Host / User-Agent 由 UI 编辑）。
type WSHeaders struct {
	Host      string                     `json:"Host,omitempty"`
	UserAgent string                     `json:"User-Agent,omitempty"`
	Extra     map[string]json.RawMessage `json:"-"`
}

func (h *WSHeaders) UnmarshalJSON(b []byte) error {
	type alias WSHeaders
	if err := json.Unmarshal(b, (*alias)(h)); err != nil {
		return err
	}
	h.Extra = collectExtraKeys(b, reflect.TypeOf(*h))
	return nil
}

func (h WSHeaders) MarshalJSON() ([]byte, error) {
	type alias WSHeaders
	base, err := json.Marshal(alias(h))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, h.Extra)
}

// MuxConfig 多路复用开关（concurrency 不在 UI 中展示但需保留）。
type MuxConfig struct {
	Enabled     bool                       `json:"enabled"`
	Concurrency int                        `json:"concurrency,omitempty"`
	Extra       map[string]json.RawMessage `json:"-"`
}

func (m *MuxConfig) UnmarshalJSON(b []byte) error {
	type alias MuxConfig
	if err := json.Unmarshal(b, (*alias)(m)); err != nil {
		return err
	}
	m.Extra = collectExtraKeys(b, reflect.TypeOf(*m))
	return nil
}

func (m MuxConfig) MarshalJSON() ([]byte, error) {
	type alias MuxConfig
	base, err := json.Marshal(alias(m))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, m.Extra)
}

// ============================================================================
// routing（域策略、负载均衡器与分流规则）
// ============================================================================

// Routing 路由配置。domainMatcher 等未建模键通过 Extra 保留。
type Routing struct {
	DomainStrategy string                     `json:"domainStrategy,omitempty"`
	Balancers      []*Balancer                `json:"balancers,omitempty"`
	Rules          []*Rule                    `json:"rules,omitempty"`
	Extra          map[string]json.RawMessage `json:"-"`
}

func (r *Routing) UnmarshalJSON(b []byte) error {
	type alias Routing
	if err := json.Unmarshal(b, (*alias)(r)); err != nil {
		return err
	}
	r.Extra = collectExtraKeys(b, reflect.TypeOf(*r))
	return nil
}

func (r Routing) MarshalJSON() ([]byte, error) {
	type alias Routing
	base, err := json.Marshal(alias(r))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, r.Extra)
}

// Balancer 负载均衡器条目。
type Balancer struct {
	Tag      string                     `json:"tag,omitempty"`
	Selector flexStrings                `json:"selector,omitempty"`
	Strategy *BalancerStrategy          `json:"strategy,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

func (b *Balancer) UnmarshalJSON(data []byte) error {
	type alias Balancer
	if err := json.Unmarshal(data, (*alias)(b)); err != nil {
		return err
	}
	b.Extra = collectExtraKeys(data, reflect.TypeOf(*b))
	return nil
}

func (b Balancer) MarshalJSON() ([]byte, error) {
	type alias Balancer
	base, err := json.Marshal(alias(b))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, b.Extra)
}

// BalancerStrategy 负载均衡策略（当前仅建模 type）。
type BalancerStrategy struct {
	Type  string                     `json:"type,omitempty"`
	Extra map[string]json.RawMessage `json:"-"`
}

func (bs *BalancerStrategy) UnmarshalJSON(b []byte) error {
	type alias BalancerStrategy
	if err := json.Unmarshal(b, (*alias)(bs)); err != nil {
		return err
	}
	bs.Extra = collectExtraKeys(b, reflect.TypeOf(*bs))
	return nil
}

func (bs BalancerStrategy) MarshalJSON() ([]byte, error) {
	type alias BalancerStrategy
	base, err := json.Marshal(alias(bs))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, bs.Extra)
}

// Rule 单条分流规则。port/inboundTag/domain/ip 兼容多种 JSON 写法，
// type 等未建模键通过 Extra 保留。
type Rule struct {
	Type        string                     `json:"type,omitempty"`
	OutboundTag string                     `json:"outboundTag,omitempty"`
	BalancerTag string                     `json:"balancerTag,omitempty"`
	Port        *flexPort                  `json:"port,omitempty"`
	InboundTag  flexStrings                `json:"inboundTag,omitempty"`
	Domain      flexStrings                `json:"domain,omitempty"`
	IP          flexStrings                `json:"ip,omitempty"`
	Extra       map[string]json.RawMessage `json:"-"`
}

func (r *Rule) UnmarshalJSON(b []byte) error {
	type alias Rule
	if err := json.Unmarshal(b, (*alias)(r)); err != nil {
		return err
	}
	r.Extra = collectExtraKeys(b, reflect.TypeOf(*r))
	return nil
}

func (r Rule) MarshalJSON() ([]byte, error) {
	type alias Rule
	base, err := json.Marshal(alias(r))
	if err != nil {
		return nil, err
	}
	return mergeRawKeys(base, r.Extra)
}
