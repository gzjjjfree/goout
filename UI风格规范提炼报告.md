## UI 风格规范提炼报告

本报告分两层：

1. **从原生实现中提炼出的实际视觉规范**（数值全部来自源码，可追溯）；
2. **把这套规范映射到 Fyne 侧的落地方案**（设计令牌常量文件 + 主题定制 + 复用组件），供其余 Fyne 界面统一引用。

---

## 1. 设计风格定位概述

该界面是**扁平化 + 轻 Material 倾向的卡片/列表式布局**：

- 整体为「灰底白面」结构：页面背景 `#F5F5F5`，工具栏/标签行/列表/底部操作栏均为白色面，靠 `elevation`（2dp/4dp）产生轻微层次感，**无描边卡片、无阴影渐变**；
- 强调色体系是**多色语义按钮**（蓝 `#1976D2` 主色、紫 `#9C6ADE`、橙 `#B26A00`、青绿 `#00897B`、灰 `#757575`），而非单一主色贯穿——这是与标准 Material 最大的差异点；
- 控件形状以**胶囊/大圆角**为主（按钮圆角 18–20dp、搜索框圆角 20dp、徽标圆角 8dp、系统标签圆角 4dp）；
- 信息层级靠「工具栏 → 说明文字 → Tab 行 → 搜索框 → 提示 → 列表 → 底部操作栏」的纵向顺序表达，无栅格系统，全部 LinearLayout/FrameLayout 自适应。

---

## 2. 页面结构与信息层级（自上而下）

| 顺序 | 区块                   | 实现                                                                                                     | 关键样式                                                                                                                                          |
| ---- | ---------------------- | -------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1    | 顶部工具栏             | [`buildUi()`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:283)          | 白底、elevation 2dp；返回箭头「←」22sp 粗体蓝色 `#1976D2`，padding 16/10；标题「应用代理分类」20sp 粗体                                           |
| 2    | 全局说明文字           | [subtitle](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:312)             | 12sp、`#666666`，padding 16/8                                                                                                                     |
| 3    | Tab 行（4 个等宽标签） | [`addTab()`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:411)           | 白底 elevation 2dp；选中=蓝色文字+底部 2dp 蓝色指示条，未选中=`#757575`+透明指示条；标签 14sp 单行省略；计数徽标 10sp 白字、蓝底圆角 8dp、高 16dp |
| 4    | 栏内搜索框             | [`buildSearchBar()`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:662)   | 14sp，白底、圆角 20dp、1dp `#DDDDDD` 描边，padding 12/8；外层 bar padding 12/8/12/4                                                               |
| 5    | 栏内提示文字           | [hint](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:524)                 | 12sp、`#888888`，padding 16/4                                                                                                                     |
| 6    | 列表区 + 悬浮按钮列    | [`buildOverviewTab()`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:517) | 列表白底无分隔线（`setDivider(null)`）；悬浮按钮列固定于列表框内右上角（margin 8/8），宽屏竖排、窄屏（<360dp）横排                                |
| 7    | 底部操作栏             | [`buildBottomBar()`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:724)   | 白底 elevation 4dp；两行：行1=全局代理复选框+选择信息+全选/反选（padding 12/6/12/2），行2=主操作按钮「应用白名单」（padding 12/2/12/8）           |
| 8    | Snackbar 浮层          | [snackbar](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:357)             | 深灰 `#323232` 底、白字 14sp、撤销按钮文字 `#BB86FC`，底部滑入 200ms，4s 自动消失                                                                 |

列表行结构（[`AppListAdapter.getView`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:1129)）：复选框 + 双行文本（名称 15sp `#212121` / 包名 12sp `#888888`）+ 可选「系统」标签（10sp、`#999999` 字、`#EEEEEE` 底、圆角 4dp、padding 6/2）；行 padding 16/10；行背景即状态色（见 §4）。

---

## 3. 布局与间距体系

