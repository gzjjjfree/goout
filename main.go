// main.go
package main

import (
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/theme"
	"github.com/gzjjjfree/goout/core"
	"github.com/gzjjjfree/goout/core/statusbar"
	"github.com/gzjjjfree/goout/data"
	"github.com/gzjjjfree/goout/ui"
)

func main() {
	// 1. 先重定向 home + chdir（这样下面打开日志时 CWD 已是可写目录）
	data.SetupV2rayHome()

	// 2. 从持久化配置读取日志开关，同步到 core 全局开关。
	//    默认开启（与历史行为一致）；用户上次选择"静默运行"则关闭。
	cfg, _ := data.LoadConfig("config_save.json")
	if cfg != nil {
		core.SetLogEnabled(cfg.LogEnabled)
	}

	core.SetupLogCapture()

	core.InstallStdioCapture() // ← 加这一行：在启动 V2Ray / tun2socks 之前，把 stdout/stderr 注入日志栏

	a := app.NewWithID("com.gzjjjfree.goout")
	a.Settings().SetTheme(theme.LightTheme())
	w := a.NewWindow("GoOut - 代理与系统工具")

	// 注册 app 停止回调：当所有窗口关闭、ShowAndRun 即将返回时，
	// Fyne 会触发 SetOnStopped。在此确保日志文件被 Sync + Close，
	// 避免异常退出时缓冲区内容丢失。CloseLog 内部幂等，可安全重复调用。
	a.Lifecycle().SetOnStopped(func() {
		core.CloseLog()
	})

	ui.SetupDashboard(w)
	statusbar.AdaptStatusBar(a)

	w.ShowAndRun()

	// 兜底：ShowAndRun 返回后再次确保日志已关闭（CloseLog 内部幂等）。
	core.CloseLog()
}
