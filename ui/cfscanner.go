// ui/cfscanner.go
// 「自定义线路」功能：cf-scanner 优选 IP 的配置弹窗、扫描执行器与日志适配器。
// 交互编排（弹窗触发、UI 锁定、结果回退）在 dashboard.go 的线路选择回调中完成，
// 本文件只提供可复用的弹窗构造、默认值推导与扫描流程封装。
package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	cfsscanner "github.com/gzjjjfree/cf-scanner/v2/scanner"
	cfscutils "github.com/gzjjjfree/cf-scanner/v2/utils"
	"github.com/gzjjjfree/goout/data"
	"github.com/schollz/progressbar/v3"
)

// cfScanParams 是 cf-scanner 优选 IP 的用户可配置参数集（弹窗字段的一一对应）。
type cfScanParams struct {
	TestAddr   string  // 测试地址（SNI 域名/测速下载链接）
	Latency    int     // 延时阈值（ms）
	IPv4       bool    // 是否扫描 IPv4 列表
	IPv6       bool    // 是否扫描 IPv6 列表
	KeepNum    int     // 保留数（最终结果保留数量）
	PerSegment int     // 每 IP 段筛选数（抽样数）
	Speed      float64 // 最低下载速度（MB/s）
	WsPath     string  // WS 路径（深度测速阶段的 WS 可用性检查）
	Append     bool    // 追加写入：优选结果按地址去重追加到独立追加文件（okresult.json）；结果文件仍覆盖
	// AppendSource IP 源只采用追加文件（okresult.json）中的地址：勾选后
	// IPV4/IPV6 不可选（禁用），扫描不再解析/下载 ip.txt 列表。
	AppendSource bool
	// UsePrev 使用旧优选IP：跳过扫描，直接复用上次优选结果（last_result.json）
	// 作为当前 IP 池；仅当存在历史优选结果时可选。
	UsePrev bool
}

// defaultCFScanParams 从当前 V2Ray 配置的出站推导弹窗默认值：
// 测试地址默认「出站 ServerName + /speedtest.zip」（ServerName 为空时回退
// cf-scanner 内置默认测速地址）；ws 路径默认取出站 wsSettings.path。
func defaultCFScanParams(cfg *data.Config) cfScanParams {
	serverName, wsPath := "", ""
	if _, configBytes, _, err := resolveSharedV2RayConfig(cfg); err == nil {
		if vcfg, perr := ParseV2RayConfig(configBytes); perr == nil {
			for _, ob := range vcfg.Outbounds {
				if ob == nil || ob.StreamSettings == nil {
					continue
				}
				if serverName == "" && ob.StreamSettings.TLS != nil {
					serverName = strings.TrimSpace(ob.StreamSettings.TLS.ServerName)
				}
				if wsPath == "" && ob.StreamSettings.WS != nil {
					wsPath = strings.TrimSpace(ob.StreamSettings.WS.Path)
				}
			}
		}
	}
	testAddr := cfsscanner.DefaultSniDomain
	if serverName != "" {
		testAddr = serverName + "/speedtest.zip"
	}
	return cfScanParams{
		TestAddr:   testAddr,
		Latency:    800,
		IPv4:       true,
		IPv6:       true,
		KeepNum:    3,
		PerSegment: 200,
		Speed:      2,
		WsPath:     wsPath,
		Append:     true, // 「写入追加文件」默认勾选
	}
}