- **外边距基准**：页面级水平 padding 统一 **16dp**（工具栏返回键、说明文字、提示、列表行）；搜索栏与底部栏用 **12dp**。
- **垂直间距**：说明文字上下 8dp；提示文字上下 4dp；列表行上下 10dp；底部栏行1 上 6 下 2、行2 上 2 下 8。
- **控件间距**：悬浮按钮间距 8dp（竖排 margin-top）/ 横排左右 4dp；徽标与标签文字间距 4dp；行内复选框与文本列间距 8dp；底部小按钮间距 4dp。
- **容器方式**：无栅格；全部 `LinearLayout`（VERTICAL 为主）+ `FrameLayout` 叠加（悬浮按钮、Snackbar）。列表区 `weight=1` 占满剩余空间。
- **宽窄屏差异**：唯一自适应点是悬浮按钮列——[`applyNarrowLayoutIfNeeded()`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:902) 以 **360dp** 为阈值：宽屏竖排（按钮固定 88×40dp），窄屏横排等距排列。`onConfigurationChanged` 时重评估。
- **触摸目标**：悬浮按钮 88×40dp、主按钮高 40dp、小按钮高 36dp、返回键约 42dp 高（22sp 文字 + 10dp 上下 padding）。**注意：小按钮 36dp 与徽标 16dp 低于 Material 推荐的 48dp**，属于现状偏差（见 §7）。

---

## 4. 视觉标识体系（颜色令牌，全部取自源码）

| 语义                                   | 色值                                                                                  | 出处                                                                                                  |
| -------------------------------------- | ------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| 页面背景                               | `#F5F5F5`                                                                             | [root](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:262)              |
| 容器/卡片面                            | `#FFFFFF`                                                                             | 工具栏、标签行、列表、底部栏                                                                          |
| 主色/强调（Tab、返回、徽标、焦点描边） | `#1976D2`                                                                             | [TAB_ACTIVE_COLOR](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:116)  |
| 次级动作色（→ 代理）                   | `#9C6ADE`                                                                             | [btnMaybe](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:564)          |
| 警告/不代理色（→ 不代理）              | `#B26A00`                                                                             | [btnNever](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:570)          |
| 成功/确认色（应用白名单、恢复默认）    | `#00897B`                                                                             | [btnApplyWhitelist](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:775) |
| 中性/移回色（→ 总览）                  | `#757575`                                                                             | [btnBack](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:640)           |
| 文字主色                               | `#212121`                                                                             | 列表名称、全局代理复选框                                                                              |
| 文字次色                               | `#666666`（说明）/ `#888888`（提示、包名）                                            | subtitle / hint / pkg                                                                                 |
| 文字弱色/禁用                          | `#999999`（空状态标题、系统标签）/ `#BBBBBB`（空状态描述）/ `#757575`（禁用按钮文字） | buildEmptyState / SIDE_BTN_DISABLED_TEXT                                                              |
| 边框/描边                              | `#DDDDDD` 1dp（搜索框）                                                               | [buildSearchBar](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:676)    |
| 分隔/标签底                            | `#EEEEEE`（系统标签）                                                                 | sysTag                                                                                                |
| 状态底色：白名单行                     | `#E3F2FD`（浅蓝）                                                                     | [getView](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:1259)          |
| 状态底色：总览勾选行                   | `#EDE7F6`（浅紫）                                                                     | 同上 :1261                                                                                            |
| 状态底色：分类栏勾选行                 | `#E8F5E9`（浅绿）                                                                     | 同上 :1272                                                                                            |
| 禁用按钮底                             | `#BDBDBD` / 未选中底 `#E0E0E0`（文字 `#424242`）                                      | [SIDE*BTN*\*](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:121)       |
| Snackbar 底 / 撤销文字                 | `#323232` / `#BB86FC`                                                                 | buildUi                                                                                               |
| 小按钮文字（全选/反选）                | `#6200EE`                                                                             | [makeSmallButton](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:790)   |

**深浅色主题**：该页面**只有浅色一套取值，没有深色主题适配**（无 `values-night`、无 `isDarkMode` 判断）。Fyne 侧目前也强制 `theme.LightTheme()`（[`main.go`](main.go:29)），两侧一致地"无深色"，但这是待确认项（§8）。

---

## 5. 排版规范

