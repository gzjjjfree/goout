// ui/settings_outbounds.go
package ui

import (
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// outboundsBuilder 构建并管理「出站设置」tab：列表控件直接绑定到强类型
// V2RayConfig.Outbounds 条目。原代码中 8 处 OnChanged 回调重复手写的
// settings/vnext/users/tlsSettings/wsSettings/headers 嵌套 map 判空重建，
// 现统一收敛到 v2ray_config.go 中的惰性访问器（settings()/vnext()/user()/
// tlsSettings()/wsSettings()/headers()/mux()）。
type outboundsBuilder struct {
	cfg       *V2RayConfig
	container *fyne.Container
}

func newOutboundsBuilder(cfg *V2RayConfig) *outboundsBuilder {
	b := &outboundsBuilder{cfg: cfg, container: container.NewVBox()}
	b.refresh()
	return b
}

// Tab 返回「出站设置」tab 完整内容（顶部新增按钮 + 可滚动列表）。
func (b *outboundsBuilder) Tab() fyne.CanvasObject {
	addBtn := PrimaryButton("增加出站", b.addOutbound)
	return container.NewBorder(addBtn, nil, nil, nil, container.NewVScroll(b.container))
}

// refresh 重建出站列表 UI（freedom/blackhole 的直连与拦截出站不在 UI 中显示）。
func (b *outboundsBuilder) refresh() {
	b.container.Objects = nil

	for i, ob := range b.cfg.Outbounds {
		if ob == nil {
			continue
		}
		if ob.Protocol == "freedom" || ob.Protocol == "blackhole" {
			continue
		}

		tagEntry := widget.NewEntry()
		tagEntry.SetText(ob.Tag)
		protoEntry := widget.NewEntry()
		protoEntry.SetText(ob.Protocol)

		// 从 vnext[0] / tlsSettings / wsSettings 提取当前值（全部 nil 安全）
		var address string
		var port int
		var id, serverName, echDohServer, path, host, userAgent string
		if ob.Settings != nil && len(ob.Settings.Vnext) > 0 && ob.Settings.Vnext[0] != nil {
			sc := ob.Settings.Vnext[0]
			address = sc.Address
			port = sc.Port
			if len(sc.Users) > 0 && sc.Users[0] != nil {
				id = sc.Users[0].ID
			}
		}
		if ob.StreamSettings != nil {
			if tls := ob.StreamSettings.TLS; tls != nil {
				serverName = tls.ServerName
				echDohServer = tls.EchDohServer
			}
			if ws := ob.StreamSettings.WS; ws != nil {
				path = ws.Path
				if ws.Headers != nil {
					host = ws.Headers.Host
					userAgent = ws.Headers.UserAgent
				}
			}
		}

		addrEntryItem := widget.NewEntry()
		addrEntryItem.SetText(address)
		portEntryItem := widget.NewEntry()
		if port > 0 {
			portEntryItem.SetText(strconv.Itoa(port))
		}
		idEntry := widget.NewEntry()
		idEntry.SetText(id)
		snEntry := widget.NewEntry()
		snEntry.SetText(serverName)
		edEntry := widget.NewEntry()
		edEntry.SetText(echDohServer)
		pathEntry := widget.NewEntry()
		pathEntry.SetText(path)
		hostEntry := widget.NewEntry()
		hostEntry.SetText(host)
		userAgentEntry := widget.NewEntry()
		userAgentEntry.SetText(userAgent)

		var muxEnabled bool
		if ob.Mux != nil {
			muxEnabled = ob.Mux.Enabled
		}
		muxCheck := widget.NewCheck("启用 Mux", func(checked bool) {})
		muxCheck.SetChecked(muxEnabled)
		muxCheck.OnChanged = func(checked bool) { ob.mux().Enabled = checked }

		idx := i
		delBtn := SecondaryButton("删除此出站", func() {
			list := b.cfg.Outbounds
			if idx >= 0 && idx < len(list) {
				b.cfg.Outbounds = append(list[:idx], list[idx+1:]...)
				b.refresh()
			}
		})

		// 出站区块包成卡片面，建立区块层次。
		box := Card(PageContainer(
			SectionTitle(fmt.Sprintf("出站 #%d", i+1)),
			widget.NewForm(
				&widget.FormItem{Text: "Tag", Widget: tagEntry},
				&widget.FormItem{Text: "Protocol", Widget: protoEntry},
				&widget.FormItem{Text: "Address", Widget: addrEntryItem},
				&widget.FormItem{Text: "Port", Widget: portEntryItem},
				&widget.FormItem{Text: "ID", Widget: idEntry},
				&widget.FormItem{Text: "ServerName", Widget: snEntry},
				&widget.FormItem{Text: "EchDohServer", Widget: edEntry},
				&widget.FormItem{Text: "Path", Widget: pathEntry},
				&widget.FormItem{Text: "Host", Widget: hostEntry},
				&widget.FormItem{Text: "User-Agent", Widget: userAgentEntry},
				&widget.FormItem{Text: "Mux", Widget: muxCheck},
			),
			delBtn,
		))

		tagEntry.OnChanged = func(s string) { ob.Tag = s }
		protoEntry.OnChanged = func(s string) { ob.Protocol = s }
		addrEntryItem.OnChanged = func(s string) { ob.settings().vnext().Address = s }
		portEntryItem.OnChanged = func(s string) {
			pi, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil || pi <= 0 {
				return
			}
			ob.settings().vnext().Port = pi
		}
		idEntry.OnChanged = func(s string) { ob.settings().vnext().user().ID = s }
		snEntry.OnChanged = func(s string) { ob.tlsSettings().ServerName = s }
		edEntry.OnChanged = func(s string) { ob.tlsSettings().EchDohServer = s }
		pathEntry.OnChanged = func(s string) { ob.wsSettings().Path = s }
		hostEntry.OnChanged = func(s string) { ob.wsSettings().headers().Host = s }
		userAgentEntry.OnChanged = func(s string) { ob.wsSettings().headers().UserAgent = s }

		b.container.Add(box)
	}
	b.container.Refresh()
}

// addOutbound 追加一条默认 vless + ws/tls 出站，mux 默认值与内嵌模板
// data/goout.json 保持一致（enabled=true, concurrency=4），避免两条路径产生不同默认行为。
func (b *outboundsBuilder) addOutbound() {
	n := len(b.cfg.Outbounds)
	b.cfg.Outbounds = append(b.cfg.Outbounds, &Outbound{
		Tag:      "out-" + strconv.Itoa(n+1),
		Protocol: "vless",
		Settings: &OutboundSettings{
			Vnext: []*ServerConfig{{
				Address: "127.0.0.1",
				Port:    443,
				Users:   []*UserConfig{{ID: "", Encryption: "none"}},
			}},
		},
		StreamSettings: &StreamSettings{
			Network:  "ws",
			Security: "tls",
			TLS: &TLSConfig{
				ServerName:    "",
				EchDohServer:  "",
				AllowInsecure: false,
			},
			WS: &WebSocketSettings{
				Path: "/ws",
				Headers: &WSHeaders{
					Host:      "",
					UserAgent: "",
				},
			},
		},
		Mux: &MuxConfig{
			Enabled:     true,
			Concurrency: 4,
		},
	})
	b.refresh()
}