// showCustomLineDialog 显示「运行 cf-scanner 优选 IP」配置弹窗。
// done 回调在 UI 线程执行：ok=true 表示用户点击确认（p 为解析后的参数），
// ok=false 表示取消（p 无意义）。数值字段的合法性由 FormItem 校验拦截，
// 校验不通过时确认按钮被禁用，回调不会收到非法值。
func showCustomLineDialog(w fyne.Window, def cfScanParams, done func(ok bool, p cfScanParams)) {
	addrEntry := widget.NewEntry()
	addrEntry.SetText(def.TestAddr)

	latencyEntry := widget.NewEntry()
	latencyEntry.SetText(strconv.Itoa(def.Latency))
	latencyEntry.Validator = validatePositiveIntEntry("延时")

	keepEntry := widget.NewEntry()
	keepEntry.SetText(strconv.Itoa(def.KeepNum))
	keepEntry.Validator = validatePositiveIntEntry("保留数")

	perSegEntry := widget.NewEntry()
	perSegEntry.SetText(strconv.Itoa(def.PerSegment))
	perSegEntry.Validator = validatePositiveIntEntry("每IP段筛选数")

	speedEntry := widget.NewEntry()
	speedEntry.SetText(strconv.FormatFloat(def.Speed, 'f', -1, 64))
	speedEntry.Validator = validatePositiveFloatEntry("下载速度")

	wsEntry := widget.NewEntry()
	wsEntry.SetText(def.WsPath)

	ipv4Check := widget.NewCheck("IPV4", nil)
	ipv4Check.SetChecked(def.IPv4)
	ipv6Check := widget.NewCheck("IPV6", nil)
	ipv6Check.SetChecked(def.IPv6)

	// 追加文件 IP 源：勾选后 IP 源只采用追加文件（okresult.json）中的地址，
	// IPV4/IPV6 不可选（禁用）；取消勾选恢复列表扫描模式。
	// 先挂 OnChanged 再 SetChecked：初始状态（def.AppendSource）变化时自动联动禁用/启用。
	appendSourceCheck := widget.NewCheck("追加文件", nil)
	appendSourceCheck.OnChanged = func(checked bool) {
		if checked {
			ipv4Check.Disable()
			ipv6Check.Disable()
		} else {
			ipv4Check.Enable()
			ipv6Check.Enable()
		}
	}
	appendSourceCheck.SetChecked(def.AppendSource)

	// 追加写入开关（默认勾选）：优选结果按地址去重追加到独立追加文件 okresult.json
	//（多次扫描的 IP 池累积，v2ray 不读取该文件，作为可手动筛选的累积记录）；
	// 结果文件 result/result.json 始终用本次扫描结果覆盖（v2ray 读取的 IP 池）。
	appendCheck := widget.NewCheck("写入追加文件", nil)
	appendCheck.SetChecked(def.Append)

	// 使用旧优选IP：仅当存在历史优选结果（专门文件 last_result.json 存在且有
	// 可用地址）时可选；勾选后跳过扫描，直接复用上次优选结果作为当前 IP 池。
	usePrevCheck := widget.NewCheck("使用旧优选IP", nil)
	usePrevCheck.SetChecked(def.UsePrev)
	if !hasPrevResult() {
		usePrevCheck.Disable()
	}

	// 编辑结果文件 / 追加文件：打开内置文本编辑器手动修改对应文件
	//（保存时校验 JSON 数组格式，非法内容会导致 v2ray 核心加载地址池失败）。
	editResultBtn := widget.NewButton("编辑结果文件", func() {
		showFileEditor(w, resultFilePath(), "编辑结果文件")
	})
	editAppendBtn := widget.NewButton("编辑追加文件", func() {
		showFileEditor(w, appendFilePath(), "编辑追加文件")
	})

	items := []*widget.FormItem{
		{Text: "测试地址", Widget: addrEntry},
		{Text: "延时 (ms)", Widget: latencyEntry},
		// 三个勾选框纵向排列：横排会使该行最小宽度超过窄屏手机屏幕宽度，
		// 弹窗被 MinSize 钳制后溢出屏幕右缘（与「文件编辑」行同理）。
		{Text: "IP版本", Widget: container.NewVBox(ipv4Check, ipv6Check, appendSourceCheck)},
		{Text: "保留数", Widget: keepEntry},
		{Text: "每IP段筛选数", Widget: perSegEntry},
		{Text: "下载速度 (MB/s)", Widget: speedEntry},
		{Text: "ws路径", Widget: wsEntry},
		{Text: "结果写入", Widget: appendCheck},
		{Text: "复用历史", Widget: usePrevCheck},
		// 两个编辑按钮纵向排列：横向 HBox 会使该行最小宽度超过窄屏手机屏幕
		// 宽度，弹窗被 MinSize 钳制后溢出屏幕右缘。
		{Text: "文件编辑", Widget: container.NewVBox(editResultBtn, editAppendBtn)},
	}

	d := dialog.NewForm("运行 cf-scanner 优选 IP", "确认", "取消", items, func(ok bool) {
		if !ok {
			done(false, cfScanParams{})
			return
		}
		latency, _ := strconv.Atoi(strings.TrimSpace(latencyEntry.Text))
		keep, _ := strconv.Atoi(strings.TrimSpace(keepEntry.Text))
		perSeg, _ := strconv.Atoi(strings.TrimSpace(perSegEntry.Text))
		speed, _ := strconv.ParseFloat(strings.TrimSpace(speedEntry.Text), 64)
		done(true, cfScanParams{
			TestAddr:     strings.TrimSpace(addrEntry.Text),
			Latency:      latency,
			IPv4:         ipv4Check.Checked,
			IPv6:         ipv6Check.Checked,
			KeepNum:      keep,
			PerSegment:   perSeg,
			Speed:        speed,
			WsPath:       strings.TrimSpace(wsEntry.Text),
			Append:       appendCheck.Checked,
			AppendSource: appendSourceCheck.Checked,
			UsePrev:      usePrevCheck.Checked,
		})
	}, w)

	// 弹窗宽度：在可见区域（桌面端为父窗口画布，Android 端窗口即屏幕）
	// 左右各留 customLineDialogSideMargin 的边距，其余撑满。
	// Fyne v2 无公开的屏幕尺寸 API，父窗口画布是跨平台最接近「屏幕」的参照。
	// 高度保持表单自然高度；宽度不小于表单最小宽度（Resize 内部也会钳制）。
	if size := w.Canvas().Size(); size.Width > 0 {
		width := size.Width - 2*customLineDialogSideMargin
		if minSize := d.MinSize(); width < minSize.Width {
			width = minSize.Width
		}
		d.Resize(fyne.NewSize(width, d.MinSize().Height))
	}
	d.Show()
}

