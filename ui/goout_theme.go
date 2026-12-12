// ui/goout_theme.go
// GoOut 自定义主题：实现 fyne.Theme 接口，同时适配亮色与暗色两种变体。
// 设计意图：
//  1. 颜色全部取自 theme.go 的设计令牌，保证体系一致；
//  2. Fyne v2 的变体在 app 创建时由 FYNE_THEME 环境变量固化，运行时无法
//     通过 SetTheme 重新计算——因此本主题自行维护变体状态：Color() 忽略
//     传入的 variant，按内部 dark 标志返回对应令牌组；
//  3. 用户切换主题时调用 SetDark(bool)，主题立即按新变体重绘全窗口。
package ui

import (
	"image/color"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// gooutTheme 包装 Fyne 内置主题，仅覆盖关键颜色与尺寸令牌。
type gooutTheme struct {
	fyne.Theme
	// dark 为当前主题变体标志（true=深暗）。用 atomic 保证并发安全：
	// UI 线程切换、渲染线程读取。
	dark atomic.Bool
}

// appTheme 保存应用级唯一主题实例，供 main.go 初始化与 dashboard 切换共用。
var appTheme *gooutTheme

// NewGoOutTheme 返回应用主题（单例），初始为明亮变体。
func NewGoOutTheme() fyne.Theme {
	if appTheme == nil {
		appTheme = &gooutTheme{Theme: theme.DefaultTheme()}
		appTheme.dark.Store(false)
	}
	return appTheme
}

// SetAppThemeDark 切换全局主题变体（true=深暗，false=明亮）。
// 由 dashboard 的主题下拉框调用；调用后需触发窗口重绘。
func SetAppThemeDark(dark bool) {
	if appTheme != nil {
		appTheme.SetDark(dark)
	}
}

// IsAppThemeDark 返回当前全局主题变体。
func IsAppThemeDark() bool {
	return appTheme != nil && appTheme.dark.Load()
}

// SetDark 切换主题变体（true=深暗，false=明亮）。
func (t *gooutTheme) SetDark(dark bool) {
	t.dark.Store(dark)
}

// IsDark 返回当前主题变体。
func (t *gooutTheme) IsDark() bool {
	return t.dark.Load()
}

// Color 覆盖关键颜色令牌；未覆盖项回退到内置主题（保证图标等完整）。
// 注意：忽略传入的 variant，按内部 dark 标志取值——这是运行时可切换的关键。
func (t *gooutTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	dark := t.dark.Load()

	switch n {
	case theme.ColorNameBackground:
		if dark {
			return DarkPageBG
		}
		return ColorPageBG
	case theme.ColorNameForeground:
		if dark {
			return DarkTextPrimary
		}
		return ColorTextPrimary
	case theme.ColorNameInputBackground, theme.ColorNameOverlayBackground:
		if dark {
			return DarkSurface
		}
		return ColorSurface
	case theme.ColorNamePrimary:
		if dark {
			return DarkPrimary
		}
		return ColorPrimary
	case theme.ColorNamePlaceHolder:
		if dark {
			return DarkTextHint
		}
		return ColorTextHint
	case theme.ColorNameDisabled:
		if dark {
			return DarkTextDisabled
		}
		return ColorTextDisabled
	case theme.ColorNameSeparator:
		if dark {
			return DarkBorder
		}
		return ColorBorder
	case theme.ColorNameHyperlink:
		if dark {
			return DarkPrimary
		}
		return ColorPrimary
	case theme.ColorNameFocus:
		if dark {
			return DarkPrimary
		}
		return ColorPrimary
	case theme.ColorNameSelection:
		if dark {
			return DarkPrimary
		}
		return ColorPrimary
	case theme.ColorNameButton:
		// 默认按钮统一用主色（不再用成功色），语义色交给 SemanticButton。
		if dark {
			return DarkPrimary
		}
		return ColorPrimary
	case theme.ColorNameMenuBackground:
		// Select 下拉弹出菜单背景：必须覆盖，否则回退内置暗色值导致全黑。
		if dark {
			return DarkSurface
		}
		return ColorSurface
	case theme.ColorNameHover:
		// 菜单项悬停底色。
		if dark {
			return DarkSurfaceHover
		}
		return ColorSurfaceHover
	case theme.ColorNameSuccess:
		if dark {
			return DarkSuccess
		}
		return ColorSuccess
	case theme.ColorNameWarning:
		if dark {
			return DarkWarning
		}
		return ColorWarning
	case theme.ColorNameError:
		if dark {
			return DarkDanger
		}
		return ColorDanger
	default:
		return t.Theme.Color(n, v)
	}
}

// Size 覆盖间距与字号令牌，建立统一的排版节奏。
func (t *gooutTheme) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNamePadding:
		return SpaceSM // 默认内边距对齐 8pt 节奏
	case theme.SizeNameText:
		return TextBody // 正文 15px
	case theme.SizeNameHeadingText:
		return TextTitle // 标题 20px
	case theme.SizeNameSubHeadingText:
		return TextTab // 次级标题 14px
	case theme.SizeNameInputRadius:
		return RadiusPill // 输入框胶囊圆角（对齐原生搜索框）
	case theme.SizeNameSelectionRadius:
		return RadiusBadge
	case theme.SizeNameScrollBarSmall:
		return 6 // 细滚动条，减少视觉噪音
	default:
		return t.Theme.Size(n)
	}
}
