// ui/dashboard_help.go
package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// helpContent 为应用内使用说明全文。
// 内容按平台区分桌面端与 Android 端的启动流程，并覆盖线路切换、
// 静默运行、主题、设置与常见问题。修改文案只需更新此常量。
const helpContent = `GoOut 使用说明

━━━━━━━━━━━━━━━━━━━━
一、简介
━━━━━━━━━━━━━━━━━━━━
GoOut 是一款基于内存 V2Ray（v5-result 分支）核心的代理工具：
· 桌面端（Windows / macOS）通过系统代理接管流量；
· Android 端通过 VPN（TUN）按应用白名单分流。

━━━━━━━━━━━━━━━━━━━━
二、线路选择
━━━━━━━━━━━━━━━━━━━━
· 主面板可切换「移动线路」或「联通线路」。
· 切换后必须重启 V2Ray 核心才能生效（界面会弹窗提示）。
·「联通线路」也适合移动使用。

━━━━━━━━━━━━━━━━━━━━
三、前置条件
━━━━━━━━━━━━━━━━━━━━
· 本应用并不提供任何代理服务，使用前请自行准备可用的 V2Ray 配置文件。
· 本应用仅作为 V2Ray 的客户端，特别是 Android 端实现应用级分流。

━━━━━━━━━━━━━━━━━━━━
四、配置 v5-result 分支
━━━━━━━━━━━━━━━━━━━━
· v5-result 分支的具体情况请参考官方文档：github.com/gzjjjfree/v5-result。

━━━━━━━━━━━━━━━━━━━━
五、静默运行
━━━━━━━━━━━━━━━━━━━━
· 勾选「静默运行（关闭日志）」后不再输出日志，降低 Android 耗电与资源消耗。
· 开关状态会被记住，重启应用后保持。

━━━━━━━━━━━━━━━━━━━━
六、主题切换
━━━━━━━━━━━━━━━━━━━━
· 状态行右侧下拉框可切换「明亮」或「深暗」主题，选择会被记住。

━━━━━━━━━━━━━━━━━━━━
七、设置说明
━━━━━━━━━━━━━━━━━━━━
· 点击主面板「设置」进入（V2Ray 运行中时不可进入）。
· 主设置：TUN IP 等连接参数。
· 入站 / 出站 / 路由：面向高级用户的 V2Ray 配置编辑。
· 「保存所有配置」会自动校验配置合法性；Android 上修改监听端口后需重启应用生效。
· 「恢复默认」会重载内置的 goout.json 配置。

━━━━━━━━━━━━━━━━━━━━
八、常见问题
━━━━━━━━━━━━━━━━━━━━
Q: Android 上「启动 V2Ray 核心」按钮是灰色的？
A: Android 必须先启动 VPN（完成系统授权）后才能启动 V2Ray。

Q: 切换线路后没有生效？
A: 切换线路后需要重启 V2Ray 核心：先停止再启动即可。

Q: 日志框没有内容？
A: 检查是否勾选了「静默运行」，取消勾选即可恢复日志输出。`

// showHelpPanel 在原窗口内显示使用说明面板（不新开窗口）。
// onBack 在用户点击返回键时调用，用于恢复主面板内容。
// 交互模式与 showSettingsDialog 一致：w.SetContent 切换 + 返回恢复。
func showHelpPanel(w fyne.Window, onBack func()) {
	topBar := Toolbar("使用说明", onBack)

	contentLabel := widget.NewLabel(helpContent)
	contentLabel.Wrapping = fyne.TextWrapWord

	scroll := container.NewVScroll(contentLabel)
	// 帮助正文包成卡片面，与主面板日志区的视觉风格保持一致。
	helpCard := Card(scroll)

	panel := container.NewBorder(topBar, nil, nil, nil, helpCard)
	w.SetContent(panel)
}