// customLineDialogSideMargin 是自定义线路配置弹窗与可见区域左右边缘的边距（像素）。
// 取较小值：表单行（如 IP版本 行的三个勾选框）最小宽度较大，边距过大会让
// 窄屏手机上弹窗溢出屏幕右缘。
const customLineDialogSideMargin = 8

func validatePositiveIntEntry(name string) func(string) error {
	return func(s string) error {
		v, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || v <= 0 {
			return fmt.Errorf("%s必须为正整数", name)
		}
		return nil
	}
}

func validatePositiveFloatEntry(name string) func(string) error {
	return func(s string) error {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || v <= 0 {
			return fmt.Errorf("%s必须为正数", name)
		}
		return nil
	}
}

// cfScanLogger 把 dashboard 日志管线适配为 cf-scanner 的 Logger / ProgressLogger 接口。
// cf-scanner 有两类输出：语义日志（WriteLog 带 \n 结尾）与进度条渲染片段
// （经 io.Writer 转发、无 \n、含 \r 控制字符）。语义日志逐行转发到 UI 日志框；
// 进度片段累积在缓冲区，由后台协程每秒提取最新渲染段，经 onProgress 回调转发——
// dashboard 侧以「原位替换」方式写入日志区（覆写上一条进度行），
// 既不让日志框被高频渲染刷屏，也保证测速过程有单行可见进度。
type cfScanLogger struct {
	mu         sync.Mutex
	frag       strings.Builder
	on         func(string)
	onProgress func(string) // 进度片段专用回调（原位替换），nil 时回退 on

	stopCh   chan struct{}
	stopOnce sync.Once
}

func newCFScanLogger(on func(string), onProgress func(string)) *cfScanLogger {
	l := &cfScanLogger{on: on, onProgress: onProgress, stopCh: make(chan struct{})}
	go l.progressLoop()
	return l
}

// stop 结束进度转发协程，并把最后一条进度渲染刷入日志框。
func (l *cfScanLogger) stop() {
	l.stopOnce.Do(func() { close(l.stopCh) })
}

func (l *cfScanLogger) progressLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-l.stopCh:
			l.emitProgress()
			return
		case <-ticker.C:
			l.emitProgress()
		}
	}
}

// emitProgress 从片段缓冲提取最新进度条渲染段并转发（进度条同一行
// 以 \r 反复重写，取最后一段非空内容）。
func (l *cfScanLogger) emitProgress() {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.frag.String()
	if s == "" {
		return
	}
	l.frag.Reset()
	seg := s
	if i := strings.LastIndexByte(seg, '\r'); i >= 0 {
		seg = seg[i+1:]
	}
	seg = strings.TrimSpace(seg)
	if seg == "" {
		return
	}
	if l.onProgress != nil {
		l.onProgress(seg)
		return
	}
	if l.on != nil {
		l.on(seg)
	}
}

// WriteLog 实现 cf-scanner 的日志接口：带 \n 的语义日志逐行转发；
// 无 \n 的进度条渲染片段累积到缓冲，由 progressLoop 节流转发。
func (l *cfScanLogger) WriteLog(msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !strings.Contains(msg, "\n") {
		l.frag.WriteString(msg)
		return
	}
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" && l.on != nil {
			l.on(line)
		}
	}
}