| 层级                             | 字号 | 字重    | 用途                      |
| -------------------------------- | ---- | ------- | ------------------------- |
| 页面标题                         | 20sp | Bold    | 工具栏标题                |
| 返回图标                         | 22sp | Bold    | 「←」                     |
| 列表主文本                       | 15sp | Regular | 应用名                    |
| Tab 标签 / 搜索框 / Snackbar     | 14sp | Regular | —                         |
| 空状态标题                       | 16sp | Regular | `#999999`                 |
| 空状态描述 / 选择信息 / 全局代理 | 13sp | Regular | —                         |
| 说明/提示/包名/按钮文字          | 12sp | Regular | 按钮统一 12sp（含主按钮） |
| 徽标 / 系统标签                  | 10sp | Regular | —                         |

规律：**标题用粗体+大字号，正文 13–15sp，辅助信息 12sp，徽标 10sp**；行高未显式设置（依赖系统默认）。主按钮文字也是 12sp，偏小（见 §7）。

---

## 6. 形状与质感

- 圆角：主操作按钮 **18dp**、悬浮按钮/搜索框 **20dp**（胶囊形）、计数徽标 **8dp**、系统标签 **4dp**。
- 边框：仅搜索框有 1dp `#DDDDDD` 描边；焦点态按钮叠加 **2dp `#1976D2` 描边**（[`makeSideButtonDrawable`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:1071)）。
- 层次感：不用阴影渐变，用 `setElevation`：工具栏/标签行 2dp、底部栏 4dp、按钮显式 `setElevation(0)`（扁平按钮）。
- 按下态：背景与白色按 25% 混合模拟变暗（[`mixWithWhite`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:1082)），文字同步变暗。

---

## 7. 交互状态表现

- **Tab**：选中=蓝字+2dp 指示条；未选中=灰字+透明指示条（占位保持等高）。
- **侧边按钮三态**（[`applySideButtonStyle`](android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java:1014)）：优先级 禁用 > 选中 > 未选中；禁用=灰底 `#BDBDBD`+灰字；未选中=浅灰底 `#E0E0E0`+深灰字 `#424242`；选中=语义原色+白字；按下=变暗 25%；焦点=2dp 主题色描边。
- **列表行状态**：勾选/选中 → 行底色变化（总览浅紫 `#EDE7F6`、分类栏浅绿 `#E8F5E9`）；白名单 → 浅蓝 `#E3F2FD`（**优先级高于勾选色**）；未勾选 → 白色。文本策略随状态切换：未勾选单行省略，勾选后换行完整展示长包名。
- **空状态**：列表区内水平+垂直居中，标题 16sp `#999999` + 描述 13sp `#BBBBBB`。
- **错误/提示**：轻提示用 Toast；可撤销操作用 Snackbar（深灰底+撤销按钮，200ms 滑入、4s 消失）；破坏性操作（恢复默认）用 AlertDialog 确认。
- **加载**：扫描中仅有注释占位（"可在标题区显示加载中..."），**实际未实现加载指示**——现状缺口。
- **无障碍**：悬浮按钮与返回键均设置 `contentDescription`（TalkBack）；复选框禁用自身点击、由行级点击代理（保证整行可点）。

---

## 8. 可落地的设计规范清单（设计令牌 + Go 代码）

### 8.1 设计令牌总表

| 类别     | 令牌                                                           | 值                                                                  |
| -------- | -------------------------------------------------------------- | ------------------------------------------------------------------- |
| 颜色     | 背景 / 面                                                      | `#F5F5F5` / `#FFFFFF`                                               |
| 颜色     | 主色                                                           | `#1976D2`                                                           |
| 颜色     | 动作色：代理/警告/成功/中性                                    | `#9C6ADE` / `#B26A00` / `#00897B` / `#757575`                       |
| 颜色     | 文字 主/次/弱/禁用                                             | `#212121` / `#666666`、`#888888` / `#999999`、`#BBBBBB` / `#757575` |
| 颜色     | 状态底 白名单/勾选紫/勾选绿                                    | `#E3F2FD` / `#EDE7F6` / `#E8F5E9`                                   |
| 颜色     | 边框 / 标签底                                                  | `#DDDDDD` / `#EEEEEE`                                               |
| 间距     | 页面水平 / 栏内水平 / 控件间                                   | 16 / 12 / 4–8                                                       |
| 间距     | 垂直：说明 8、提示 4、行 10                                    | —                                                                   |
| 圆角     | 主按钮 18 / 胶囊 20 / 徽标 8 / 标签 4                          | —                                                                   |
| 字号     | 20 标题 / 15 正文 / 14 Tab / 13 辅助 / 12 说明与按钮 / 10 徽标 | —                                                                   |
| 控件尺寸 | 悬浮按钮 88×40、主按钮高 40、小按钮高 36、指示条 2             | —                                                                   |
| 断点     | 窄屏阈值 360dp                                                 | —                                                                   |

