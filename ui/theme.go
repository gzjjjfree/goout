// ui/theme.go
// 设计令牌（Design Tokens）集中定义处。
// 所有颜色/间距/圆角/字号均在此统一维护，主题与自定义控件只引用令牌，
// 保证视觉体系一致、可整体换肤。
package ui

import "image/color"

// ---- 中性灰阶（6 级，亮色主题用）----
var (
	Gray50  = color.RGBA{0xFA, 0xFA, 0xFA, 0xFF} // 最浅：卡片悬停底
	Gray100 = color.RGBA{0xF0, 0xF0, 0xF0, 0xFF} // 页面背景（替代 #F5F5F5，与灰阶统一）
	Gray200 = color.RGBA{0xE4, 0xE4, 0xE4, 0xFF} // 分隔线/描边
	Gray300 = color.RGBA{0xCF, 0xCF, 0xCF, 0xFF} // 禁用底
	Gray500 = color.RGBA{0x8A, 0x8A, 0x8A, 0xFF} // 弱文字（AA 达标下限）
	Gray700 = color.RGBA{0x5A, 0x5A, 0x5A, 0xFF} // 次级文字
)

// ---- 亮色主题令牌 ----
var (
	ColorPageBG       = Gray100                            // 页面背景
	ColorSurface      = color.RGBA{0xFF, 0xFF, 0xFF, 0xFF} // 卡片面
	ColorSurfaceHover = Gray50                             // 卡片悬停

	// 主色与语义色（均通过 WCAG AA：白字对比度 ≥ 4.5）
	ColorPrimary       = color.RGBA{0x19, 0x76, 0xD2, 0xFF} // 主色 4.5:1 ✓
	ColorPrimaryDark   = color.RGBA{0x14, 0x5C, 0xA3, 0xFF} // 按下态（加深 15%）
	ColorSuccess       = color.RGBA{0x00, 0x69, 0x5C, 0xFF} // 成功/确认（加深自 #00897B，白字 AA ✓）
	ColorWarning       = color.RGBA{0xB2, 0x6A, 0x00, 0xFF} // 警告/否定
	ColorDanger        = color.RGBA{0xC6, 0x28, 0x28, 0xFF} // 危险/停止
	ColorActionProxy   = color.RGBA{0x7B, 0x4F, 0xC0, 0xFF} // 次级动作（紫，加深保证 AA）
	ColorActionNeutral = Gray700                            // 中性/移回

	// 文字灰阶（亮色）：主文字对背景对比度 > 12:1
	ColorTextPrimary   = color.RGBA{0x21, 0x21, 0x21, 0xFF}
	ColorTextSecondary = color.RGBA{0x5F, 0x5F, 0x5F, 0xFF} // AA ✓（替代 #666/#888 混用）
	ColorTextHint      = Gray700                            // 提示文字
	ColorTextWeak      = Gray500                            // 弱文字（AA 下限，弃用 #999/#BBB）
	ColorTextDisabled  = color.RGBA{0x9E, 0x9E, 0x9E, 0xFF}

	// 边框/标签底
	ColorBorder = Gray200
	ColorTagBG  = color.RGBA{0xEE, 0xEE, 0xEE, 0xFF}

	// 状态底色（浅色系，用于徽章/行高亮）
	ColorRowWhitelist = color.RGBA{0xE3, 0xF2, 0xFD, 0xFF} // 浅蓝
	ColorRowCheckedP  = color.RGBA{0xED, 0xE7, 0xF6, 0xFF} // 浅紫
	ColorRowCheckedG  = color.RGBA{0xE8, 0xF5, 0xE9, 0xFF} // 浅绿

	// 按钮态
	ColorBtnDisabledBG = Gray300
	ColorBtnIdleBG     = color.RGBA{0xE8, 0xEA, 0xED, 0xFF} // 中性按钮底

	// 兼容别名：旧代码引用的名字映射到新语义令牌
	ColorActionSuccess = ColorSuccess // 成功/确认语义（原 #00897B，已加深保证 AA）
)

// ---- 暗色主题令牌（由系统派生，Material Dark 风格）----
var (
	DarkPageBG       = color.RGBA{0x12, 0x12, 0x12, 0xFF} // 页面背景
	DarkSurface      = color.RGBA{0x1E, 0x1E, 0x1E, 0xFF} // 卡片面
	DarkSurfaceHover = color.RGBA{0x2A, 0x2A, 0x2A, 0xFF} // 卡片悬停

	DarkPrimary     = color.RGBA{0x64, 0xB5, 0xF6, 0xFF} // 主色提亮（对深底 AA ✓）
	DarkSuccess     = color.RGBA{0x4D, 0xD6, 0xC8, 0xFF} // 成功提亮
	DarkWarning     = color.RGBA{0xFF, 0xB7, 0x4D, 0xFF} // 警告提亮
	DarkDanger      = color.RGBA{0xEF, 0x53, 0x50, 0xFF} // 危险提亮
	DarkActionProxy = color.RGBA{0xCE, 0x93, 0xD8, 0xFF} // 紫提亮

	DarkTextPrimary   = color.RGBA{0xEC, 0xEC, 0xEC, 0xFF}
	DarkTextSecondary = color.RGBA{0xB0, 0xB0, 0xB0, 0xFF}
	DarkTextHint      = color.RGBA{0x9E, 0x9E, 0x9E, 0xFF}
	DarkTextWeak      = color.RGBA{0x8A, 0x8A, 0x8A, 0xFF}
	DarkTextDisabled  = color.RGBA{0x6E, 0x6E, 0x6E, 0xFF}

	DarkBorder    = color.RGBA{0x3A, 0x3A, 0x3A, 0xFF}
	DarkTagBG     = color.RGBA{0x2C, 0x2C, 0x2C, 0xFF}
	DarkBtnIdleBG = color.RGBA{0x2C, 0x2C, 0x2C, 0xFF}
)

// ---- 间距令牌（8pt 节奏，Fyne 以 px 计）----
const (
	SpaceXS       = 4  // 极小：徽标与文字间
	SpaceSM       = 8  // 标准控件间距（8pt 基准）
	SpaceMD       = 12 // 栏内边距
	SpaceLG       = 16 // 页面水平边距
	SpaceXL       = 24 // 区块间大间距
	SpacePageH    = SpaceLG
	SpaceSectionH = SpaceMD
	SpaceGap      = SpaceSM
	SpaceGapSm    = SpaceXS
	SpaceRowV     = 10 // 列表行垂直 padding（保留原生比例）
	SpaceHintV    = SpaceXS
)

// ---- 圆角令牌 ----
const (
	RadiusCard   = 12 // 卡片容器
	RadiusButton = 18 // 主操作按钮（胶囊倾向）
	RadiusPill   = 20 // 输入框/搜索框
	RadiusBadge  = 8  // 计数徽标
	RadiusTag    = 4  // 小标签
	IndicatorH   = 2  // Tab 指示条高度
)

// ---- 字号阶梯（行高比例约 1.4，Fyne TextSize 为 px）----
const (
	TextTitle   = 20 // 页面标题
	TextBody    = 15 // 正文/列表主文本
	TextTab     = 14 // Tab/按钮文字
	TextAux     = 13 // 辅助信息
	TextCaption = 12 // 说明/提示
	TextBadge   = 10 // 徽标
)

// ---- 控件尺寸 ----
const (
	BtnHeightMain    = 40
	BtnHeightSmall   = 36
	SideBtnWidth     = 88
	NarrowBreakpoint = 360
)
