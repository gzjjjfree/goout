// ui/dashboard_settings.go
package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/goout/core"
	"github.com/gzjjjfree/goout/data"
	"github.com/gzjjjfree/goout/service"
	"github.com/gzjjjfree/goout/util"
)

func showConfigCheckResultDialog(w fyne.Window, statusTitle string, configContent string) {
	// 使用只读 Label 展示 Config 全文，避免 Disable() 后文字颜色变灰看不清
	configLabel := widget.NewLabel(configContent)
	configLabel.Wrapping = fyne.TextWrapWord

	// 滚动容器：让 Config 全文可以上下滚动查看
	scroll := container.NewVScroll(configLabel)
	scroll.SetMinSize(fyne.NewSize(500, 350))

	statusLabel := widget.NewLabelWithStyle(statusTitle, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	statusLabel.Wrapping = fyne.TextWrapWord

	// 使用 Border 布局：状态标签和提示固定在顶部，滚动区域占据剩余全部空间
	infoBox := container.NewBorder(
		container.NewVBox(statusLabel, widget.NewLabel("Config 全文如下：")),
		nil, nil, nil,
		scroll,
	)

	dInfo := dialog.NewCustom("配置保存与 V2Ray 检查结果", "确定", infoBox, w)
	// 全屏显示：使用父窗口尺寸作为对话框尺寸
	parentSize := w.Canvas().Size()
	dialogWidth := parentSize.Width
	dialogHeight := parentSize.Height
	if dialogWidth <= 0 {
		dialogWidth = 600
	}
	if dialogHeight <= 0 {
		dialogHeight = 500
	}
	dInfo.Resize(fyne.NewSize(dialogWidth, dialogHeight))
	dInfo.Show()
}

// showSettingsDialog 在原窗口内显示设置界面（不新开窗口）。
// onBack 在用户点击返回键或保存完成后调用，用于恢复主面板内容。
func showSettingsDialog(w fyne.Window, cfg *data.Config, vpnMgr *service.VPNServiceManager, onBack func()) {
	configPath := data.ResolvePath(cfg.V2RayConfigPath)
	cfg.V2RayConfigPath = configPath
	log.Printf("[Settings] Reading config path=%s", configPath)
	fileBytes, err := os.ReadFile(configPath)
	var rawCfg map[string]interface{}

	defaultBytes := data.GetDefaultConfigBytes()
	_ = json.Unmarshal(defaultBytes, &rawCfg)

	// 记录配置加载/合并过程中的错误，稍后在 UI 中提示用户（避免静默失败）。
	var configLoadWarning error
	if err != nil {
		log.Printf("[Settings] 读取配置文件失败 path=%s err=%v", configPath, err)
		configLoadWarning = fmt.Errorf("读取配置文件失败: %w", err)
	} else if mergedBytes, mergeErr := data.MergeConfigTemplate(defaultBytes, fileBytes); mergeErr != nil {
		log.Printf("[Settings] 合并配置模板失败 err=%v", mergeErr)
		configLoadWarning = fmt.Errorf("合并配置模板失败: %w", mergeErr)
	} else if unmarshalErr := json.Unmarshal(mergedBytes, &rawCfg); unmarshalErr != nil {
		log.Printf("[Settings] 解析合并后的配置失败 err=%v", unmarshalErr)
		configLoadWarning = fmt.Errorf("解析合并后的配置失败: %w", unmarshalErr)
	}

	tunIPEntry := widget.NewEntry()
	tunIPEntry.SetText(cfg.TunIP)

	// 代理 APP 包名列表（仅 Android 支持按 APP 代理，白名单模式）
	// 注意：GoOut 自身应用永远不进 VPN（避免 VPN 流量循环），因此不在 UI 中显示，
	// 也不会出现在代理列表中。
	// 代理设置现在通过四栏界面（AppClassificationActivity）管理，
	// 白名单持久化在 Java 侧的 AppClassificationStore 中。
	var mainTabContainer *fyne.Container

	// 获取当前代理列表（从 Java 侧持久化存储读取）
	getProxyApps := func() []string {
		if runtime.GOOS != "android" {
			return []string{}
		}
		// 从 Java 侧读取持久化的白名单
		persistedJson, err := service.GetProxyAppsJson()
		if err != nil || persistedJson == "" || persistedJson == "[]" {
			return []string{}
		}
		var result []string
		if jsonErr := json.Unmarshal([]byte(persistedJson), &result); jsonErr != nil {
			log.Printf("[Settings] Failed to parse persisted proxy apps: %v", jsonErr)
			return []string{}
		}
		return result
	}

	// 设置代理列表（同步到 Java 侧持久化存储）
	setProxyApps := func(apps []string) {
		if runtime.GOOS != "android" {
			return
		}
		// 同步到 Java 侧
		if err := service.SetProxyApps(apps); err != nil {
			log.Printf("[Settings] SetProxyApps warning: %v", err)
		}
	}

	mainForm := &widget.Form{
		Items: []*widget.FormItem{
			{Text: "TUN IP", Widget: tunIPEntry},
		},
	}

	// 构建主设置 tab
	mainTabContainer = PageContainer(
		SectionTitle("基本连接参数设置"),
		mainForm,
	)
	mainTab := mainTabContainer

	// 构建「代理设置」tab（仅 Android）：点击 Tab 头即直接打开原生四栏界面。
	// 实现方式：利用 AppTabs.OnSelected 回调——用户点击「代理设置」Tab 头时，
	// 立即调用 service.OpenAppClassification() 通过 JNI 拉起原生
	// AppClassificationActivity（代理设置界面），同时把 Tab 切回上一个
	// Tab，保证 Tab 切换状态正确、不残留中间页、不重复创建实例。
	// 原生界面（AppClassificationActivity）自带返回按钮与系统返回键处理，
	// 返回后回到本设置对话框，Tab 状态保持不变。
	var proxyTab fyne.CanvasObject
	if runtime.GOOS == "android" {
		// 占位内容：正常情况下用户看不到（OnSelected 会立即切走），
		// 仅作为 Tab 内容的兜底展示，避免白屏闪烁。
		proxyTab = PageContainer(
			SectionTitle("应用代理设置"),
			HintText("正在打开代理设置…"),
		)
	}

	inboundsContainer := container.NewVBox()
	var updateInboundsUI func()

	getInboundsList := func() []interface{} {
		if rawCfg["inbounds"] != nil {
			if list, ok := rawCfg["inbounds"].([]interface{}); ok {
				return list
			}
		}
		return []interface{}{}
	}

	updateInboundsUI = func() {
		inboundsContainer.Objects = nil
		inboundsList := getInboundsList()

		for i, item := range inboundsList {
			inboundMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}

			// 屏蔽 tag=all 的入站设置（全流量代理入站），不在 UI 中显示
			if t, ok := inboundMap["tag"].(string); ok && t == "all" {
				continue
			}

			tagEntry := widget.NewEntry()
			if t, ok := inboundMap["tag"].(string); ok {
				tagEntry.SetText(t)
			}
			portEntryItem := widget.NewEntry()
			if pVal, exists := inboundMap["port"]; exists && pVal != nil {
				portEntryItem.SetText(fmt.Sprintf("%v", pVal))
			}
			listenEntry := widget.NewEntry()
			if l, ok := inboundMap["listen"].(string); ok {
				listenEntry.SetText(l)
			}
			protoEntry := widget.NewEntry()
			if pr, ok := inboundMap["protocol"].(string); ok {
				protoEntry.SetText(pr)
			}
			if runtime.GOOS == "android" {
				// Android 下入站协议恒定为 socks，不可更改
				protoEntry.SetText("socks")
				protoEntry.Disable()
				inboundMap["protocol"] = "socks"
			}

			idx := i
			delBtn := SecondaryButton("删除此入站", func() {
				list := getInboundsList()
				if idx >= 0 && idx < len(list) {
					list = append(list[:idx], list[idx+1:]...)
					rawCfg["inbounds"] = list
					updateInboundsUI()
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

			tagEntry.OnChanged = func(s string) { inboundMap["tag"] = s }
			portEntryItem.OnChanged = func(s string) {
				if pi, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && pi > 0 {
					inboundMap["port"] = pi
					// 10910 为全流量代理入站（tag=all）的端口，其他入站不应占用
					if pi == 10910 {
						allPort := false
						for _, it := range getInboundsList() {
							if m, ok := it.(map[string]interface{}); ok {
								if t, ok := m["tag"].(string); ok && t == "all" {
									if p := util.ParsePortToInt(m["port"]); p == 10910 {
										allPort = true
										break
									}
								}
							}
						}
						if allPort {
							dialog.ShowError(fmt.Errorf("10910 端口已被全流量代理入站（tag=all）占用，此端口为全流量代理，请勿在其他入站中使用。"), w)
						}
					}
				}
			}
			listenEntry.OnChanged = func(s string) { inboundMap["listen"] = s }
			protoEntry.OnChanged = func(s string) {
				if runtime.GOOS == "android" {
					inboundMap["protocol"] = "socks"
					return
				}
				inboundMap["protocol"] = s
			}

			inboundsContainer.Add(box)
		}
		inboundsContainer.Refresh()
	}
	updateInboundsUI()

	addInboundBtn := PrimaryButton("增加入站", func() {
		list := getInboundsList()
		newInbound := map[string]interface{}{
			"tag":      "in-" + strconv.Itoa(len(list)+1),
			"port":     10808 + len(list),
			"listen":   "127.0.0.1",
			"protocol": "socks",
			"sniffing": map[string]interface{}{
				"enabled": true,
				"destOverride": []interface{}{
					"http",
					"tls",
				},
				"metadataOnly": false,
			},
			"settings": map[string]interface{}{
				"auth":    "noauth",
				"udp":     true,
				"ip":      nil,
				"address": nil,
				"clients": nil,
			},
			"streamSettings": nil,
		}
		list = append(list, newInbound)
		rawCfg["inbounds"] = list
		updateInboundsUI()
	})

	inboundTab := container.NewBorder(addInboundBtn, nil, nil, nil, container.NewVScroll(inboundsContainer))

	outboundsContainer := container.NewVBox()
	var updateOutboundsUI func()

	getOutboundsList := func() []interface{} {
		if rawCfg["outbounds"] != nil {
			if list, ok := rawCfg["outbounds"].([]interface{}); ok {
				return list
			}
		}
		return []interface{}{}
	}

	updateOutboundsUI = func() {
		outboundsContainer.Objects = nil
		outboundsList := getOutboundsList()

		for i, item := range outboundsList {
			outMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}

			if pr, ok := outMap["protocol"].(string); ok {
				if pr == "freedom" || pr == "blackhole" {
					continue
				}
			}

			tagEntry := widget.NewEntry()
			if t, ok := outMap["tag"].(string); ok {
				tagEntry.SetText(t)
			}
			protoEntry := widget.NewEntry()
			if pr, ok := outMap["protocol"].(string); ok {
				protoEntry.SetText(pr)
			}

			var address, id, serverName, echDohServer, path, host, userAgent string
			var port int

			if settings, ok := outMap["settings"].(map[string]interface{}); ok {
				if vnext, ok := settings["vnext"].([]interface{}); ok && len(vnext) > 0 {
					if vn, ok := vnext[0].(map[string]interface{}); ok {
						if addr, ok := vn["address"].(string); ok {
							address = addr
						}
						if p, ok := vn["port"].(float64); ok {
							port = int(p)
						} else if p, ok := vn["port"].(int); ok {
							port = p
						}
						if users, ok := vn["users"].([]interface{}); ok && len(users) > 0 {
							if u, ok := users[0].(map[string]interface{}); ok {
								if uid, ok := u["id"].(string); ok {
									id = uid
								}
							}
						}
					}
				}
			}

			if stream, ok := outMap["streamSettings"].(map[string]interface{}); ok {
				if tls, ok := stream["tlsSettings"].(map[string]interface{}); ok {
					if sn, ok := tls["serverName"].(string); ok {
						serverName = sn
					}
					if ed, ok := tls["echDohServer"].(string); ok {
						echDohServer = ed
					}
				}
				if ws, ok := stream["wsSettings"].(map[string]interface{}); ok {
					if pth, ok := ws["path"].(string); ok {
						path = pth
					}
					if headers, ok := ws["headers"].(map[string]interface{}); ok {
						if h, ok := headers["Host"].(string); ok {
							host = h
						}
						if ua, ok := headers["User-Agent"].(string); ok {
							userAgent = ua
						}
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
			if mux, ok := outMap["mux"].(map[string]interface{}); ok {
				if e, ok := mux["enabled"].(bool); ok {
					muxEnabled = e
				}
			}
			muxCheck := widget.NewCheck("启用 Mux", func(checked bool) {})
			muxCheck.SetChecked(muxEnabled)
			muxCheck.OnChanged = func(checked bool) {
				mux, _ := outMap["mux"].(map[string]interface{})
				if mux == nil {
					mux = make(map[string]interface{})
					outMap["mux"] = mux
				}
				mux["enabled"] = checked
			}

			idx := i
			delBtn := SecondaryButton("删除此出站", func() {
				list := getOutboundsList()
				if idx >= 0 && idx < len(list) {
					list = append(list[:idx], list[idx+1:]...)
					rawCfg["outbounds"] = list
					updateOutboundsUI()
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

			tagEntry.OnChanged = func(s string) { outMap["tag"] = s }
			protoEntry.OnChanged = func(s string) { outMap["protocol"] = s }
			addrEntryItem.OnChanged = func(s string) {
				settings, _ := outMap["settings"].(map[string]interface{})
				if settings == nil {
					settings = make(map[string]interface{})
					outMap["settings"] = settings
				}
				vnext, _ := settings["vnext"].([]interface{})
				var vn map[string]interface{}
				if len(vnext) > 0 {
					vn, _ = vnext[0].(map[string]interface{})
				}
				if vn == nil {
					vn = make(map[string]interface{})
					vnext = []interface{}{vn}
					settings["vnext"] = vnext
				}
				vn["address"] = s
			}
			portEntryItem.OnChanged = func(s string) {
				pi, err := strconv.Atoi(strings.TrimSpace(s))
				if err != nil {
					return
				}
				settings, _ := outMap["settings"].(map[string]interface{})
				if settings == nil {
					settings = make(map[string]interface{})
					outMap["settings"] = settings
				}
				vnext, _ := settings["vnext"].([]interface{})
				var vn map[string]interface{}
				if len(vnext) > 0 {
					vn, _ = vnext[0].(map[string]interface{})
				}
				if vn == nil {
					vn = make(map[string]interface{})
					vnext = []interface{}{vn}
					settings["vnext"] = vnext
				}
				vn["port"] = pi
			}
			idEntry.OnChanged = func(s string) {
				settings, _ := outMap["settings"].(map[string]interface{})
				if settings == nil {
					settings = make(map[string]interface{})
					outMap["settings"] = settings
				}
				vnext, _ := settings["vnext"].([]interface{})
				var vn map[string]interface{}
				if len(vnext) > 0 {
					vn, _ = vnext[0].(map[string]interface{})
				}
				if vn == nil {
					vn = make(map[string]interface{})
					vnext = []interface{}{vn}
					settings["vnext"] = vnext
				}
				users, _ := vn["users"].([]interface{})
				var u map[string]interface{}
				if len(users) > 0 {
					u, _ = users[0].(map[string]interface{})
				}
				if u == nil {
					u = map[string]interface{}{"encryption": "none"}
					users = []interface{}{u}
					vn["users"] = users
				}
				u["id"] = s
			}
			snEntry.OnChanged = func(s string) {
				stream, _ := outMap["streamSettings"].(map[string]interface{})
				if stream == nil {
					stream = make(map[string]interface{})
					outMap["streamSettings"] = stream
				}
				tls, _ := stream["tlsSettings"].(map[string]interface{})
				if tls == nil {
					tls = make(map[string]interface{})
					stream["tlsSettings"] = tls
				}
				tls["serverName"] = s
			}
			edEntry.OnChanged = func(s string) {
				stream, _ := outMap["streamSettings"].(map[string]interface{})
				if stream == nil {
					stream = make(map[string]interface{})
					outMap["streamSettings"] = stream
				}
				tls, _ := stream["tlsSettings"].(map[string]interface{})
				if tls == nil {
					tls = make(map[string]interface{})
					stream["tlsSettings"] = tls
				}
				tls["echDohServer"] = s
			}
			pathEntry.OnChanged = func(s string) {
				stream, _ := outMap["streamSettings"].(map[string]interface{})
				if stream == nil {
					stream = make(map[string]interface{})
					outMap["streamSettings"] = stream
				}
				ws, _ := stream["wsSettings"].(map[string]interface{})
				if ws == nil {
					ws = make(map[string]interface{})
					stream["wsSettings"] = ws
				}
				ws["path"] = s
			}
			hostEntry.OnChanged = func(s string) {
				stream, _ := outMap["streamSettings"].(map[string]interface{})
				if stream == nil {
					stream = make(map[string]interface{})
					outMap["streamSettings"] = stream
				}
				ws, _ := stream["wsSettings"].(map[string]interface{})
				if ws == nil {
					ws = make(map[string]interface{})
					stream["wsSettings"] = ws
				}
				headers, _ := ws["headers"].(map[string]interface{})
				if headers == nil {
					headers = make(map[string]interface{})
					ws["headers"] = headers
				}
				headers["Host"] = s
			}
			userAgentEntry.OnChanged = func(s string) {
				stream, _ := outMap["streamSettings"].(map[string]interface{})
				if stream == nil {
					stream = make(map[string]interface{})
					outMap["streamSettings"] = stream
				}
				ws, _ := stream["wsSettings"].(map[string]interface{})
				if ws == nil {
					ws = make(map[string]interface{})
					stream["wsSettings"] = ws
				}
				headers, _ := ws["headers"].(map[string]interface{})
				if headers == nil {
					headers = make(map[string]interface{})
					ws["headers"] = headers
				}
				headers["User-Agent"] = s
			}

			outboundsContainer.Add(box)
		}
		outboundsContainer.Refresh()
	}
	updateOutboundsUI()

	addOutboundBtn := PrimaryButton("增加出站", func() {
		list := getOutboundsList()
		newOut := map[string]interface{}{
			"tag":      "out-" + strconv.Itoa(len(list)+1),
			"protocol": "vless",
			"settings": map[string]interface{}{
				"vnext": []interface{}{
					map[string]interface{}{
						"address": "127.0.0.1",
						"port":    443,
						"users": []interface{}{
							map[string]interface{}{
								"id":         "",
								"encryption": "none",
							},
						},
					},
				},
			},
			"streamSettings": map[string]interface{}{
				"network":  "ws",
				"security": "tls",
				"tlsSettings": map[string]interface{}{
					"serverName":    "",
					"echDohServer":  "",
					"allowInsecure": false,
				},
				"wsSettings": map[string]interface{}{
					"path": "/ws",
					"headers": map[string]interface{}{
						"Host":       "",
						"User-Agent": "",
					},
				},
			},
			"mux": map[string]interface{}{
				"enabled":     true,
				"concurrency": 8,
			},
		}
		list = append(list, newOut)
		rawCfg["outbounds"] = list
		updateOutboundsUI()
	})

	outboundTab := container.NewBorder(addOutboundBtn, nil, nil, nil, container.NewVScroll(outboundsContainer))

	// 通过 rawCfg["routing"] 统一访问，避免局部变量重赋值导致闭包捕获过期引用。
	// 每次需要 routing map 时都从 rawCfg 重新获取，确保始终指向当前有效对象。
	getRoutingMap := func() map[string]interface{} {
		rm, _ := rawCfg["routing"].(map[string]interface{})
		if rm == nil {
			rm = make(map[string]interface{})
			rawCfg["routing"] = rm
		}
		return rm
	}

	domainStrategyEntry := widget.NewEntry()
	if ds, ok := getRoutingMap()["domainStrategy"].(string); ok {
		domainStrategyEntry.SetText(ds)
	}
	domainStrategyEntry.OnChanged = func(s string) {
		getRoutingMap()["domainStrategy"] = s
	}

	hasBalancer := false
	if lst, ok := getRoutingMap()["balancers"].([]interface{}); ok {
		for _, item := range lst {
			if bMap, ok := item.(map[string]interface{}); ok {
				if bMap["tag"] == "cdn-balancer-proxy" {
					hasBalancer = true
					break
				}
			}
		}
	}
	if !hasBalancer {
		getRoutingMap()["balancers"] = []interface{}{
			map[string]interface{}{
				"tag":      "cdn-balancer-proxy",
				"selector": []interface{}{"cdn-"},
				"strategy": map[string]interface{}{"type": "random"},
			},
		}
	}

	rulesContainer := container.NewVBox()
	var updateRulesUI func()
	getRulesList := func() []interface{} {
		rm := getRoutingMap()
		if rm["rules"] != nil {
			if list, ok := rm["rules"].([]interface{}); ok {
				return list
			}
		}
		return []interface{}{}
	}

	updateRulesUI = func() {
		rulesContainer.Objects = nil
		list := getRulesList()
		for i, item := range list {
			rMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}

			outboundTagEntry := widget.NewEntry()
			if ot, ok := rMap["outboundTag"].(string); ok {
				outboundTagEntry.SetText(ot)
			}
			balancerTagEntry := widget.NewEntry()
			if bt, ok := rMap["balancerTag"].(string); ok {
				balancerTagEntry.SetText(bt)
			}

			var portStr string
			if pVal, exists := rMap["port"]; exists && pVal != nil {
				switch p := pVal.(type) {
				case float64:
					portStr = strconv.Itoa(int(p))
				case int:
					portStr = strconv.Itoa(p)
				case string:
					portStr = p
				default:
					portStr = fmt.Sprintf("%v", pVal)
				}
			}

			var inboundTagsStr string
			if its, ok := rMap["inboundTag"].([]interface{}); ok {
				var strs []string
				for _, s := range its {
					if str, ok := s.(string); ok {
						strs = append(strs, str)
					}
				}
				inboundTagsStr = strings.Join(strs, ",")
			} else if its, ok := rMap["inboundTag"].(string); ok {
				inboundTagsStr = its
			}

			var domainStr string
			if ds, ok := rMap["domain"].([]interface{}); ok {
				var strs []string
				for _, s := range ds {
					if str, ok := s.(string); ok {
						strs = append(strs, str)
					}
				}
				domainStr = strings.Join(strs, "\n")
			} else if ds, ok := rMap["domain"].(string); ok {
				domainStr = ds
			}

			var ipStr string
			if ips, ok := rMap["ip"].([]interface{}); ok {
				var strs []string
				for _, s := range ips {
					if str, ok := s.(string); ok {
						strs = append(strs, str)
					}
				}
				ipStr = strings.Join(strs, "\n")
			} else if ips, ok := rMap["ip"].(string); ok {
				ipStr = ips
			}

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
				lst := getRulesList()
				if idx >= 0 && idx < len(lst) {
					lst = append(lst[:idx], lst[idx+1:]...)
					getRoutingMap()["rules"] = lst
					updateRulesUI()
				}
			})

			upBtn := SecondaryButton("↑ 上移一位", func() {
				lst := getRulesList()
				if idx > 0 && idx < len(lst) {
					lst[idx-1], lst[idx] = lst[idx], lst[idx-1]
					getRoutingMap()["rules"] = lst
					updateRulesUI()
				}
			})
			if idx == 0 {
				upBtn.Disable()
			}
			dnBtn := SecondaryButton("↓ 下移一位", func() {
				lst := getRulesList()
				if idx >= 0 && idx < len(lst)-1 {
					lst[idx+1], lst[idx] = lst[idx], lst[idx+1]
					getRoutingMap()["rules"] = lst
					updateRulesUI()
				}
			})
			if idx >= len(getRulesList())-1 {
				dnBtn.Disable()
			}

			outboundTagEntry.OnChanged = func(s string) { rMap["outboundTag"] = s }
			balancerTagEntry.OnChanged = func(s string) { rMap["balancerTag"] = s }
			portEntry.OnChanged = func(s string) {
				trimmed := strings.TrimSpace(s)
				if trimmed == "" {
					delete(rMap, "port")
					return
				}
				if pi, err := strconv.Atoi(trimmed); err == nil {
					rMap["port"] = pi
				} else {
					rMap["port"] = trimmed
				}
			}
			itEntry.OnChanged = func(s string) {
				parts := strings.Split(s, ",")
				var clean []interface{}
				for _, p := range parts {
					trim := strings.TrimSpace(p)
					if trim != "" {
						clean = append(clean, trim)
					}
				}
				rMap["inboundTag"] = clean
			}
			domEntry.OnChanged = func(s string) {
				lines := strings.Split(s, "\n")
				var clean []interface{}
				for _, l := range lines {
					trim := strings.TrimSpace(l)
					if trim != "" {
						clean = append(clean, trim)
					}
				}
				rMap["domain"] = clean
			}
			ipEntry.OnChanged = func(s string) {
				lines := strings.Split(s, "\n")
				var clean []interface{}
				for _, l := range lines {
					trim := strings.TrimSpace(l)
					if trim != "" {
						clean = append(clean, trim)
					}
				}
				rMap["ip"] = clean
			}

			// 规则区块包成卡片面，建立区块层次。
			rulesContainer.Add(Card(PageContainer(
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
		rulesContainer.Refresh()
	}
	updateRulesUI()

	addRuleBtn := PrimaryButton("增加路由(规则)", func() {
		lst := getRulesList()
		newR := map[string]interface{}{
			"type":        "field",
			"outboundTag": "direct",
		}
		lst = append(lst, newR)
		getRoutingMap()["rules"] = lst
		updateRulesUI()
	})

	routingTab := PageContainer(
		widget.NewForm(&widget.FormItem{Text: "DomainStrategy", Widget: domainStrategyEntry}),
		SectionTitle("负载均衡器 (Balancers):"),
		HintText("平衡器 Tag : cdn-balancer-proxy"),
		widget.NewSeparator(),
		SectionTitle("分流规则 (Rules):"),
		addRuleBtn,
		rulesContainer,
	)

	tabs := container.NewAppTabs(
		container.NewTabItem("主设置", mainTab),
		container.NewTabItem("入站设置", inboundTab),
		container.NewTabItem("出站设置", outboundTab),
		container.NewTabItem("路由设置", container.NewVScroll(routingTab)),
	)
	// Android：添加「代理设置」tab。
	// 点击 Tab 头即直接打开原生代理设置界面（AppClassificationActivity）：
	// 通过 OnSelected 回调在 Tab 被选中时立即拉起原生界面，并把 Tab
	// 切回上一个 Tab（避免中间页残留、Tab 状态错乱）。
	// 防重复：proxyOpening 标志保证 JNI 调用期间重复点击不会重复创建实例。
	var proxyTabItem *container.TabItem
	if runtime.GOOS == "android" && proxyTab != nil {
		proxyTabItem = container.NewTabItem("代理设置", proxyTab)
		tabs.Append(proxyTabItem)

		var proxyOpening bool
		var lastSelectedIndex int
		tabs.OnSelected = func(item *container.TabItem) {
			if item != proxyTabItem {
				lastSelectedIndex = tabs.SelectedIndex()
				return
			}
			// 点击「代理设置」Tab：立即打开原生代理设置界面。
			if proxyOpening {
				// 已在打开过程中：忽略重复点击，避免重复创建实例。
				return
			}
			proxyOpening = true
			// 先把 Tab 切回上一个 Tab，保证 Tab 切换状态正确、
			// 不残留"代理设置"中间页（SelectIndex 不会递归触发 OnSelected，
			// 因为 selectIndex 内部直接 set + Refresh，回调只在用户点击时触发）。
			if lastSelectedIndex >= 0 && lastSelectedIndex < len(tabs.Items) {
				tabs.SelectIndex(lastSelectedIndex)
			}
			go func() {
				defer func() { proxyOpening = false }()
				if err := service.OpenAppClassification(); err != nil {
					log.Printf("[Settings] OpenAppClassification failed: %v", err)
					fyne.Do(func() {
						dialog.ShowError(fmt.Errorf("打开应用代理设置失败: %v", err), w)
					})
				}
			}()
		}
	}

	var lastCheckedConfigHash string
	var hashMu sync.Mutex
	var saveBtn *widget.Button

	saveBtn = PrimaryButton("保存所有配置", func() {
		saveBtn.Disable()
		saveBtn.SetText("正在检查配置...")

		cfg.TunIP = tunIPEntry.Text
		vpnMgr.SetTunIP(cfg.TunIP)

		// 解析代理 APP 包名列表
		cfg.ProxyApps = getProxyApps()

		// Android：保存后立即同步代理 APP 列表到 Java 侧。
		// 若 Java 侧存在四栏界面持久化的白名单（AppClassificationStore），
		// 优先使用持久化白名单（它是用户分类勾选的最终结果），
		// 避免本对话框的临时勾选覆盖持久化状态。
		if runtime.GOOS == "android" {
			persistedJson, perr := service.GetProxyAppsJson()
			if perr == nil && persistedJson != "" && persistedJson != "[]" {
				var persisted []string
				if jsonErr := json.Unmarshal([]byte(persistedJson), &persisted); jsonErr == nil && len(persisted) > 0 {
					cfg.ProxyApps = persisted
					log.Printf("[Settings] Using persisted whitelist from AppClassificationStore (%d apps)", len(persisted))
				}
			}
			if err := service.SetProxyApps(cfg.ProxyApps); err != nil {
				log.Printf("[Settings] SetProxyApps warning: %v", err)
			}
		}

		if inbounds, ok := rawCfg["inbounds"].([]interface{}); ok && len(inbounds) > 0 {
			for _, ib := range inbounds {
				if ibMap, ok := ib.(map[string]interface{}); ok {
					if p := util.ParsePortToInt(ibMap["port"]); p > 0 {
						cfg.SocksPort = p
						break
					}
				}
			}
		}

		outBytes, err := json.MarshalIndent(rawCfg, "", "    ")
		if err != nil {
			saveBtn.Enable()
			saveBtn.SetText("保存所有配置")
			if onBack != nil {
				onBack() // 返回主面板
			}
			showConfigCheckResultDialog(
				w,
				fmt.Sprintf("配置保存失败 (JSON 序列化失败: %v)", err),
				fmt.Sprintf("%v", rawCfg),
			)
			return
		}

		if mergedBytes, mergeErr := data.MergeConfigTemplate(data.GetDefaultConfigBytes(), outBytes); mergeErr == nil {
			outBytes = mergedBytes
		}

		hashBytes := sha256.Sum256(outBytes)
		currentHash := hex.EncodeToString(hashBytes[:])

		hashMu.Lock()
		sameHash := currentHash == lastCheckedConfigHash
		hashMu.Unlock()

		// persistSavedFiles 把校验通过的配置落盘（V2Ray 配置 + data.Config 快照）。
		// 任一写入失败都必须上报：磁盘满/权限不足时文件实际未更新，静默成功会让
		// 用户误以为重启后会使用新配置（旧文件仍在，下次启动继续使用旧配置）。
		persistSavedFiles := func() error {
			if writeErr := os.WriteFile(configPath, outBytes, 0644); writeErr != nil {
				return fmt.Errorf("写入配置文件 %s 失败: %w", configPath, writeErr)
			}
			if saveErr := data.SaveConfig("config_save.json", cfg); saveErr != nil {
				return fmt.Errorf("保存 config_save.json 失败: %w", saveErr)
			}
			return nil
		}

		if sameHash {
			// 配置与上次"校验 + 落盘均成功"的哈希一致：跳过核心检查，仅重新落盘确认。
			saveBtn.Enable()
			saveBtn.SetText("保存所有配置")
			if onBack != nil {
				onBack() // 返回主面板
			}
			if writeErr := persistSavedFiles(); writeErr != nil {
				log.Printf("[Settings] Unchanged-config save failed: %v", writeErr)
				showConfigCheckResultDialog(
					w,
					fmt.Sprintf("配置保存失败（写入文件失败）：%v\n本次配置未保存或未生效，请检查磁盘空间与文件权限后重试。", writeErr),
					string(outBytes),
				)
				return
			}
			showConfigCheckResultDialog(
				w,
				"配置保存成功 (配置未修改，跳过重复核心检查)！",
				string(outBytes),
			)
			return
		}

		// 捕获当前 UI 引用，goroutine 回调中做 nil 检查，
		// 避免界面已切换/销毁后访问已释放的控件导致 panic。
		btn := saveBtn
		back := onBack
		win := w
		go func(cfgBytes []byte, hashStr string) {
			restoreUI := func() {
				fyne.Do(func() {
					if btn != nil {
						btn.Enable()
						btn.SetText("保存所有配置")
					}
					if back != nil {
						back() // 返回主面板
					}
				})
			}

			defer func() {
				if r := recover(); r != nil {
					log.Printf("[Settings] CheckConfig goroutine panic recovered: %v\n%s", r, debug.Stack())
					restoreUI()
					fyne.Do(func() {
						if win != nil {
							showConfigCheckResultDialog(
								win,
								fmt.Sprintf("配置已写入文件，但 V2Ray 核心检查发生异常: %v", r),
								string(cfgBytes),
							)
						}
					})
				}
			}()

			mgr := core.GetManager(nil)
			// 节点未填写完整（空模板/缺少 UUID）时拦截核心检查：
			// 避免向用户展示晦涩的 "invalid UUID" 底层错误，改为清晰引导。
			if validateErr := core.ValidateProxyConfig(cfgBytes); validateErr != nil {
				log.Printf("[Settings] CheckConfig skipped, proxy not configured: %v", validateErr)
				restoreUI()
				fyne.Do(func() {
					if win == nil {
						return
					}
					showConfigCheckResultDialog(
						win,
						fmt.Sprintf("配置保存失败（节点信息不完整，未执行核心检查）：%v\n本次配置未保存或未生效。请在「出站设置」中填写 Address / ID（UUID），或导入订阅配置后再次保存。", validateErr),
						string(cfgBytes),
					)
				})
				return
			}
			if checkErr := mgr.CheckConfig(cfgBytes); checkErr != nil {
				log.Printf("[Settings] V2Ray CheckConfig failed: %v", checkErr)
				restoreUI()
				fyne.Do(func() {
					if win != nil {
						showConfigCheckResultDialog(
							win,
							fmt.Sprintf("配置保存失败（V2Ray 核心检查未通过）：%v\n本次配置未写入文件，重启后仍会使用旧配置。", checkErr),
							string(cfgBytes),
						)
					}
				})
				return
			}

			// 校验通过后才落盘；落盘失败不能误报成功（磁盘满/权限不足时文件未更新）。
			if writeErr := persistSavedFiles(); writeErr != nil {
				log.Printf("[Settings] CheckConfig passed but save failed: %v", writeErr)
				restoreUI()
				fyne.Do(func() {
					if win != nil {
						showConfigCheckResultDialog(
							win,
							fmt.Sprintf("配置校验通过但保存失败：%v\n本次配置未保存或未生效，请检查磁盘空间与文件权限后重试。", writeErr),
							string(cfgBytes),
						)
					}
				})
				return
			}

			hashMu.Lock()
			lastCheckedConfigHash = hashStr
			hashMu.Unlock()

			restoreUI()
			fyne.Do(func() {
				if win == nil {
					return
				}
				successMsg := "配置保存成功，V2Ray 核心检查通过！"
				if runtime.GOOS == "android" {
					successMsg = "配置保存成功，监听端口已修改，请重启应用后生效！"
				}
				showConfigCheckResultDialog(
					win,
					successMsg,
					string(cfgBytes),
				)
			})
		}(outBytes, currentHash)
	})

	restoreDefaultBtn := SecondaryButton("恢复默认", func() {
		dialog.ShowConfirm("确认", "确定要恢复默认设置吗？这将重载内置的空模板配置（服务器地址与 UUID 为空），你需要重新填写 VLESS 节点信息或导入订阅后才能启动。", func(ok bool) {
			if !ok {
				return
			}
			defaultBytes := data.GetDefaultConfigBytes()
			_ = os.WriteFile(configPath, defaultBytes, 0644)

			_ = json.Unmarshal(defaultBytes, &rawCfg)
			cfg.TunIP = "10.0.0.2"
			tunIPEntry.SetText(cfg.TunIP)

			// 重置代理 APP 列表
			cfg.ProxyApps = []string{}
			setProxyApps([]string{})

			updateInboundsUI()
			updateOutboundsUI()

			// 恢复默认后重新获取 routing map（可能已被替换为新对象）
			rm := getRoutingMap()
			if ds, ok := rm["domainStrategy"].(string); ok {
				domainStrategyEntry.SetText(ds)
			} else {
				domainStrategyEntry.SetText("")
			}
			updateRulesUI()

			dialog.ShowInformation("成功", "已成功恢复默认设置！", w)
		}, w)
	})

	// 底部操作栏：右对齐主按钮，与内容区用分隔线区分（Fyne 无 elevation）。
	bottomContainer := container.NewVBox(
		widget.NewSeparator(),
		container.NewPadded(container.NewHBox(
			restoreDefaultBtn, saveBtn,
		)),
	)

	// 在原窗口内切换内容显示设置界面：Fyne 对话框始终渲染标题行（与工具栏
	// 内标题重复），故不用对话框；直接 w.SetContent 替换主面板，返回时恢复。
	topBar := Toolbar("系统与代理设置", func() {
		if onBack != nil {
			onBack()
		}
	})
	dialogContent := container.NewBorder(topBar, bottomContainer, nil, nil, tabs)

	w.SetContent(dialogContent)

	// 配置加载/合并失败时提示用户（界面已显示，避免阻塞）。
	if configLoadWarning != nil {
		dialog.ShowError(fmt.Errorf("加载配置时出现问题，已回退到默认配置：%v", configLoadWarning), w)
	}
}