### 8.2 集中样式常量文件（建议新建 `ui/theme.go`）

```go
// ui/theme.go
package ui

import "image/color"

// ---- 颜色令牌（与 AppClassificationActivity 原生实现一一对应）----
var (
    ColorPageBG    = color.RGBA{0xF5, 0xF5, 0xF5, 0xFF} // 页面背景
    ColorSurface   = color.RGBA{0xFF, 0xFF, 0xFF, 0xFF} // 容器/卡片面

    ColorPrimary   = color.RGBA{0x19, 0x76, 0xD2, 0xFF} // 主色：Tab/返回/徽标/焦点
    ColorActionProxy   = color.RGBA{0x9C, 0x6A, 0xDE, 0xFF} // → 代理
    ColorActionWarn    = color.RGBA{0xB2, 0x6A, 0x00, 0xFF} // → 不代理
    ColorActionSuccess = color.RGBA{0x00, 0x89, 0x7B, 0xFF} // 应用白名单/恢复默认
    ColorActionNeutral = color.RGBA{0x75, 0x75, 0x75, 0xFF} // → 总览

    ColorTextPrimary   = color.RGBA{0x21, 0x21, 0x21, 0xFF}
    ColorTextSecondary = color.RGBA{0x66, 0x66, 0x66, 0xFF}
    ColorTextHint      = color.RGBA{0x88, 0x88, 0x88, 0xFF}
    ColorTextWeak      = color.RGBA{0x99, 0x99, 0x99, 0xFF}
    ColorTextDisabled  = color.RGBA{0x75, 0x75, 0x75, 0xFF}

    ColorBorder     = color.RGBA{0xDD, 0xDD, 0xDD, 0xFF}
    ColorTagBG      = color.RGBA{0xEE, 0xEE, 0xEE, 0xFF}
    ColorRowWhitelist = color.RGBA{0xE3, 0xF2, 0xFD, 0xFF} // 白名单行
    ColorRowCheckedP  = color.RGBA{0xED, 0xE7, 0xF6, 0xFF} // 总览勾选行
    ColorRowCheckedG  = color.RGBA{0xE8, 0xF5, 0xE9, 0xFF} // 分类栏勾选行
    ColorBtnDisabledBG = color.RGBA{0xBD, 0xBD, 0xBD, 0xFF}
    ColorBtnIdleBG     = color.RGBA{0xE0, 0xE0, 0xE0, 0xFF}
    ColorSnackbarBG    = color.RGBA{0x32, 0x32, 0x32, 0xFF}
    ColorSnackbarAction = color.RGBA{0xBB, 0x86, 0xFC, 0xFF}
)

// ---- 间距令牌（Fyne 无 dp 概念，以像素近似；Android 1dp≈Fyne 在 160dpi 下 1px 的 1/160 英寸单位，
// 这里直接采用与原生视觉比例一致的 px 值，桌面端可按需缩放）----
const (
    SpacePageH   = 16 // 页面水平边距
    SpaceSectionH = 12 // 栏内水平边距
    SpaceGap     = 8  // 控件间标准间距
    SpaceGapSm   = 4  // 控件间小间距
    SpaceRowV    = 10 // 列表行垂直 padding
    SpaceHintV   = 4  // 提示文字垂直 padding
)

// ---- 圆角令牌 ----
const (
    RadiusPill    = 20 // 胶囊按钮/搜索框
    RadiusButton  = 18 // 主操作按钮
    RadiusBadge   = 8  // 计数徽标
    RadiusTag     = 4  // 小标签
    IndicatorH    = 2  // Tab 指示条高度
)

// ---- 字号令牌（Fyne 主题 TextSize 为像素；sp→px 在 160dpi 下 1sp≈1px 基准）----
const (
    TextTitle   = 20
    TextBody    = 15
    TextTab     = 14
    TextAux     = 13
    TextCaption = 12
    TextBadge   = 10
)

// ---- 控件尺寸 ----
const (
    BtnHeightMain = 40
    BtnHeightSmall = 36
    SideBtnWidth  = 88
    NarrowBreakpoint = 360
)
```