// GetTheme 实现 scanner.ProgressUI：纯文本进度条主题（UI 日志框不渲染 ANSI）。
func (l *cfScanLogger) GetTheme() progressbar.Theme {
	return progressbar.Theme{
		Saucer:        "=",
		SaucerHead:    ">",
		SaucerPadding: " ",
		BarStart:      "[",
		BarEnd:        "]",
	}
}

// GetColorCodes 实现 scanner.ProgressUI：UI 日志框不渲染 ANSI 颜色码。
func (l *cfScanLogger) GetColorCodes() bool { return false }

// runCustomLineScan 按用户参数执行 cf-scanner 优选 IP 完整流程：
// IP 列表解析（文件缺失时自动下载 Cloudflare 官方列表）→ 连通性/延时扫描 →
// 深度测速（含 ws 路径的 WS 可用性检查）→ 结果写入绝对路径
// <TargetDir>/result/result.json（v5-result 核心启动时读取的 IP 池文件；
// TargetDir 在 Android 上为应用可写私有目录、桌面端为可执行文件所在目录，
// 与核心读取目录一致）。勾选「写入追加文件」时，结果另按地址去重追加到
// <TargetDir>/okresult.json（独立累积记录，v2ray 不读取）。有结果产生时
// 还写入旧优选结果专门文件 last_result.json（供下次「使用旧优选IP」复用）；
// 勾选「使用旧优选IP」时跳过扫描，直接复用旧优选结果作为当前 IP 池。
// 返回优选到的 IP 列表；未优选到任何可用 IP 时返回 (nil, nil)。
// onLog 转发语义日志；onProgress 转发进度渲染片段（dashboard 侧原位替换上一条进度行，
// 传 nil 时回退到 onLog 逐条追加）。
func runCustomLineScan(ctx context.Context, p cfScanParams, onLog func(string), onProgress func(string)) ([]string, error) {
	// 使用旧优选IP：跳过扫描，直接复用旧优选结果作为当前 IP 池。
	if p.UsePrev {
		addrs, err := readAddressFile(lastResultFilePath())
		if err != nil {
			return nil, err
		}
		if len(addrs) == 0 {
			return nil, errors.New("旧优选结果文件中没有可用地址")
		}
		if werr := writeResultJSONFile(resultFilePath(), addrs); werr != nil {
			return nil, werr
		}
		onLog(fmt.Sprintf("[CustomLine] 已复用旧优选结果，共 %d 个 IP，写入: %s", len(addrs), resultFilePath()))
		return addrs, nil
	}
	if !p.AppendSource && !p.IPv4 && !p.IPv6 {
		return nil, errors.New("请至少勾选一个 IP 版本（IPV4/IPV6）")
	}
	conf := cfsscanner.ScanConfig{
		NThreads:   100,
		MaxLatency: int64(p.Latency),
		FinalCount: p.KeepNum,
		MinSpeed:   p.Speed,
		TestNum:    p.PerSegment,
		FilePath:   "ip.txt",
		SniDomain:  p.TestAddr,
		WsConnect:  p.WsPath,
		// OutPrefix 不再用于最终保存（优选结果改由下方绝对路径 jsonPath/csvPath 写入），
		// 保留合法相对路径仅为避免 Check() 产生路径告警。
		OutPrefix: "result/result",
		// JsonPath（追加输出文件）goout 并不使用：未启用 AppendMode，也不调用
		// AppendToJSONFile/CheckWSConnections。但 Check() 会把空串判为「路径无效」
		// 并回退到 okresult.json，产出的告警会被转发到 UI 日志造成误导；
		// 显式赋一个合法路径即可消除该告警。
		JsonPath: "result/result.json",
	}
	if p.IPv6 {
		conf.IPv6FilePath = "ips-v6.txt"
	}
	logger := newCFScanLogger(onLog, onProgress)
	defer logger.stop()
	// Check() 钳制非法参数并返回告警：告警转发到 UI 日志框，避免参数被静默修改。
	for _, warn := range conf.Check() {
		onLog(strings.TrimRight(warn, "\n"))
	}

	var ipGroups [][]string
	var total int
	if p.AppendSource {
		// IP 源只采用追加文件中的地址：直接读取 okresult.json，
		// 不解析 ip.txt/ips-v6.txt，也不自动下载 Cloudflare 官方列表。
		addrs, err := readAddressFile(appendFilePath())
		if err != nil {
			return nil, err
		}
		if len(addrs) == 0 {
			return nil, errors.New("追加文件中没有可用地址，请先勾选「写入追加文件」运行一次优选扫描")
		}
		ipGroups = append(ipGroups, addrs)
		total = len(addrs)
		onLog(fmt.Sprintf("[CustomLine] IP 源采用追加文件，共 %d 个地址", total))
	} else {
		if p.IPv4 {
			groups, count, err := cfscutils.ParseIP(ctx, conf.FilePath, conf.TestNum, "", "", logger)
			if err != nil {
				return nil, fmt.Errorf("解析 IPv4 列表失败: %w", err)
			}
			ipGroups = append(ipGroups, groups...)
			total += count
		}
		if p.IPv6 {
			groups, count, err := cfscutils.ParseIP6(ctx, conf.IPv6FilePath, conf.TestNum, "", "", logger)
			if err != nil {
				return nil, fmt.Errorf("解析 IPv6 列表失败: %w", err)
			}
			ipGroups = append(ipGroups, groups...)
			total += count
		}
	}
	if total <= 0 {
		return nil, errors.New("没有可扫描的 IP（列表为空或条目全部无效）")
	}

	results, err := cfsscanner.RunScanPool(ctx, conf, ipGroups, total, logger)
	if err != nil {
		return nil, err
	}
	sorted := cfsscanner.RunDeepTest(ctx, conf, conf.FinalCount, results, logger)
	if len(sorted) == 0 {
		return nil, nil
	}
	// 优选结果以绝对路径保存：<TargetDir>/result/result.json。
	// 不用 CWD 相对路径：CWD 与 TargetDir 不一致时（如 SetupV2rayHome 的 chdir
	// 失败）相对路径会写错目录，v5-result 核心读不到。
	// CSV 详细报告不能放进 result/ 目录：v5-result 核心的 Configloads 会遍历该
	// 目录、收集所有文件名包含 "result" 的文件并按 JSON 解析，CSV 解析失败会让
	// 整个加载中止并返回 nil（调用方忽略该错误），导致 result.json 也读不到。
	// 因此 CSV 放在 result/ 目录之外（TargetDir 根下）。
	jsonPath := resultFilePath()
	csvPath := filepath.Join(data.TargetDir(), "result.csv")
	if err := cfscutils.SaveToCSV(csvPath, sorted); err != nil {
		log.Printf("[CustomLine] 保存 CSV 失败: %v", err)
	}
	// 结果文件始终用本次扫描结果覆盖（v2ray 读取的 IP 池）。
	if err := cfscutils.SaveToJSON(jsonPath, sorted); err != nil {
		return nil, fmt.Errorf("写入优选结果 %s 失败: %w", jsonPath, err)
	}
	onLog(fmt.Sprintf("[CustomLine] 优选结果已保存: %s", jsonPath))
	if p.Append {
		// 追加写入：按地址去重累积到独立追加文件（result/ 目录之外，v2ray 不读取；
		// IPv6 地址归一化后去重，多次扫描的 IP 池叠加，可经「编辑追加文件」手动筛选）。
		if err := cfscutils.AppendToJSONFile(appendFilePath(), sorted, logger); err != nil {
			return nil, fmt.Errorf("追加优选结果到 %s 失败: %w", appendFilePath(), err)
		}
		onLog(fmt.Sprintf("[CustomLine] 优选结果已追加至: %s", appendFilePath()))
	}
	ips := make([]string, 0, len(sorted))
	for _, r := range sorted {
		ips = append(ips, r.IP)
	}
	// 写入旧优选结果专门文件：供下次「使用旧优选IP」复用。
	// 写失败不中止流程（结果文件已生效），仅记录日志。
	if herr := writeResultJSONFile(lastResultFilePath(), ips); herr != nil {
		log.Printf("[CustomLine] 保存旧优选结果失败: %v", herr)
	}
	return ips, nil
}

