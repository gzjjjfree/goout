// ui/settings_inbounds.go
package ui

import (
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// allInboundPort 全流量代理入站（tag=all）占用的固定端口，其他入站不得占用。
const allInboundPort = 10910

// inboundsBuilder 构建并管理「入站设置」tab：列表控件直接绑定到强类型
// V2RayConfig.Inbounds 条目，回调只写强类型字段，不再操作嵌套 map。
type inboundsBuilder struct {
	window    fyne.Window
	cfg       *V2RayConfig
	container *fyne.Container
}

func newInboundsBuilder(w fyne.Window, cfg *V2RayConfig) *inboundsBuilder {
	b := &inboundsBuilder{window: w, cfg: cfg, container: container.NewVBox()}
	b.refresh()
	return b
}

// Tab 返回「入站设置」tab 完整内容（顶部新增按钮 + 可滚动列表）。
func (b *inboundsBuilder) Tab() fyne.CanvasObject {
	addBtn := PrimaryButton("增加入站", b.addInbound)
	return container.NewBorder(addBtn, nil, nil, nil, container.NewVScroll(b.container))
}

// SocksPort 返回第一个有效入站端口（供 data.Config.SocksPort），与原遍历 raw inbounds 的语义一致。
func (b *inboundsBuilder) SocksPort() int {
	for _, ib := range b.cfg.Inbounds {
		if ib != nil && ib.Port > 0 {
			return ib.Port
		}
	}
	return 0
}

// refresh 重建入站列表 UI（tag=all 的全流量代理入站不在 UI 中显示）。
func (b *inboundsBuilder) refresh() {
	b.container.Objects = nil

	for i, ib := range b.cfg.Inbounds {
		if ib == nil {
			continue
		}
		// 屏蔽 tag=all 的入站设置（全流量代理入站），不在 UI 中显示
		if ib.Tag == "all" {
			continue
		}

		tagEntry := widget.NewEntry()
		tagEntry.SetText(ib.Tag)
		portEntryItem := widget.NewEntry()
		if ib.Port > 0 {
			portEntryItem.SetText(strconv.Itoa(ib.Port))
		}
		listenEntry := widget.NewEntry()
		listenEntry.SetText(ib.Listen)
		protoEntry := widget.NewEntry()
		protoEntry.SetText(ib.Protocol)
		if platform.inboundProtocolLockedSocks {
			// Android 下入站协议恒定为 socks，不可更改
			ib.Protocol = "socks"
			protoEntry.SetText("socks")
			protoEntry.Disable()
		}

		idx := i
		delBtn := SecondaryButton("删除此入站", func() {
			list := b.cfg.Inbounds
			if idx >= 0 && idx < len(list) {
				b.cfg.Inbounds = append(list[:idx], list[idx+1:]...)
				b.refresh()
			}
		})

		// 入站区块包成卡片面，替代原来的 Separator 分隔，建立层次。
		box := Card(PageContainer(
			SectionTitle(fmt.Sprintf("入站 #%d", i+1)),
			widget.NewForm(
				&widget.FormItem{Text: "Tag", Widget: tagEntry},
				&widget.FormItem{Text: "Port", Widget: portEntryItem},
				&widget.FormItem{Text: "Listen", Widget: listenEntry},
				&widget.FormItem{Text: "Protocol", Widget: protoEntry},
			),
			delBtn,
		))

		tagEntry.OnChanged = func(s string) { ib.Tag = s }
		portEntryItem.OnChanged = func(s string) {
			pi, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil || pi <= 0 {
				return
			}
			ib.Port = pi
			if pi == allInboundPort && b.allInboundUsesPort(allInboundPort) {
				dialog.ShowError(fmt.Errorf("%d 端口已被全流量代理入站（tag=all）占用，此端口为全流量代理，请勿在其他入站中使用。", allInboundPort), b.window)
			}
		}
		listenEntry.OnChanged = func(s string) { ib.Listen = s }
		protoEntry.OnChanged = func(s string) {
			if platform.inboundProtocolLockedSocks {
				ib.Protocol = "socks"
				return
			}
			ib.Protocol = s
		}

		b.container.Add(box)
	}
	b.container.Refresh()
}

// allInboundUsesPort 检查全流量代理入站（tag=all）是否占用了指定端口。
func (b *inboundsBuilder) allInboundUsesPort(port int) bool {
	for _, ib := range b.cfg.Inbounds {
		if ib != nil && ib.Tag == "all" && ib.Port == port {
			return true
		}
	}
	return false
}

// usedPort 扫描已配置的入站端口（含 tag=all 全流量代理，避免冲突）。
func (b *inboundsBuilder) usedPort() int {
	max := 0
	for _, ib := range b.cfg.Inbounds {
		if ib != nil && ib.Port > max {
			max = ib.Port
		}
	}
	return max
}

// nextInboundPort 从已用端口最大值 +1 分配，避免与既有入站冲突。
func (b *inboundsBuilder) nextInboundPort() int { return b.usedPort() + 1 }

// nextInboundTag 取最大的 in-N 序号加一；无 in-N tag 时回退按列表长度编号。
// 序号比较必须走数值而非字符串："in-10" < "in-9"（字典序 '1'<'9'），
// 字符串比较会让 ≥10 条入站时新条目拿到与既有条目重复的 tag。
func (b *inboundsBuilder) nextInboundTag(listLen int) string {
	maxN := listLen
	for _, ib := range b.cfg.Inbounds {
		if ib != nil && strings.HasPrefix(ib.Tag, "in-") {
			if n, err := strconv.Atoi(ib.Tag[3:]); err == nil && n+1 > maxN {
				maxN = n + 1
			}
		}
	}
	return "in-" + strconv.Itoa(maxN)
}

// addInbound 追加一条默认 socks 入站（含嗅探与无鉴权设置，与原模板一致）。
func (b *inboundsBuilder) addInbound() {
	b.cfg.Inbounds = append(b.cfg.Inbounds, &Inbound{
		Tag:      b.nextInboundTag(len(b.cfg.Inbounds)),
		Port:     b.nextInboundPort(),
		Listen:   "127.0.0.1",
		Protocol: "socks",
		Sniffing: &InboundSniffing{
			Enabled:      true,
			DestOverride: []string{"http", "tls"},
			MetadataOnly: false,
		},
		Settings: map[string]interface{}{
			"auth":    "noauth",
			"udp":     true,
			"ip":      nil,
			"address": nil,
			"clients": nil,
		},
	})
	b.refresh()
}