### 8.3 基于 Fyne 主题的定制方式

Fyne v2 通过 `theme.Theme` 接口定制。建议新建 `ui/goout_theme.go`，包装 `theme.LightTheme()` 并覆盖关键项，在 [`main.go`](main.go:29) 处替换：

```go
// ui/goout_theme.go
package ui

import (
    "image/color"

    "fyne.io/fyne/v2"
    "fyne.io/fyne/v2/theme"
)

type gooutTheme struct{ fyne.Theme }

func NewGoOutTheme() theme.Theme {
    return &gooutTheme{theme.LightTheme()}
}

func (t *gooutTheme) Color(n theme.ColorName) color.Color {
    switch n {
    case theme.ColorNameBackground:
        return ColorPageBG
    case theme.ColorNameInputBackground, theme.ColorNameOverlayBackground:
        return ColorSurface
    case theme.ColorNamePrimary:
        return ColorPrimary
    case theme.ColorNameForeground:
        return ColorTextPrimary
    case theme.ColorNamePlaceHolder:
        return ColorTextHint
    case theme.ColorNameDisabled:
        return ColorTextDisabled
    case theme.ColorNameSeparator:
        return ColorBorder
    case theme.ColorNameButton:
        return ColorActionSuccess // 默认按钮主色对齐"成功/确认"语义
    default:
        return t.Theme.Color(n)
    }
}

func (t *gooutTheme) Size(n theme.SizeName) fyne.Size {
    switch n {
    case theme.SizeNamePadding:
        return SpaceGap
    case theme.SizeNameText:
        return TextBody
    case theme.SizeNameHeadingText:
        return TextTitle
    case theme.SizeNameSubHeadingText:
        return TextTab
    case theme.SizeNameInputRadius:
        return RadiusPill
    case theme.SizeNameSelectionRadius:
        return RadiusBadge
    default:
        return t.Theme.Size(n)
    }
}
```

```go
// main.go 修改点
a.Settings().SetTheme(ui.NewGoOutTheme()) // 替换 theme.LightTheme()
```

### 8.4 可复用封装组件（建议新建 `ui/components.go`）

```go
// ui/components.go
package ui

import (
    "fyne.io/fyne/v2"
    "fyne.io/fyne/v2/container"
    "fyne.io/fyne/v2/widget"
)

// PageContainer：页面容器（灰底 + 水平 16px 边距 + 纵向堆叠）
func PageContainer(children ...fyne.CanvasObject) *fyne.Container {
    return container.NewVBox(append([]fyne.CanvasObject{
        widget.NewSeparator(), // 可选顶部分隔
    }, children...)...)
}

// SectionTitle：分组区块标题（粗体、主文字色）
func SectionTitle(text string) *widget.Label {
    l := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
    return l
}

// HintText：说明性文字（12px、次色）
func HintText(text string) *widget.Label {
    l := widget.NewLabel(text)
    l.Truncation = fyne.TextTruncateEllipsis
    return l
}

// FormRow：表单行（左标签 + 右控件，水平布局）
func FormRow(label string, w fyne.CanvasObject) *fyne.Container {
    l := widget.NewLabel(label)
    l.Truncation = fyne.TextTruncateEllipsis
    return container.NewBorder(nil, nil, l, nil, w)
}

// PrimaryButton：主操作按钮（成功色 #00897B、白字、高 40）
func PrimaryButton(label string, action func()) *widget.Button {
    b := widget.NewButton(label, action)
    b.Importance = widget.HighImportance
    return b
}

// SecondaryButton：次级/中性按钮（灰 #757575 语义）
func SecondaryButton(label string, action func()) *widget.Button {
    b := widget.NewButton(label, action)
    b.Importance = widget.MediumImportance
    return b
}

// SwitchRow：开关行（标签 + Check，整行可点）
func SwitchRow(label string, checked bool, onChanged func(bool)) *fyne.Container {
    c := widget.NewCheck(label, onChanged)
    c.SetChecked(checked)
    return container.NewBorder(nil, nil, nil, nil, c)
}

// EmptyState：空状态（标题 + 描述，居中弱色）
func EmptyState(title, desc string) *fyne.Container {
    t := widget.NewLabelWithStyle(title, fyne.TextAlignCenter, fyne.TextStyle{})
    d := widget.NewLabelWithStyle(desc, fyne.TextAlignCenter, fyne.TextStyle{})
    return container.NewVBox(t, d)
}
```