// resultFilePath 返回自定义线路结果文件的绝对路径
// （v5-result 核心启动时读取的 IP 池文件）。
func resultFilePath() string {
	return filepath.Join(data.TargetDir(), "result", "result.json")
}

// appendFilePath 返回「追加文件」的绝对路径：独立 IP 累积记录，位于 result/
// 目录之外（v2ray 核心只遍历 result/ 目录，不会读取它）。勾选「写入追加文件」
// 后优选结果按地址去重追加到这里，多次扫描的 IP 池累积，可手动编辑筛选。
func appendFilePath() string {
	return filepath.Join(data.TargetDir(), "okresult.json")
}

// resultAddress 是结果文件的 {address} 对象格式（与 v5-result 核心解析
// result.json 的格式一致）。
type resultAddress struct {
	Address string `json:"address"`
}

// readAddressFile 读取指定文件中的地址列表（{address} 对象 JSON 数组）。
// 供「追加文件」IP 源模式与「使用旧优选IP」复用模式使用：
// 文件不存在/为空/非法 JSON 时返回明确错误。
func readAddressFile(path string) ([]string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("文件不存在（%s），请先运行一次优选扫描", path)
		}
		return nil, fmt.Errorf("读取文件（%s）失败: %w", path, err)
	}
	var arr []resultAddress
	if err := json.Unmarshal(content, &arr); err != nil {
		return nil, fmt.Errorf("解析文件（%s，须为 JSON 数组）失败: %w", path, err)
	}
	addrs := make([]string, 0, len(arr))
	for _, item := range arr {
		if a := strings.TrimSpace(item.Address); a != "" {
			addrs = append(addrs, a)
		}
	}
	return addrs, nil
}

