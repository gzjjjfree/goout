// ui/dashboard.go
package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/goout/core"
	"github.com/gzjjjfree/goout/data"
	"github.com/gzjjjfree/goout/service"
	"github.com/gzjjjfree/goout/util"
)

var Version = "1.0.0"

const (
	dashboardMaxLogLines   = 200
	dashboardMaxLineChars  = 4096
	dashboardLogChanCap    = 1024
	dashboardFlushInterval = 250 * time.Millisecond
)

func sanitizeDashboardLine(line string) string {
	cleaned := strings.TrimRight(line, "\r\n")
	if len(cleaned) > dashboardMaxLineChars {
		return cleaned[:dashboardMaxLineChars] + "...(截断)"
	}
	return cleaned
}

func appendBoundedLogLines(existing []string, rawMsgs []string) []string {
	for _, msg := range rawMsgs {
		for _, part := range strings.Split(msg, "\n") {
			line := sanitizeDashboardLine(part)
			if line == "" {
				continue
			}
			existing = append(existing, line)
		}
	}
	if len(existing) > dashboardMaxLogLines {
		existing = existing[len(existing)-dashboardMaxLogLines:]
	}
	return existing
}

// resolveSharedV2RayConfig 统一解析 V2Ray 配置文件与入站端口，供 V2Ray 与 VPN 共同使用。
func resolveSharedV2RayConfig(cfg *data.Config) (string, []byte, int, error) {
	configPath := data.ResolvePath(strings.TrimSpace(cfg.V2RayConfigPath))
	cfg.V2RayConfigPath = configPath

	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		dir := filepath.Dir(configPath)
		if dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0755)
		}
		defaultBytes := data.GetDefaultConfigBytes()
		if writeErr := os.WriteFile(configPath, defaultBytes, 0644); writeErr != nil {
			return configPath, nil, cfg.SocksPort, err
		}
		configBytes, err = os.ReadFile(configPath)
		if err != nil {
			return configPath, nil, cfg.SocksPort, err
		}
	}

	socksPort := cfg.SocksPort
	var rawCfg map[string]interface{}
	if jsonErr := json.Unmarshal(configBytes, &rawCfg); jsonErr == nil {
		if inbounds, ok := rawCfg["inbounds"].([]interface{}); ok {
			for _, ib := range inbounds {
				if ibMap, ok := ib.(map[string]interface{}); ok {
					if p := util.ParsePortToInt(ibMap["port"]); p > 0 {
						socksPort = p
						break
					}
				}
			}
		}
	}
	if socksPort <= 0 {
		socksPort = 10909
	}
	cfg.SocksPort = socksPort

	return configPath, configBytes, socksPort, nil
}

func syncLineSelectionToConfig(cfg *data.Config) {
	configPath := data.ResolvePath(strings.TrimSpace(cfg.V2RayConfigPath))
	cfg.V2RayConfigPath = configPath

	lineSelection := strings.TrimSpace(cfg.LineSelection)
	if lineSelection == "" {
		lineSelection = "移动线路"
	}

	content, err := os.ReadFile(configPath)
	if err != nil {
		log.Printf("[LineSync] 读取配置文件失败 path=%s err=%v", configPath, err)
		return
	}
	var raw map[string]interface{}
	if json.Unmarshal(content, &raw) != nil {
		log.Printf("[LineSync] 解析配置文件失败 path=%s", configPath)
		return
	}
	if current, ok := raw["line_selection"].(string); ok && current == lineSelection {
		return
	}
	raw["line_selection"] = lineSelection
	outBytes, err := json.MarshalIndent(raw, "", "    ")
	if err != nil {
		log.Printf("[LineSync] 序列化配置失败 err=%v", err)
		return
	}
	if err := os.WriteFile(configPath, outBytes, 0644); err != nil {
		log.Printf("[LineSync] 写入配置文件失败 path=%s err=%v", configPath, err)
	}
}

