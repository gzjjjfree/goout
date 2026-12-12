// ui/settings_rules.go
package ui

import (
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// routingBuilder 构建并管理「路由设置」tab：域策略、负载均衡器与分流规则。
// 列表控件直接绑定到强类型 V2RayConfig.Routing，规则字段经 flexPort /
// flexStrings 兼容数字/字符串与单值/数组两种 JSON 写法。
type routingBuilder struct {
	cfg           *V2RayConfig
	strategyEntry *widget.Entry
	container     *fyne.Container
}

func newRoutingBuilder(cfg *V2RayConfig) *routingBuilder {
	b := &routingBuilder{cfg: cfg, container: container.NewVBox()}

	// 域策略输入框：初始值来自当前配置，改动直接写回强类型字段。
	b.strategyEntry = widget.NewEntry()
	routing := b.cfg.EnsureRouting()
	if routing.DomainStrategy != "" {
		b.strategyEntry.SetText(routing.DomainStrategy)
	}
	b.strategyEntry.OnChanged = func(s string) { b.cfg.EnsureRouting().DomainStrategy = s }

	// 确保存在负载均衡器（与旧实现一致：加载时即补全，不依赖用户操作）。
	b.ensureBalancer()
	b.refreshRules()
	return b
}

// Tab 返回「路由设置」tab 完整内容。
func (b *routingBuilder) Tab() fyne.CanvasObject {
	addRuleBtn := PrimaryButton("增加路由(规则)", b.addRule)
	return PageContainer(
		widget.NewForm(&widget.FormItem{Text: "DomainStrategy", Widget: b.strategyEntry}),
		SectionTitle("负载均衡器 (Balancers):"),
		HintText("平衡器 Tag : cdn-balancer-proxy"),
		widget.NewSeparator(),
		SectionTitle("分流规则 (Rules):"),
		addRuleBtn,
		b.container,
	)
}

// sync 在配置被整体重置（恢复默认）后同步 UI：域策略输入框 + 规则列表。
func (b *routingBuilder) sync() {
	routing := b.cfg.EnsureRouting()
	b.strategyEntry.SetText(routing.DomainStrategy)
	b.ensureBalancer()
	b.refreshRules()
}

// ensureBalancer 确保 balancers 中存在 cdn-balancer-proxy（幂等）。
func (b *routingBuilder) ensureBalancer() {
	routing := b.cfg.EnsureRouting()
	for _, bl := range routing.Balancers {
		if bl != nil && bl.Tag == "cdn-balancer-proxy" {
			return
		}
	}
	routing.Balancers = append(routing.Balancers, &Balancer{
		Tag:      "cdn-balancer-proxy",
		Selector: flexStrings{"cdn-"},
		Strategy: &BalancerStrategy{Type: "random"},
	})
}

// refreshRules 重建分流规则列表 UI。
func (b *routingBuilder) refreshRules() {
	b.container.Objects = nil
	routing := b.cfg.EnsureRouting()

	for i, rule := range routing.Rules {
		if rule == nil {
			continue
		}

		outboundTagEntry := widget.NewEntry()
		outboundTagEntry.SetText(rule.OutboundTag)
		balancerTagEntry := widget.NewEntry()
		balancerTagEntry.SetText(rule.BalancerTag)

		portStr := rule.Port.String()
		inboundTagsStr := strings.Join(rule.InboundTag, ",")
		domainStr := strings.Join(rule.Domain, "\n")
		ipStr := strings.Join(rule.IP, "\n")

		itEntry := widget.NewEntry()
		itEntry.SetText(inboundTagsStr)
		portEntry := widget.NewEntry()
		portEntry.SetText(portStr)
		domEntry := widget.NewMultiLineEntry()
		domEntry.SetText(domainStr)
		ipEntry := widget.NewMultiLineEntry()
		ipEntry.SetText(ipStr)

		idx := i
		delBtn := SecondaryButton("删除此规则", func() {
			list := b.cfg.EnsureRouting().Rules
			if idx >= 0 && idx < len(list) {
				b.cfg.EnsureRouting().Rules = append(list[:idx], list[idx+1:]...)
				b.refreshRules()
			}
		})

		upBtn := SecondaryButton("↑ 上移一位", func() {
			list := b.cfg.EnsureRouting().Rules
			if idx > 0 && idx < len(list) {
				list[idx-1], list[idx] = list[idx], list[idx-1]
				b.refreshRules()
			}
		})
		if idx == 0 {
			upBtn.Disable()
		}
		dnBtn := SecondaryButton("↓ 下移一位", func() {
			list := b.cfg.EnsureRouting().Rules
			if idx >= 0 && idx < len(list)-1 {
				list[idx+1], list[idx] = list[idx], list[idx+1]
				b.refreshRules()
			}
		})
		if idx >= len(b.cfg.EnsureRouting().Rules)-1 {
			dnBtn.Disable()
		}

		outboundTagEntry.OnChanged = func(s string) { rule.OutboundTag = s }
		balancerTagEntry.OnChanged = func(s string) { rule.BalancerTag = s }
		portEntry.OnChanged = func(s string) {
			trimmed := strings.TrimSpace(s)
			if trimmed == "" {
				rule.Port = nil
				return
			}
			if pi, err := strconv.Atoi(trimmed); err == nil {
				rule.Port = &flexPort{Num: pi}
			} else {
				rule.Port = &flexPort{Str: trimmed, IsStr: true}
			}
		}
		itEntry.OnChanged = func(s string) { rule.InboundTag = splitCleaned(flexStrings(strings.Split(s, ","))) }
		domEntry.OnChanged = func(s string) { rule.Domain = splitCleaned(flexStrings(strings.Split(s, "\n"))) }
		ipEntry.OnChanged = func(s string) { rule.IP = splitCleaned(flexStrings(strings.Split(s, "\n"))) }

		// 规则区块包成卡片面，建立区块层次。
		b.container.Add(Card(PageContainer(
			SectionTitle(fmt.Sprintf("规则 #%d (type: field)", i+1)),
			widget.NewForm(
				&widget.FormItem{Text: "OutboundTag", Widget: outboundTagEntry},
				&widget.FormItem{Text: "BalancerTag", Widget: balancerTagEntry},
				&widget.FormItem{Text: "Port", Widget: portEntry},
				&widget.FormItem{Text: "InboundTag(逗号)", Widget: itEntry},
				&widget.FormItem{Text: "Domain(每行一个)", Widget: domEntry},
				&widget.FormItem{Text: "IP(每行一个)", Widget: ipEntry},
			),
			container.NewHBox(upBtn, dnBtn, delBtn),
		)))
	}
	b.container.Refresh()
}

// addRule 追加一条默认 field 规则（直连，与原实现一致）。
func (b *routingBuilder) addRule() {
	routing := b.cfg.EnsureRouting()
	routing.Rules = append(routing.Rules, &Rule{
		Type:        "field",
		OutboundTag: "direct",
	})
	b.refreshRules()
}

// splitCleaned 切分文本并去除首尾空白、跳过空项；全空时返回 nil（序列化时省略键）。
func splitCleaned(items flexStrings) flexStrings {
	var out flexStrings
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
