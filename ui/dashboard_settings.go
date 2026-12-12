// ui/dashboard_settings.go
package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/goout/core"
	"github.com/gzjjjfree/goout/data"
	"github.com/gzjjjfree/goout/service"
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
//
// 结构说明：配置加载后解析为强类型 *V2RayConfig（见 v2ray_config.go），
// 入站 / 出站 / 路由三个 tab 分别由 settings_inbounds.go、settings_outbounds.go、
// settings_rules.go 的 builder 构建；本文件只负责编排：加载合并、主设置 tab、
// Android 代理 tab、保存校验落盘与恢复默认。
func showSettingsDialog(w fyne.Window, cfg *data.Config, vpnMgr *service.VPNServiceManager, onBack func()) {
	configPath := data.ResolvePath(cfg.V2RayConfigPath)
	cfg.V2RayConfigPath = configPath
	log.Printf("[Settings] Reading config path=%s", configPath)
	fileBytes, err := os.ReadFile(configPath)
	if err == nil {
		// Android 平台归一化入站协议为 socks，使后续合并/强类型解析与 TUN 链路一致；非 Android 原样。
		fileBytes = data.NormalizeInboundsProtocol(fileBytes)
	}

	defaultBytes := data.GetDefaultConfigBytes()
	// rawCfg 保留完整原始配置（含未建模顶层字段），保存时经 V2RayConfig.Serialize
	// 把三个强类型区块写回后整体序列化。
	var rawCfg map[string]interface{}
	_ = json.Unmarshal(defaultBytes, &rawCfg)

	// finalBytes 是本次实际生效的配置来源（默认 / 合并结果），用于解析强类型模型。
	finalBytes := defaultBytes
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
	} else {
		finalBytes = mergedBytes
	}

	vcfg, parseErr := ParseV2RayConfig(finalBytes)
	if parseErr != nil {
		log.Printf("[Settings] 强类型解析配置失败，回退默认模板 err=%v", parseErr)
		configLoadWarning = fmt.Errorf("解析 V2Ray 配置结构失败: %w", parseErr)
		vcfg = &V2RayConfig{}
	}

	tunIPEntry := widget.NewEntry()
	tunIPEntry.SetText(cfg.TunIP)

	// 代理 APP 包名列表（仅 Android 支持按 APP 代理，白名单模式）
	// 注意：GoOut 自身应用永远不进 VPN（避免 VPN 流量循环），因此不在 UI 中显示，
	// 也不会出现在代理列表中。
	// 代理设置现在通过四栏界面（AppClassificationActivity）管理，
	// 白名单持久化在 Java 侧的 AppClassificationStore 中。

	// 设置代理列表（同步到 Java 侧持久化存储；读取逻辑由 resolveProxyApps 统一封装）。
	// 平台分发由 service 层 build-tag 收敛：非 Android 上 SetProxyApps 为 no-op。
	setProxyApps := func(apps []string) {
		if serr := service.SetProxyApps(apps); serr != nil {
			log.Printf("[Settings] SetProxyApps warning: %v", serr)
		}
	}

	mainForm := &widget.Form{
		Items: []*widget.FormItem{
			{Text: "TUN IP", Widget: tunIPEntry},
		},
	}

	// 构建主设置 tab
	mainTabContainer := PageContainer(
		SectionTitle("基本连接参数设置"),
		mainForm,
	)
	mainTab := mainTabContainer

	// 三个配置区块 builder：控件直接绑定强类型 V2RayConfig 字段。
	inboundsBuilder := newInboundsBuilder(w, vcfg)
	outboundsBuilder := newOutboundsBuilder(vcfg)
	routingBuilder := newRoutingBuilder(vcfg)

	inboundTab := inboundsBuilder.Tab()
	outboundTab := outboundsBuilder.Tab()

	// 构建「代理设置」tab（仅 Android）：点击 Tab 头即直接打开原生四栏界面。
	// 实现方式：利用 AppTabs.OnSelected 回调——用户点击「代理设置」Tab 头时，
	// 立即调用 service.OpenAppClassification() 通过 JNI 拉起原生
	// AppClassificationActivity（代理设置界面），同时把 Tab 切回上一个
	// Tab，保证 Tab 切换状态正确、不残留中间页、不重复创建实例。
	// 原生界面（AppClassificationActivity）自带返回按钮与系统返回键处理，
	// 返回后回到本设置对话框，Tab 状态保持不变。
	var proxyTab fyne.CanvasObject
	if platform.android {
		// 占位内容：正常情况下用户看不到（OnSelected 会立即切走），
		// 仅作为 Tab 内容的兜底展示，避免白屏闪烁。
		proxyTab = PageContainer(
			SectionTitle("应用代理设置"),
			HintText("正在打开代理设置…"),
		)
	}

	routingTab := routingBuilder.Tab()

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
	if platform.android && proxyTab != nil {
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
				if oerr := service.OpenAppClassification(); oerr != nil {
					log.Printf("[Settings] OpenAppClassification failed: %v", oerr)
					fyne.Do(func() {
						dialog.ShowError(fmt.Errorf("打开应用代理设置失败: %v", oerr), w)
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

		// 解析并同步代理 APP 白名单（单一事实来源 resolveProxyApps）：Android 持久化白名单
		// 优先、回退 cfg.ProxyApps，避免本对话框临时勾选覆盖持久化状态；非 Android 保持
		// cfg.ProxyApps 原值不清空写入（按 APP 代理仅 Android 支持）。
		cfg.ProxyApps = resolveProxyApps(cfg)

		// SocksPort 取第一个有效入站端口（与原遍历 raw inbounds 的语义一致）。
		if socksPort := inboundsBuilder.SocksPort(); socksPort > 0 {
			cfg.SocksPort = socksPort
		}

		outBytes, serErr := vcfg.Serialize(rawCfg)
		if serErr != nil {
			saveBtn.Enable()
			saveBtn.SetText("保存所有配置")
			if onBack != nil {
				onBack() // 返回主面板
			}
			fallback, _ := json.MarshalIndent(vcfg.sections(), "", "    ")
			showConfigCheckResultDialog(
				w,
				fmt.Sprintf("配置保存失败 (%v)", serErr),
				string(fallback),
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
			if writeErr := data.WriteFileAtomic(configPath, outBytes); writeErr != nil {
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
				if platform.configSavedNeedsAppRestart {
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
			if writeErr := data.WriteFileAtomic(configPath, defaultBytes); writeErr != nil {
				log.Printf("[Settings] restore-default write failed: %v", writeErr)
			}

			// 整体重置：先清空 rawCfg 再解析默认模板，避免旧配置的残留键与默认值混杂。
			for k := range rawCfg {
				delete(rawCfg, k)
			}
			if unmarshalErr := json.Unmarshal(defaultBytes, &rawCfg); unmarshalErr != nil {
				log.Printf("[Settings] restore-default parse failed: %v", unmarshalErr)
			}
			// 强类型模型原地重置（builder 持有 *V2RayConfig 引用，刷新即可见新值）。
			if resetErr := json.Unmarshal(defaultBytes, vcfg); resetErr != nil {
				log.Printf("[Settings] restore-default typed reset failed: %v", resetErr)
			}

			cfg.TunIP = "10.0.0.2"
			tunIPEntry.SetText(cfg.TunIP)

			// 重置代理 APP 列表
			cfg.ProxyApps = []string{}
			setProxyApps([]string{})

			inboundsBuilder.refresh()
			outboundsBuilder.refresh()
			routingBuilder.sync()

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