func SetupDashboard(w fyne.Window) {
	cfg, err := data.LoadConfig("config_save.json")
	if err != nil {
		// LoadConfig 在文件不存在/损坏时仍会返回可用的默认配置（回退语义），
		// 这里只需记录日志；仅当 cfg 为 nil（极端情况）时才使用硬编码兜底。
		log.Printf("[Dashboard] LoadConfig warning: %v", err)
		if cfg == nil {
			cfg = &data.Config{
				V2RayConfigPath: "goout.json",
				SocksPort:       10909,
				TunIP:           "10.0.0.2",
				ServerAddress:   "127.0.0.1",
				ServerPort:      10809,
				Subscriptions:   []string{},
				RoutingBypass:   []string{"10.0.0.0/8", "192.168.0.0/16"},
			}
		}
	}
	// configNotReady 标记当前配置尚未填写有效的代理节点凭据（首次安装/空模板）。
	var configNotReady bool
	if _, configBytes, _, cfgErr := resolveSharedV2RayConfig(cfg); cfgErr != nil {
		// 初始化阶段配置解析失败不阻断启动（用户点"启动"时仍会再次校验并报错），
		// 但必须记录日志，避免配置损坏时用户毫无感知。
		log.Printf("[Dashboard] resolveSharedV2RayConfig warning: %v", cfgErr)
	} else if validateErr := core.ValidateProxyConfig(configBytes); validateErr != nil {
		// 首次启动/空模板：内置默认配置的地址与 UUID 为空，属于"未配置节点"。
		// 在日志区给出清晰引导，避免用户直接点启动后连接无效节点或看到晦涩错误。
		log.Printf("[Dashboard] proxy config not ready: %v", validateErr)
		configNotReady = true
	}
	syncLineSelectionToConfig(cfg)

	var logMu sync.Mutex
	initLogLines := []string{
		"GoOut 初始化成功 (内存 V2Ray 核心)。",
	}
	if configNotReady {
		initLogLines = append(initLogLines,
			"⚠ 检测到代理节点未配置：内置模板的服务器地址与 UUID 为空。",
			"请先在「设置 → 配置」中手动填写 VLESS 节点的 Address / Port / ID（UUID），",
			"或导入你自己的订阅/配置文件到 goout.json，然后再启动 V2Ray 核心。",
			"未配置时启动会被拦截，不会尝试连接无效节点。")
	}
	initLogLines = append(initLogLines, "准备启动代理...")
	logLines := appendBoundedLogLines(nil, initLogLines)
	logLabel := widget.NewLabel(strings.Join(logLines, "\n"))
	logLabel.Wrapping = fyne.TextWrapWord

	// 日志滚动区设置固定最小高度：保证日志框有足够展示空间，
	// 同时不会把整个窗口撑高（窗口高度由 w.Resize 控制）。
	scroll := container.NewVScroll(logLabel)
	scroll.SetMinSize(fyne.NewSize(0, 320))

	logChan := make(chan string, dashboardLogChanCap)
	var flushScheduled atomic.Bool
	var lastRenderedText string

	flushLogsToUI := func(force bool) {
		// 静默运行：短路 UI 刷新——不读取 logChan、不拼接文本、
		// 不触发 SetText/ScrollToBottom，避免重绘开销。
		if !core.IsLogEnabled() {
			return
		}
		var batch []string
		for {
			select {
			case msg := <-logChan:
				batch = append(batch, msg)
				if len(batch) >= dashboardMaxLogLines*2 {
					batch = batch[len(batch)-dashboardMaxLogLines:]
				}
			default:
				goto DRAINED
			}
		}
	DRAINED:
		logMu.Lock()
		if len(batch) > 0 {
			logLines = appendBoundedLogLines(logLines, batch)
		}
		nextText := strings.Join(logLines, "\n")
		if !force && nextText == lastRenderedText {
			logMu.Unlock()
			return
		}
		lastRenderedText = nextText
		logMu.Unlock()

		fyne.Do(func() {
			logLabel.SetText(nextText)
			scroll.ScrollToBottom()
		})
	}

	scheduleFlush := func() {
		if !flushScheduled.CompareAndSwap(false, true) {
			return
		}
		time.AfterFunc(dashboardFlushInterval, func() {
			flushScheduled.Store(false)
			flushLogsToUI(false)
		})
	}

	clearLogQueue := func() {
		for {
			select {
			case <-logChan:
			default:
				goto DRAINED
			}
		}
	DRAINED:
		logMu.Lock()
		logLines = nil
		lastRenderedText = ""
		logMu.Unlock()

		fyne.Do(func() {
			logLabel.SetText("")
		})
	}

	var v2rayMgr *core.V2rayManager
	onLog := func(msg string) {
		// 静默运行：短路 UI 推送——不向 logChan 投递消息、不触发刷新调度。
		if !core.IsLogEnabled() {
			return
		}
		select {
		case logChan <- msg:
			scheduleFlush()
		default:
			// 高并发下队列满时丢弃最旧一条再写入最新日志，防止阻塞和卡死
			select {
			case <-logChan:
			default:
			}
			select {
			case logChan <- msg:
			default:
			}
			scheduleFlush()
		}
	}

	v2rayMgr = core.GetManager(onLog)
	vpnMgr := service.NewVPNServiceManager(cfg.TunIP, "10.0.0.1", onLog)

	statusLabel := widget.NewLabel("状态: 已停止")
	var v2rayBtn *widget.Button
	var vpnBtn *widget.Button
	var configBtn *widget.Button

	updateStatus := func() {
		if v2rayBtn == nil || vpnBtn == nil {
			return
		}
		v2Run := v2rayMgr.IsRunning()
		vpnRun := vpnMgr.IsRunning()
		log.Printf("[Dashboard] updateStatus called: v2Run=%v vpnRun=%v", v2Run, vpnRun)
		if v2Run && vpnRun {
			statusLabel.SetText("状态: V2Ray 运行中 | VPN 运行中")
			v2rayBtn.SetText("停止 V2Ray 核心")
			vpnBtn.SetText("停止 VPN")
			if configBtn != nil {
				configBtn.Disable()
			}
		} else if v2Run {
			statusLabel.SetText("状态: V2Ray 运行中 | VPN 已停止")
			v2rayBtn.SetText("停止 V2Ray 核心")
			vpnBtn.SetText("启动 VPN")
			if configBtn != nil {
				configBtn.Disable()
			}
		} else if vpnRun {
			statusLabel.SetText("状态: V2Ray 已停止 | VPN 运行中")
			v2rayBtn.SetText("启动 V2Ray 核心")
			vpnBtn.SetText("停止 VPN")
			if configBtn != nil {
				configBtn.Enable()
			}
		} else {
			statusLabel.SetText("状态: 已停止")
			v2rayBtn.SetText("启动 V2Ray 核心")
			vpnBtn.SetText("启动 VPN")
			if configBtn != nil {
				configBtn.Enable()
			}
		}
		// Android: VPN 未启动时禁用 v2ray 按钮（必须先启动 VPN）
		if runtime.GOOS == "android" && !vpnRun {
			log.Printf("[Dashboard] Android: VPN not running, disabling v2rayBtn")
			v2rayBtn.Disable()
		} else {
			log.Printf("[Dashboard] Android: VPN running (or non-android), enabling v2rayBtn")
			v2rayBtn.Enable()
		}
		statusLabel.Refresh()
		v2rayBtn.Refresh()
		vpnBtn.Refresh()
	}

	// 状态变化回调：在 VPN 状态变化时通过 fyne.Do 刷新 UI 按钮状态。
	// 回调在后台 goroutine 中被调用，必须通过 fyne.Do 包装 UI 更新。
	vpnMgr.SetOnStateChange(func() {
		fyne.Do(func() {
			updateStatus()
		})
	})

	v2rayBtn = PrimaryButton("启动 V2Ray 核心", func() {
		v2rayBtn.Disable()
		go func() {
			defer fyne.Do(func() {
				v2rayBtn.Enable()
				updateStatus()
			})

			if !v2rayMgr.IsRunning() {
				fyne.Do(func() {
					statusLabel.SetText("状态: V2Ray 启动中...")
				})

				configPath, configBytes, socksPort, err := resolveSharedV2RayConfig(cfg)
				if err != nil {
					fyne.Do(func() {
						dialog.ShowError(err, w)
					})
					return
				}
				// 启动前校验代理凭据：空模板/未填写节点时拦截启动，
				// 引导用户先配置，避免核心连向无效节点或因空值出错。
				if validateErr := core.ValidateProxyConfig(configBytes); validateErr != nil {
					log.Printf("[Dashboard] V2Ray start blocked: %v", validateErr)
					fyne.Do(func() {
						dialog.ShowError(validateErr, w)
					})
					return
				}
				_ = data.SaveConfig("config_save.json", cfg)

				log.Printf("[Dashboard] Starting V2Ray with shared config=%s (socksPort=%d)", configPath, socksPort)
				log.Printf("[Dashboard] Reading config path=%s", configPath)
				err = v2rayMgr.Start(configBytes)
				if err != nil {
					log.Printf("[Dashboard] V2Ray start failed: %v", err)
					fyne.Do(func() {
						dialog.ShowError(err, w)
					})
					return
				}
				flushLogsToUI(true)
				log.Printf("[Dashboard] V2Ray core started successfully.")
			} else {
				fyne.Do(func() {
					statusLabel.SetText("状态: V2Ray 停止中...")
				})
				_ = v2rayMgr.Stop()
				log.Printf("[Dashboard] V2Ray core stopped.")
			}
		}()
	})

	vpnBtn = PrimaryButton("启动 VPN", func() {
		vpnBtn.Disable()
		go func() {
			defer fyne.Do(func() {
				vpnBtn.Enable()
				log.Printf("[Dashboard] VPN button defer: calling updateStatus after StartVPN returned")
				updateStatus()
			})

			defer func() {
				if r := recover(); r != nil {
					log.Printf("[Dashboard] VPN 启动 panic 已恢复: %v\n%s", r, debug.Stack())
					fyne.Do(func() {
						dialog.ShowError(fmt.Errorf("VPN 启动异常: %v", r), w)
					})
				}
			}()

			log.Printf("[Dashboard] VPN button clicked, vpnMgr.IsRunning()=%v", vpnMgr.IsRunning())
			if !vpnMgr.IsRunning() {
				// 非 Android 平台（macOS/Windows 系统代理）：系统代理指向本地 v2ray 端口，
				// 若 v2ray 核心未运行，开启系统代理会导致全部流量黑洞（代理端口无进程监听）。
				// 因此强制要求先启动 V2Ray 核心，再启动 VPN。
				if runtime.GOOS != "android" && !v2rayMgr.IsRunning() {
					log.Printf("[Dashboard] VPN start blocked: V2Ray core not running on %s", runtime.GOOS)
					fyne.Do(func() {
						dialog.ShowError(fmt.Errorf("请先启动 V2Ray 核心，再启动 VPN（否则系统代理将指向未运行的代理端口，导致无法上网）"), w)
					})
					return
				}

				// Android：启动前先查询系统 VPN 授权状态。
				// - 已授权：直接 StartVPN（Java 侧建立 TUN 并回传 FD）。
				// - 未授权：StartVPN 内部会拉起系统授权弹窗，用户授权后 Java 侧自动启动服务并回传 FD，无需再次点击。
				if runtime.GOOS == "android" {
					if service.CheckVPNPermission() {
						log.Printf("[Dashboard] Android VPN permission already granted, starting directly")
					} else {
						log.Printf("[Dashboard] Android VPN permission NOT granted, will prompt system authorization dialog")
					}
				}

				fyne.Do(func() {
					statusLabel.SetText("状态: VPN 启动中...")
				})

				configPath, _, socksPort, err := resolveSharedV2RayConfig(cfg)
				if err != nil {
					log.Printf("[Dashboard] Resolve config for VPN warning: %v", err)
				}
				_ = data.SaveConfig("config_save.json", cfg)

				// Android：启动 VPN 前设置代理 APP 包名列表（白名单模式）
				// 注意：必须始终调用 SetProxyApps（包括空列表），以清空 Java 侧可能残留的旧白名单。
				// 如果只在 len > 0 时调用，用户取消勾选后 Java 侧仍保留旧值，导致白名单"卡住"。
				//
				// 白名单来源优先级：
				// 1. 四栏界面（AppClassificationStore）持久化的白名单——用户分类勾选的最终结果；
				// 2. 设置对话框中临时勾选的 cfg.ProxyApps。
				// 若持久化白名单非空，优先使用它，保证分类界面的勾选状态在 VPN 启动时生效。
				if runtime.GOOS == "android" {
					proxyApps := cfg.ProxyApps
					persistedJson, perr := service.GetProxyAppsJson()
					if perr == nil && persistedJson != "" && persistedJson != "[]" {
						var persisted []string
						if jsonErr := json.Unmarshal([]byte(persistedJson), &persisted); jsonErr == nil && len(persisted) > 0 {
							proxyApps = persisted
							log.Printf("[Dashboard] Using persisted whitelist from AppClassificationStore (%d apps)", len(persisted))
						}
					}
					if err := service.SetProxyApps(proxyApps); err != nil {
						log.Printf("[Dashboard] SetProxyApps warning: %v", err)
					}
				}

				socksAddr := fmt.Sprintf("127.0.0.1:%d", socksPort)
				log.Printf("[Dashboard] Starting VPN manager with shared config=%s, SOCKS addr=%s", configPath, socksAddr)
				err = vpnMgr.StartVPN(socksAddr)
				if err != nil {
					// 正在启动中（等待系统授权弹窗或 TUN FD）时并发点击会返回 ErrVPNStarting，
					// 此时仅记录日志，不弹错误框，避免误报。
					if errors.Is(err, service.ErrVPNStarting) {
						log.Printf("[Dashboard] VPN already starting (permission dialog pending), ignoring duplicate click")
					} else {
						log.Printf("[Dashboard] VPN start failed: %v", err)
						fyne.Do(func() {
							dialog.ShowError(err, w)
						})
						return
					}
				}
				flushLogsToUI(true)
				log.Printf("[Dashboard] VPN started successfully. vpnMgr.IsRunning()=%v", vpnMgr.IsRunning())
			} else {
				fyne.Do(func() {
					statusLabel.SetText("状态: VPN 停止中...")
				})
				// Android: 关闭 VPN 前先强制关闭 v2ray，确保 v2ray 不会在 VPN 已停止后继续运行
				if runtime.GOOS == "android" && v2rayMgr.IsRunning() {
					log.Printf("[Dashboard] Android: stopping V2Ray before VPN stop")
					_ = v2rayMgr.Stop()
					log.Printf("[Dashboard] V2Ray core stopped (forced before VPN stop).")
				}
				_ = vpnMgr.StopVPN()
				log.Printf("[Dashboard] VPN stopped.")
			}
		}()
	})

	// mainContent 保存主面板内容，供设置界面返回时恢复（前向引用占位）。
	var mainContent fyne.CanvasObject

	configBtn = SecondaryButton("设置", func() {
		if v2rayMgr.IsRunning() {
			dialog.ShowInformation("提示", "V2Ray 运行中，无法打开设置", w)
			return
		}
		// 在原窗口内切换到设置界面（不新开窗口）；返回时恢复主面板。
		showSettingsDialog(w, cfg, vpnMgr, func() {
			if mainContent != nil {
				w.SetContent(mainContent)
			}
		})
	})

	updateStatus()

	clearBtn := SecondaryButton("清除日志", func() {
		clearLogQueue()
		v2rayMgr.ClearLogs()
	})

	// 静默运行开关：控制日志输出开启/关闭，降低 Android 耗电与资源消耗。
	// 初始值从持久化配置读取（默认开启，与历史行为一致）。
	// 切换后立即生效：同步到 core/service/jni 内部开关，并持久化到 config_save.json。
	silentCheck := widget.NewCheck("静默运行（关闭日志）", func(checked bool) {
		// checked=true 表示用户选择"静默运行"，即日志关闭。
		logEnabled := !checked
		core.SetLogEnabled(logEnabled)
		cfg.LogEnabled = logEnabled
		if err := data.SaveConfig("config_save.json", cfg); err != nil {
			log.Printf("[Dashboard] 保存日志开关失败: %v", err)
		}
		// 无论开启还是关闭日志，都清空 UI 日志框与内存缓冲：
		// - 关闭时清空：避免残留旧日志造成误解；
		// - 开启时防御性清空：确保重新开启后不会把关闭期间残留的
		//   旧数据（或异步关闭尾部的日志）重新渲染出来。
		clearLogQueue()
		v2rayMgr.ClearLogs()
	})
	silentCheck.SetChecked(!cfg.LogEnabled)

	appVersion := Version
	if app := fyne.CurrentApp(); app != nil {
		if ver := app.Metadata().Version; ver != "" && ver != "0.0.0" {
			appVersion = ver
		}
	}
	if appVersion == "" || appVersion == "0.0.0" {
		appVersion = Version
	}

	// lineSelectReady 标记初始化是否完成：SetSelected 初始化时也会触发 OnChanged，
	// 此时不应执行切换逻辑、更不应弹窗提示。只有用户主动切换线路时才弹窗。
	lineSelectReady := false

	lineSelect := widget.NewSelect([]string{"移动线路", "联通线路"}, func(s string) {
		if s == "" {
			return
		}
		// 初始化阶段（SetSelected）也会触发 OnChanged，此时不应执行切换逻辑、
		// 更不应弹窗提示。只有用户主动切换线路时才弹窗。
		if !lineSelectReady {
			cfg.LineSelection = s
			return
		}
		if s == cfg.LineSelection {
			// 选择的线路与当前一致，无需切换，也不弹窗。
			return
		}
		cfg.LineSelection = s
		configPath := data.ResolvePath(strings.TrimSpace(cfg.V2RayConfigPath))
		cfg.V2RayConfigPath = configPath

		// 将 line_selection 写入 goout.json（v2ray 配置），而不是写入 Config 结构。
		// 任何一步失败都记录错误并在 UI 中提示用户，避免静默失败。
		var switchErr error
		content, err := os.ReadFile(configPath)
		if err != nil {
			log.Printf("[LineSwitch] 读取配置文件失败 path=%s err=%v", configPath, err)
			switchErr = fmt.Errorf("读取配置文件失败: %w", err)
		} else {
			var raw map[string]interface{}
			if json.Unmarshal(content, &raw) != nil {
				log.Printf("[LineSwitch] 解析配置文件失败 path=%s", configPath)
				switchErr = fmt.Errorf("解析配置文件失败: %s", configPath)
			} else {
				raw["line_selection"] = s
				outBytes, mErr := json.MarshalIndent(raw, "", "    ")
				if mErr != nil {
					log.Printf("[LineSwitch] 序列化配置失败 err=%v", mErr)
					switchErr = fmt.Errorf("序列化配置失败: %w", mErr)
				} else if wErr := os.WriteFile(configPath, outBytes, 0644); wErr != nil {
					log.Printf("[LineSwitch] 写入配置文件失败 path=%s err=%v", configPath, wErr)
					switchErr = fmt.Errorf("写入配置文件失败: %w", wErr)
				}
			}
		}
		if switchErr == nil {
			if sErr := data.SaveConfig("config_save.json", cfg); sErr != nil {
				log.Printf("[LineSwitch] 保存 config_save.json 失败 err=%v", sErr)
				switchErr = fmt.Errorf("保存 config_save.json 失败: %w", sErr)
			}
		}
		if switchErr == nil {
			if rErr := data.SetLineSelectionAndWriteResult(s); rErr != nil {
				log.Printf("[LineSwitch] 写入 result.json 失败 err=%v", rErr)
				switchErr = fmt.Errorf("写入 result.json 失败: %w", rErr)
			}
		}

		if switchErr != nil {
			dialog.ShowError(fmt.Errorf("切换线路失败：%v", switchErr), w)
			return
		}
		dialog.ShowInformation("提示", "已切换线路为「"+s+"」，必须重启 v2ray 才能生效！", w)
	})
	if cfg.LineSelection == "联通线路" {
		lineSelect.SetSelected("联通线路")
	} else {
		lineSelect.SetSelected("移动线路")
	}
	// 初始化完成后才允许切换逻辑与弹窗提示生效。
	lineSelectReady = true

	// ---- 主题切换：默认明亮，用户可切换明亮/深暗 ----
	// 设计意图：Fyne v2 的亮暗变体由 FYNE_THEME 环境变量驱动，
	// 切换时更新该变量并调用 app.Settings().SetTheme 触发全窗口重绘；
	// 选择持久化到 config_save.json（theme_mode），重启后保持。
	themeSelect := widget.NewSelect([]string{"明亮", "深暗"}, func(s string) {
		if s == "" {
			return
		}
		mode := "light"
		if s == "深暗" {
			mode = "dark"
		}
		if mode == cfg.ThemeMode {
			return // 与当前一致，无需切换
		}
		cfg.ThemeMode = mode
		if err := data.SaveConfig("config_save.json", cfg); err != nil {
			log.Printf("[Theme] 保存主题偏好失败: %v", err)
		}
		// 切换全局主题变体并触发全窗口重绘：
		// SetTheme 会让 Fyne 重新向所有控件请求颜色，自定义主题按新变体返回令牌。
		SetAppThemeDark(mode == "dark")
		if a := fyne.CurrentApp(); a != nil {
			a.Settings().SetTheme(a.Settings().Theme())
		}
	})
	if cfg.ThemeMode == "dark" {
		themeSelect.SetSelected("深暗")
	} else {
		themeSelect.SetSelected("明亮")
	}

	// ---- 视觉重构：卡片化布局（仅改结构，不动业务逻辑）----
	// 设计意图：
	// 1. 标题区独立成卡片，建立页面顶部焦点；
	// 2. 控制区（按钮 + 线路 + 开关 + 主题）合并为一张卡片，减少视觉噪音；
	// 3. 日志区包成卡片面并加内边距，与上方控制区形成清晰边界。

	// 标题卡片：标题保持居中显示，右侧放「帮助」按钮。
	// 居中实现：左侧放置与帮助按钮等宽的透明占位（Spacer），使中间区域
	// 相对卡片左右对称；标题再用 NewCenter 在剩余区域内水平垂直居中，
	// 避免 Border 布局把标题挤向一侧或顶部对齐。
	titleLabel := widget.NewLabelWithStyle(
		fmt.Sprintf("GoOut 控制面板 v%s (内存版)", appVersion),
		fyne.TextAlignCenter,
		fyne.TextStyle{Bold: true},
	)
	// 帮助按钮使用原生按钮：Fyne 原生渲染器自带正确的文字居中测量，
	// 避免自绘控件因估算字宽导致文字偏移。
	helpBtn := SecondaryButton("帮助", func() {
		showHelpPanel(w, func() {
			if mainContent != nil {
				w.SetContent(mainContent)
			}
		})
	})
	helpSize := helpBtn.MinSize()
	titleCard := Card(container.NewBorder(
		nil, nil,
		NewSpacer(helpSize.Width, helpSize.Height),
		helpBtn,
		container.NewCenter(titleLabel),
	))

	// 状态行与主题行同行并列：Border 布局，左侧状态文字、右侧主题下拉框。
	statusThemeRow := container.NewBorder(nil, nil, statusLabel, themeSelect, nil)

	controlCard := Card(container.NewVBox(
		statusThemeRow,
		container.NewHBox(v2rayBtn, vpnBtn, configBtn),
		FormRow("线路选择:", lineSelect),
		SwitchRow("静默运行（关闭日志）", !cfg.LogEnabled, silentCheck.OnChanged),
	))

	// 日志区头部：标题 + 清除按钮一行，置于卡片内顶部。
	logHeader := container.NewBorder(nil, nil, HintText("日志:"), clearBtn, nil)
	logCard := Card(container.NewVBox(logHeader, scroll))

	topContent := PageContainer(titleCard, controlCard)
	// Border 布局：上方控制区固定，下方日志卡片占据剩余空间。
	mainContent = container.NewBorder(topContent, nil, nil, nil, logCard)

	w.SetContent(mainContent)
	w.Resize(fyne.NewSize(450, 650))
}