// lastResultFilePath 返回「旧优选结果」专门文件的绝对路径：每次优选扫描
// 产生结果时写入，供下次「使用旧优选IP」复用。位于 TargetDir 根下
// （result/ 目录之外），v2ray 核心不读取。
func lastResultFilePath() string {
	return filepath.Join(data.TargetDir(), "last_result.json")
}

// hasPrevResult 报告是否存在旧优选结果（专门文件存在且有可用地址）：
// 决定弹窗中「使用旧优选IP」是否可选。
func hasPrevResult() bool {
	addrs, err := readAddressFile(lastResultFilePath())
	return err == nil && len(addrs) > 0
}

// writeResultJSONFile 把地址列表按 {address} JSON 数组格式（与 v5-result
// 核心的 result.json 格式一致）原子写入指定路径。
func writeResultJSONFile(path string, addrs []string) error {
	items := make([]resultAddress, 0, len(addrs))
	for _, a := range addrs {
		items = append(items, resultAddress{Address: a})
	}
	out, err := json.MarshalIndent(items, "", "    ")
	if err != nil {
		return fmt.Errorf("序列化优选结果失败: %w", err)
	}
	if err := data.WriteFileAtomic(path, out); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	return nil
}

// showFileEditor 打开「编辑文件」弹窗：读取指定文件内容到多行文本框，手动编辑
// 后原子写回。保存前校验内容必须是合法 JSON 数组（{address} 对象数组）——
// 结果文件由 v5-result 核心按 JSON 数组解析，非法内容会让整个地址池加载失败
// （调用方忽略错误，cdn- 出站退回模板占位地址），因此校验不通过时拒绝保存并提示。
func showFileEditor(w fyne.Window, path, title string) {
	content, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			dialog.ShowInformation("提示", fmt.Sprintf("文件不存在：%s\n请先运行一次优选扫描（如需生成追加文件，请勾选「追加写入文件」）。", path), w)
		} else {
			dialog.ShowError(fmt.Errorf("读取文件失败：%w", err), w)
		}
		return
	}

	entry := widget.NewEntry()
	entry.MultiLine = true
	entry.SetMinRowsVisible(10)
	entry.SetText(string(content))

	// d 先声明后赋值：保存/取消按钮的闭包需要引用它（按钮先于弹窗构造）。
	var d *dialog.CustomDialog
	saveBtn := widget.NewButton("保存", func() {
		var arr []map[string]interface{}
		if jerr := json.Unmarshal([]byte(entry.Text), &arr); jerr != nil {
			dialog.ShowError(fmt.Errorf("内容不是合法的 JSON 数组，未保存：%w", jerr), w)
			return
		}
		if werr := data.WriteFileAtomic(path, []byte(entry.Text)); werr != nil {
			dialog.ShowError(fmt.Errorf("保存文件失败：%w", werr), w)
			return
		}
		log.Printf("[CustomLine] 已手动保存文件: %s", path)
		d.Hide()
	})
	cancelBtn := widget.NewButton("取消", func() { d.Hide() })

	d = dialog.NewCustomWithoutButtons(title, container.NewScroll(entry), w)
	d.SetButtons([]fyne.CanvasObject{saveBtn, cancelBtn})
	d.Resize(fyne.NewSize(480, 360))
	d.Show()
}
