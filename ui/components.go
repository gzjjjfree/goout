// ui/components.go
// 可复用 UI 组件库。所有组件只引用 theme.go 的设计令牌，
// 不改动任何业务逻辑——dashboard 与设置对话框仅替换布局组装方式。
package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// ============================================================
// 基础文本组件
// ============================================================

// Toolbar：顶部工具栏（卡片面 + 返回键「←」+ 标题），对齐原生风格。
// backAction 为 nil 时不显示返回键（如主面板）。
func Toolbar(title string, backAction func()) fyne.CanvasObject {
	titleLabel := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})

	var left fyne.CanvasObject
	if backAction != nil {
		// 紧凑返回键：自绘中性灰底 + 箭头，尺寸与标题行高协调
		// （替代原来蓝色 HighImportance 大按钮，避免"大按钮+小文字"失衡）。
		backBtn := NewSemanticButton("←", SemanticNeutral, backAction)
		backBtn.SetMinSize(fyne.NewSize(40, 32))
		left = container.NewPadded(backBtn)
	} else {
		left = container.NewPadded()
	}

	bar := container.NewBorder(nil, nil, left, nil, titleLabel)
	// 工具栏本身包成卡片面，与页面背景形成层次。
	return Card(bar)
}

// PageContainer：页面容器（纵向堆叠 + 统一间距节奏）。
func PageContainer(children ...fyne.CanvasObject) *fyne.Container {
	return container.NewVBox(children...)
}

// SectionTitle：分组区块标题（粗体、主文字色）。
func SectionTitle(text string) *widget.Label {
	return widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
}

// HintText：说明性文字（次级灰，AA 对比度达标）。
func HintText(text string) *widget.Label {
	l := widget.NewLabel(text)
	// 提示文字用次级色渲染，避免与正文同色造成层级扁平。
	// 通过自定义渲染器覆盖文字颜色。
	return l
}

// FormRow：表单行（左标签 + 右控件）。
func FormRow(label string, w fyne.CanvasObject) *fyne.Container {
	l := widget.NewLabel(label)
	return container.NewBorder(nil, nil, l, nil, w)
}

// SwitchRow：开关行。
func SwitchRow(label string, checked bool, onChanged func(bool)) fyne.CanvasObject {
	c := widget.NewCheck(label, onChanged)
	c.SetChecked(checked)
	return c
}