> 说明：Fyne 的 `widget.Button` 不支持任意背景色/圆角，若需要严格还原胶囊按钮与多色语义按钮，需自定义 `widget.Widget` 实现（实现 `CreateRenderer`/`Refresh`/`Tapped`），或接受"用 Importance + 主题色近似"的降级方案。这是推广时的主要技术约束（§9 风险）。

---

## 9. 向其它界面推广的落地方案

| 界面元素                                                                                              | 套用方式                                                                                           | 与现状差异 / 改造点                                                                                                  | 优先级 |
| ----------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- | ------ |
| 顶部导航（[`dashboard.go`](ui/dashboard.go:551) 标题区）                                              | 改用 `SectionTitle` + 工具栏式布局：返回/标题/操作按钮一行，白底                                   | 现状是居中粗体 Label + HBox 按钮，无工具栏容器；需新增顶部栏组件                                                     | 高     |
| 列表项（日志区、未来应用列表）                                                                        | 行 padding 16/10、双行文本（15/12sp）、状态底色规则                                                | 现状日志为单一 Label 无行结构；需引入列表行组件                                                                      | 中     |
| 对话框/弹出面板（[`showSettingsDialog`](ui/dashboard_settings.go:61)、`showConfigCheckResultDialog`） | 全屏尺寸策略保留；内部用 `PageContainer`+`SectionTitle`+`FormRow` 重排；按钮区用 Primary/Secondary | 现状表单为 `widget.Form` 默认样式，无分组标题层级（仅一个粗体 Label）；入站/出站/规则区块用 `Separator` 分隔而非卡片 | 高     |
| 设置页（主设置/入站/出站/路由 Tab）                                                                   | Tab 行样式对齐原生：选中蓝字+2dp 指示条（Fyne AppTabs 默认即近似此风格，需主题色对齐 `#1976D2`）   | Fyne AppTabs 默认指示条颜色来自主题 Primary，定制主题后即自动对齐；计数徽标需自绘                                    | 中     |
| 空状态与错误提示                                                                                      | 用 `EmptyState` 组件替换裸 Label；错误统一 `dialog.ShowError` + Toast 式轻提示                     | 现状空状态不存在（日志区无空态）；错误提示已有但文案风格不统一                                                       | 中     |
| 加载指示                                                                                              | 新增：扫描/启动中显示 Spinner + "加载中"文字                                                       | 现状完全缺失（原生侧仅有注释占位）                                                                                   | 中     |
| 底部操作栏                                                                                            | 白底 + elevation 近似（Fyne 无 elevation，用 Separator + 背景色区分）+ 主按钮右对齐                | 现状 [`bottomContainer`](ui/dashboard_settings.go:1135) 为 HBox 无容器样式                                           | 中     |

### 兼容性风险