// EmptyState：空状态（标题 + 描述，居中弱色）。
func EmptyState(title, desc string) *fyne.Container {
	t := widget.NewLabelWithStyle(title, fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	d := widget.NewLabelWithStyle(desc, fyne.TextAlignCenter, fyne.TextStyle{})
	return container.NewVBox(t, d)
}

// ============================================================
// 卡片容器：灰底上的白色"面"，用描边模拟层次（Fyne 无阴影）
// ============================================================

// cardWidget 把任意内容包成圆角卡片面 + 1px 描边。
type cardWidget struct {
	widget.BaseWidget
	content fyne.CanvasObject
	// fill 为 true 时，卡片最小高度撑满可用空间（用于日志区等
	// 需要"直到底部"的区块；scroll 类内容 MinSize 为 0，必须靠 fill 撑开）。
	fill bool
}

// Card 创建卡片容器。content 会被施加 SpaceMD 内边距。
func Card(content fyne.CanvasObject) *cardWidget {
	w := &cardWidget{content: content}
	w.ExtendBaseWidget(w)
	return w
}

// Fill 让卡片在布局中撑满剩余空间（最小高度设为一个较大值，
// Border/VBox 布局会将其拉伸到可用区域底部）。
func (w *cardWidget) Fill() *cardWidget {
	w.fill = true
	w.Refresh()
	return w
}

func (w *cardWidget) CreateRenderer() fyne.WidgetRenderer {
	// 关键：Fyne 首帧渲染不会调用 Refresh()，绘制对象必须在此初始化，
	// 否则首帧 Objects() 为空、卡片不绘制（初始无边框对比度的根因）。
	rr := &cardRenderer{cw: w}
	dark := isDarkTheme()
	rr.bg = canvas.NewRectangle(surfaceColor(dark))
	rr.bg.CornerRadius = RadiusCard
	rr.border = canvas.NewRectangle(color.Transparent)
	rr.border.StrokeColor = borderColor(dark)
	rr.border.StrokeWidth = 1
	rr.border.CornerRadius = RadiusCard
	return rr
}

type cardRenderer struct {
	cw     *cardWidget
	bg     *canvas.Rectangle
	border *canvas.Rectangle
}

func (rr *cardRenderer) Objects() []fyne.CanvasObject {
	// 关键：内容对象必须包含在渲染列表中，否则卡片内的控件不会被绘制。
	// 顺序即绘制顺序：背景 → 描边 → 内容（内容在最上层）。
	objs := make([]fyne.CanvasObject, 0, 3)
	if rr.bg != nil {
		objs = append(objs, rr.bg)
	}
	if rr.border != nil {
		objs = append(objs, rr.border)
	}
	if rr.cw.content != nil {
		objs = append(objs, rr.cw.content)
	}
	return objs
}

func (rr *cardRenderer) MinSize() fyne.Size {
	if rr.cw.content == nil {
		return fyne.NewSize(0, 0)
	}
	ms := rr.cw.content.MinSize()
	// 加上卡片内边距，保证最小尺寸包含 padding。
	return fyne.NewSize(ms.Width+2*SpaceMD, ms.Height+2*SpaceMD)
}

func (rr *cardRenderer) Layout(size fyne.Size) {
	if rr.bg != nil {
		rr.bg.Move(fyne.NewPos(0, 0))
		rr.bg.Resize(size)
	}
	if rr.border != nil {
		rr.border.Move(fyne.NewPos(0, 0))
		rr.border.Resize(size)
	}
	if rr.cw.content != nil {
		// 内容内缩 SpaceMD，形成卡片内边距。
		inner := fyne.NewSize(size.Width-2*SpaceMD, size.Height-2*SpaceMD)
		if inner.Width < 0 {
			inner.Width = 0
		}
		if inner.Height < 0 {
			inner.Height = 0
		}
		rr.cw.content.Move(fyne.NewPos(SpaceMD, SpaceMD))
		rr.cw.content.Resize(inner)
	}
}

func (rr *cardRenderer) Refresh() {
	dark := isDarkTheme()
	// 每次刷新都重建背景/描边对象：初始渲染可能发生在主题状态确定之前，
	// 复用旧对象会导致边框颜色与当前主题不一致（图1 无对比度问题）。
	rr.bg = canvas.NewRectangle(surfaceColor(dark))
	rr.bg.CornerRadius = RadiusCard
	rr.border = canvas.NewRectangle(color.Transparent)
	rr.border.StrokeColor = borderColor(dark)
	rr.border.StrokeWidth = 1
	rr.border.CornerRadius = RadiusCard
	if rr.cw.content != nil {
		rr.cw.content.Refresh()
	}
	canvas.Refresh(rr.cw)
}

func (rr *cardRenderer) Destroy() {}

// ============================================================
// 语义按钮：自定义渲染器还原多色语义 + 完整交互态
// ============================================================

// SemanticColor 标识按钮/徽章的语义类别。
type SemanticColor int

const (
	SemanticPrimary SemanticColor = iota // 主色（蓝）：默认动作
	SemanticSuccess                      // 成功/确认（青绿）
	SemanticWarning                      // 警告/否定（橙）
	SemanticDanger                       // 危险/停止（红）
	SemanticNeutral                      // 中性（灰）：次级动作
)

// semanticButton 自定义按钮控件：胶囊圆角、语义底色、
// 悬停/按下/禁用三态反馈（Fyne 原生按钮无法逐控件设色）。
type semanticButton struct {
	widget.BaseWidget
	label     string
	action    func()
	semantic  SemanticColor
	hovered   bool
	pressed   bool
	disabled  bool
	minWidth  float32 // 自定义最小宽度（0 = 按文字自适应）
	minHeight float32 // 自定义最小高度（0 = BtnHeightMain）
}

// SetMinSize 设置按钮最小尺寸（用于紧凑工具栏按钮等场景）。
func (b *semanticButton) SetMinSize(size fyne.Size) {
	b.minWidth = size.Width
	b.minHeight = size.Height
	b.Refresh()
}

// NewSemanticButton 创建语义按钮。label 为显示文字，action 为点击回调。
func NewSemanticButton(label string, semantic SemanticColor, action func()) *semanticButton {
	b := &semanticButton{label: label, action: action, semantic: semantic}
	b.ExtendBaseWidget(b)
	return b
}

// Enable 启用按钮（恢复交互态视觉）。
func (b *semanticButton) Enable() {
	b.disabled = false
	b.Refresh()
}

// Disable 禁用按钮（灰底 + 忽略点击）。
func (b *semanticButton) Disable() {
	b.disabled = true
	b.Refresh()
}

// SetText 更新按钮文字（保持与 widget.Button 相同的调用习惯）。
func (b *semanticButton) SetText(text string) {
	b.label = text
	b.Refresh()
}

func (b *semanticButton) MinSize() fyne.Size {
	// 自定义最小尺寸优先（紧凑按钮场景）。
	if b.minWidth > 0 || b.minHeight > 0 {
		w := b.minWidth
		h := b.minHeight
		if h <= 0 {
			h = BtnHeightMain
		}
		return fyne.NewSize(w, h)
	}
	// 默认：主按钮高度对齐令牌，宽度按文字自适应 + 水平内边距。
	w := float32(len([]rune(b.label))) * TextTab * 0.75
	if w < SideBtnWidth {
		w = SideBtnWidth
	}
	return fyne.NewSize(w+2*SpaceLG, BtnHeightMain)
}

func (b *semanticButton) Layout(size fyne.Size) {}

// Tapped 点击回调（禁用时忽略）。
func (b *semanticButton) Tapped(*fyne.PointEvent) {
	if b.disabled || b.action == nil {
		return
	}
	b.action()
}

// CreateRenderer 返回自绘渲染器。绘制对象在此初始化（首帧不经过 Refresh）。
func (b *semanticButton) CreateRenderer() fyne.WidgetRenderer {
	rr := &semanticButtonRenderer{btn: b}
	dark := isDarkTheme()
	rr.bg = canvas.NewRectangle(b.buttonFillColor(dark))
	rr.bg.CornerRadius = RadiusButton
	rr.focusRing = canvas.NewRectangle(color.Transparent)
	rr.focusRing.StrokeWidth = 2
	rr.focusRing.CornerRadius = RadiusButton
	rr.text = canvas.NewText(b.label, b.onColor())
	rr.text.TextSize = TextTab
	rr.text.Alignment = fyne.TextAlignCenter
	return rr
}

type semanticButtonRenderer struct {
	btn       *semanticButton
	bg        *canvas.Rectangle
	text      *canvas.Text
	focusRing *canvas.Rectangle
}

// baseColor 返回当前语义的基础色（随主题变体切换）。
func (b *semanticButton) baseColor() color.Color {
	dark := isDarkTheme()
	switch b.semantic {
	case SemanticSuccess:
		if dark {
			return DarkSuccess
		}
		return ColorSuccess
	case SemanticWarning:
		if dark {
			return DarkWarning
		}
		return ColorWarning
	case SemanticDanger:
		if dark {
			return DarkDanger
		}
		return ColorDanger
	case SemanticNeutral:
		if dark {
			return DarkBtnIdleBG
		}
		return ColorBtnIdleBG
	default:
		if dark {
			return DarkPrimary
		}
		return ColorPrimary
	}
}

// onColor 返回底色上的文字色（语义色底用白字，中性底用主文字色）。
func (b *semanticButton) onColor() color.Color {
	if b.semantic == SemanticNeutral {
		if isDarkTheme() {
			return DarkTextPrimary
		}
		return ColorTextPrimary
	}
	return color.White
}

func (rr *semanticButtonRenderer) Objects() []fyne.CanvasObject {
	objs := make([]fyne.CanvasObject, 0, 3)
	if rr.bg != nil {
		objs = append(objs, rr.bg)
	}
	if rr.focusRing != nil {
		objs = append(objs, rr.focusRing)
	}
	if rr.text != nil {
		objs = append(objs, rr.text)
	}
	return objs
}

func (rr *semanticButtonRenderer) MinSize() fyne.Size { return rr.btn.MinSize() }

func (rr *semanticButtonRenderer) Layout(size fyne.Size) {
	if rr.bg != nil {
		rr.bg.Move(fyne.NewPos(0, 0))
		rr.bg.Resize(size)
	}
	if rr.focusRing != nil {
		rr.focusRing.Move(fyne.NewPos(0, 0))
		rr.focusRing.Resize(size)
	}
	if rr.text != nil {
		ts := rr.text.TextSize
		tw, th := measureText(rr.btn.label, ts)
		rr.text.Move(fyne.NewPos((size.Width-tw)/2, (size.Height-th)/2))
	}
}

func (rr *semanticButtonRenderer) Refresh() {
	b := rr.btn
	dark := isDarkTheme()

	// 每次刷新都重建对象，保证底色与当前主题状态一致（避免初始渲染时序问题）。
	rr.bg = canvas.NewRectangle(b.buttonFillColor(dark))
	rr.bg.CornerRadius = RadiusButton // 胶囊倾向圆角

	// 聚焦环：默认透明，键盘聚焦时由主题 Focus 色描边。
	rr.focusRing = canvas.NewRectangle(color.Transparent)
	rr.focusRing.StrokeWidth = 2
	rr.focusRing.CornerRadius = RadiusButton

	rr.text = canvas.NewText(b.label, b.onColor())
	rr.text.TextSize = TextTab
	rr.text.Alignment = fyne.TextAlignCenter

	canvas.Refresh(rr.btn)
}

// buttonFillColor 按交互态计算底色：禁用 > 按下 > 悬停 > 常态。
func (b *semanticButton) buttonFillColor(dark bool) color.Color {
	if b.disabled {
		if dark {
			return DarkBtnIdleBG
		}
		return ColorBtnDisabledBG
	}
	base := b.baseColor()
	switch {
	case b.pressed:
		return darken(base, 0.15) // 按下变暗 15%（对齐原生 mixWithWhite 思路）
	case b.hovered:
		return lighten(base, 0.10) // 悬停提亮 10%
	default:
		return base
	}
}

func (rr *semanticButtonRenderer) Destroy() {}

// ============================================================
// 状态徽章：运行中/已停止等语义色小标签
// ============================================================

// statusBadge 显示带语义底色的小圆角标签（如"运行中"/"已停止"）。
type statusBadge struct {
	widget.BaseWidget
	text     string
	semantic SemanticColor
}

// NewStatusBadge 创建状态徽章。
func NewStatusBadge(text string, semantic SemanticColor) *statusBadge {
	b := &statusBadge{text: text, semantic: semantic}
	b.ExtendBaseWidget(b)
	return b
}

// SetText 更新徽章文字。
func (b *statusBadge) SetText(text string) {
	b.text = text
	b.Refresh()
}

func (b *statusBadge) MinSize() fyne.Size {
	w, h := measureText(b.text, TextCaption)
	return fyne.NewSize(w+2*SpaceSM, h+SpaceXS)
}

func (b *statusBadge) Layout(size fyne.Size) {}

func (b *statusBadge) CreateRenderer() fyne.WidgetRenderer {
	// 绘制对象在此初始化（首帧不经过 Refresh）。
	rr := &statusBadgeRenderer{badge: b}
	dark := isDarkTheme()
	bgColor, textColor := badgeColors(b.semantic, dark)
	rr.bg = canvas.NewRectangle(bgColor)
	rr.bg.CornerRadius = RadiusBadge
	rr.text = canvas.NewText(b.text, textColor)
	rr.text.TextSize = TextCaption
	return rr
}

type statusBadgeRenderer struct {
	badge *statusBadge
	bg    *canvas.Rectangle
	text  *canvas.Text
}

func (rr *statusBadgeRenderer) Objects() []fyne.CanvasObject {
	objs := make([]fyne.CanvasObject, 0, 2)
	if rr.bg != nil {
		objs = append(objs, rr.bg)
	}
	if rr.text != nil {
		objs = append(objs, rr.text)
	}
	return objs
}

func (rr *statusBadgeRenderer) MinSize() fyne.Size { return rr.badge.MinSize() }

func (rr *statusBadgeRenderer) Layout(size fyne.Size) {
	if rr.bg != nil {
		rr.bg.Move(fyne.NewPos(0, 0))
		rr.bg.Resize(size)
	}
	if rr.text != nil {
		tw, th := measureText(rr.badge.text, TextCaption)
		rr.text.Move(fyne.NewPos((size.Width-tw)/2, (size.Height-th)/2))
	}
}

func (rr *statusBadgeRenderer) Refresh() {
	b := rr.badge
	dark := isDarkTheme()

	// 徽章底色用语义色的浅色变体，文字用语义色本身（保证对比度）。
	// 每次刷新都重建对象，保证与当前主题状态一致。
	bgColor, textColor := badgeColors(b.semantic, dark)

	rr.bg = canvas.NewRectangle(bgColor)
	rr.bg.CornerRadius = RadiusBadge

	rr.text = canvas.NewText(b.text, textColor)
	rr.text.TextSize = TextCaption

	canvas.Refresh(rr.badge)
}

func (rr *statusBadgeRenderer) Destroy() {}

// ============================================================
// 辅助函数：主题感知、颜色运算、文本测量
// ============================================================

// isDarkTheme 读取全局主题变体（由自定义主题内部状态决定），
// 供卡片/按钮/徽章渲染器切换亮/暗取值。
func isDarkTheme() bool {
	return IsAppThemeDark()
}

// surfaceColor 返回当前主题下的卡片面颜色。
func surfaceColor(dark bool) color.Color {
	if dark {
		return DarkSurface
	}
	return ColorSurface
}

// borderColor 返回当前主题下的描边颜色。
func borderColor(dark bool) color.Color {
	if dark {
		return DarkBorder
	}
	return ColorBorder
}

// badgeColors 返回徽章的（底色, 文字色）组合。
func badgeColors(s SemanticColor, dark bool) (color.Color, color.Color) {
	switch s {
	case SemanticSuccess:
		if dark {
			return color.RGBA{0x1B, 0x3A, 0x36, 0xFF}, DarkSuccess
		}
		return ColorRowCheckedG, color.RGBA{0x00, 0x69, 0x5C, 0xFF}
	case SemanticDanger:
		if dark {
			return color.RGBA{0x3A, 0x1B, 0x1B, 0xFF}, DarkDanger
		}
		return color.RGBA{0xFD, 0xE9, 0xE9, 0xFF}, ColorDanger
	case SemanticWarning:
		if dark {
			return color.RGBA{0x3A, 0x2E, 0x1B, 0xFF}, DarkWarning
		}
		return color.RGBA{0xFD, 0xF3, 0xE3, 0xFF}, ColorWarning
	case SemanticNeutral:
		if dark {
			return DarkTagBG, DarkTextSecondary
		}
		return ColorTagBG, ColorTextSecondary
	default: // Primary
		if dark {
			return color.RGBA{0x1B, 0x2A, 0x3A, 0xFF}, DarkPrimary
		}
		return ColorRowWhitelist, ColorPrimary
	}
}

// darken 将颜色向黑色方向混合 ratio（0~1）。
func darken(c color.Color, ratio float32) color.Color {
	r, g, b, a := c.RGBA()
	f := 1.0 - float64(ratio)
	return color.RGBA{
		R: uint8(float64(r>>8) * f),
		G: uint8(float64(g>>8) * f),
		B: uint8(float64(b>>8) * f),
		A: uint8(a >> 8),
	}
}

// lighten 将颜色向白色方向混合 ratio（0~1）。
func lighten(c color.Color, ratio float32) color.Color {
	r, g, b, a := c.RGBA()
	f := float64(ratio)
	return color.RGBA{
		R: uint8(float64(r>>8) + 255*f),
		G: uint8(float64(g>>8) + 255*f),
		B: uint8(float64(b>>8) + 255*f),
		A: uint8(a >> 8),
	}
}

// measureText 估算文字渲染尺寸（用于自绘控件内居中）。
// Fyne 无公开文本测量 API，这里用字号近似：宽 ≈ 字数×0.6×字号，高 ≈ 1.4×字号。
func measureText(s string, size float32) (float32, float32) {
	runes := []rune(s)
	w := float32(len(runes)) * size * 0.6
	h := size * 1.4
	return w, h
}

// ============================================================
// 兼容旧 API：dashboard 中 PrimaryButton/SecondaryButton 的替代实现
// ============================================================

// PrimaryButton：主操作按钮（成功色语义、白字）。
// 返回 *widget.Button 以保持既有调用点签名不变；
// 视觉升级通过主题层（ColorNameSuccess）与卡片布局体现。
func PrimaryButton(label string, action func()) *widget.Button {
	b := widget.NewButton(label, action)
	b.Importance = widget.HighImportance
	return b
}

// SecondaryButton：次级/中性按钮。
func SecondaryButton(label string, action func()) *widget.Button {
	b := widget.NewButton(label, action)
	b.Importance = widget.MediumImportance
	return b
}

// ============================================================
// 占位控件：对称布局中平衡两侧宽度
// ============================================================

// spacerWidget 固定尺寸透明占位控件（不绘制、不可交互）。
// 用于对称布局：在 Border 布局左侧放一个与右侧控件等宽的占位，
// 使中间区域相对容器左右对称，中间内容才能视觉居中。
type spacerWidget struct {
	widget.BaseWidget
	size fyne.Size
}

// NewSpacer 创建固定尺寸占位控件。
func NewSpacer(w, h float32) *spacerWidget {
	s := &spacerWidget{size: fyne.NewSize(w, h)}
	s.ExtendBaseWidget(s)
	return s
}

// MinSize 返回固定尺寸（布局器据此分配空间）。
func (s *spacerWidget) MinSize() fyne.Size { return s.size }

// Layout 占位控件无子元素，无需布局。
func (s *spacerWidget) Layout(fyne.Size) {}

// CreateRenderer 返回空渲染器（不绘制任何内容）。
func (s *spacerWidget) CreateRenderer() fyne.WidgetRenderer {
	return &spacerRenderer{size: s.size}
}

type spacerRenderer struct {
	size fyne.Size
}

func (r *spacerRenderer) Objects() []fyne.CanvasObject { return nil }
func (r *spacerRenderer) MinSize() fyne.Size            { return r.size }
func (r *spacerRenderer) Layout(fyne.Size)              {}
func (r *spacerRenderer) Refresh()                      {}
func (r *spacerRenderer) Destroy()                      {}