1. **与 Fyne 默认主题**：自定义主题覆盖 `ColorNameButton` 等会影响所有按钮（包括对话框按钮），需逐项验证；`SizeNameInputRadius` 改 20px 会让所有 Entry 变胶囊形，与原生搜索框一致但可能过圆。
2. **系统控件**：Fyne 的 `widget.Check`/`Select`/`Form` 外观由主题驱动，无法像原生那样逐控件设色；多色语义按钮（紫/橙/青绿）在 Fyne 中无对应 Importance，只能自定义渲染器或放弃多色、收敛为单一主色——**这是规范移植的最大折损点，需设计决策**。
3. **深浅色切换**：两侧目前都只有浅色。若未来引入深色，原生侧需新增 `values-night` 或代码判断，Fyne 侧需 `DarkTheme` 变体；令牌文件应预留 `ColorSet{Light, Dark}` 结构。
4. **多语言与长文本**：原生侧已处理（单行省略 vs 勾选后换行）；Fyne 侧 `widget.Form` 标签过长会挤压控件，需用 `Truncation` + `container.NewBorder` 约束；英文翻译后 Tab 文案变长，等宽 Tab 可能溢出（原生已 `setEllipsize(END)`，Fyne AppTabs 无此保护）。
5. **平板宽屏**：原生侧仅 360dp 单断点；Fyne 桌面端窗口 450×650（[`dashboard.go`](ui/dashboard.go:564)）与对话框全屏策略并存，推广时需定义"宽屏是否双栏/侧边按钮是否改侧栏"，目前规范未覆盖。

---

## 10. 源码中与规范不一致 / 未覆盖之处

1. **触摸目标偏小**：小按钮 36dp、徽标 16dp、返回键文字按钮无最小宽高约束，低于 48dp 无障碍标准。建议统一最小 48dp（或至少 44dp）。
2. **主按钮文字 12sp 偏小**：「应用白名单」是核心操作，建议提升到 14sp。
3. **加载状态缺失**：`state.scanning` 仅有注释占位，无实际 UI。
4. **无深色主题**：两侧均硬编码浅色（[`main.go`](main.go:29) 强制 LightTheme；原生无 night 资源）。
5. **多色语义按钮与 Material 单一主色原则冲突**：紫/橙/青绿/灰四色并存，缺乏统一语义映射文档（哪个颜色=哪类操作）。建议固化：蓝=导航/主色，青绿=确认/成功，橙=警告/否定，紫=次级动作，灰=中性/禁用。
6. **Snackbar 撤销按钮 `#BB86FC`** 是 Material 深色主题紫，与浅色页面主色 `#1976D2` 不一致，疑似历史遗留。
7. **Fyne 侧设置对话框与原生代理页风格割裂**：Fyne 侧全是默认主题控件（无圆角、无间距规范、Separator 当卡片分隔），是推广改造的主战场。

---

## 11. 待确认问题（不臆测，需设计意图确认）

1. **深色主题是否纳入规范**？若纳入，深色下各令牌取值（背景、面、文字、状态底色）需你提供或确认由系统派生。
2. **多色语义按钮是否保留**？Fyne 移植时是"自定义渲染器还原多色"还是"收敛为单一主色 + Importance 分级"？
3. **Fyne 侧 dp→px 换算基准**：原生用 dp/sp，Fyne 用像素；桌面端高 DPI 下是否按 1dp=1px 直接映射，还是引入缩放因子？
4. **宽屏/平板布局**：是否需要双栏（列表+侧边操作栏）布局？360dp 断点是否适用于平板？
5. **Snackbar 撤销色 `#BB86FC`** 是有意保留还是应改为主色 `#1976D2`？
6. **触摸目标**：是否接受把小按钮/徽标提升到 48dp/24dp 的无障碍修正（会改变现有视觉密度）？
7. **Fyne 设置对话框是否也要"全屏化"**（当前已是父窗口尺寸），还是改为居中卡片式弹窗？两种模式并存会破坏规范一致性。

用户确认：

1. **深色主题是否纳入规范** 纳入，由系统派生。
2. **多色语义按钮是否保留** "自定义渲染器还原多色"
3. **Fyne 侧 dp→px 换算基准**：原生用 dp/sp，Fyne 用像素；桌面端高 DPI 下按 1dp=1px 直接映射。
4. **宽屏/平板布局**：需要双栏（列表+侧边操作栏）布局，360dp 断点适用于平板。
5. **Snackbar 撤销色 `#BB86FC`** 应改为主色 `#1976D2`。
6. **Fyne 侧设置对话框与原生代理页风格割裂**：Fyne 侧全是默认主题控件（无圆角、无间距规范、Separator 当卡片分隔），可自定义控件实现还原原生代理页风格。
