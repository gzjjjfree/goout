// data/config.go
package data

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// ============================================================================
// 内嵌资产声明（集中管理）
//
// 所有 //go:embed 指令集中声明于此。embed 路径是相对于本文件（data/ 目录）的
// 固定路径——这是 Go embed 的标准用法，文件必须位于包目录（或其子目录）内。
//
// ⚠️ 目录结构调整时（如移动 result.json 到子目录、重命名 cu/ 目录），
// 必须同步修改下方对应的 //go:embed 路径，否则编译失败。
// 当前目录结构约定：
//   data/goout.json      → 默认 v2ray 配置
//   data/geosite.dat     → 域名分流规则库
//   data/result.json     → 移动线路节点订阅
//   data/cu/result.json  → 联通线路节点订阅
// ============================================================================

//go:embed goout.json
var defaultConfigFile []byte

//go:embed geosite.dat
var embeddedGeosite []byte

//go:embed result.json
var embeddedResultJSON []byte

//go:embed cu/result.json
var embeddedCuResultJSON []byte

// ResolvePath 将任意路径解析为执行目录下的文件路径（只读取执行目录下的文件）。
// 无论输入是绝对路径还是相对路径，返回值都保证不逃逸执行目录：
// 指向目录外的绝对路径、以及拼接后经 ../ 逃逸的相对路径，
// 一律回退到执行目录下的同名文件。
func ResolvePath(path string) string {
	dir := getTargetDir()
	if path == "" {
		return filepath.Join(dir, "goout.json")
	}
	candidate := path
	if !filepath.IsAbs(path) {
		// 相对路径先与执行目录拼接；Join 会 Clean 路径，
		// "sub/../a.json" 收敛为目录内的 "a.json"，而 "../x" 拼接后逃逸目录。
		candidate = filepath.Join(dir, path)
	}
	if withinDir(dir, candidate) {
		return candidate
	}
	// 逃逸回退：取路径基名放到执行目录下。
	fallback := filepath.Join(dir, filepath.Base(path))
	if !withinDir(dir, fallback) {
		// "." / ".." 等退化输入的 Base 仍是点段，拼接后依旧逃逸；直接返回执行目录本身。
		return dir
	}
	return fallback
}

// withinDir 判断 path 是否位于 dir 之内（含 dir 本身）。
// 逃逸判定必须按路径段匹配（rel == ".." 或以 "../" 开头）：
// HasPrefix(rel, "..") 会误杀 "..config" 这类合法的目录/文件名。
func withinDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// getTargetDir 获取与运行文件或工作目录相同的目标目录（与 geosite.dat 同一目录）
func getTargetDir() string {
	targetDir := ""
	if exe, err := os.Executable(); err == nil && exe != "" {
		targetDir = filepath.Dir(exe)
	} else if wd, err := os.Getwd(); err == nil && wd != "" {
		targetDir = wd
	}
	if targetDir == "" {
		targetDir = "."
	}

	// Android：原生库 libgoout.so 位于只读的 lib 目录里，
	// geosite.dat / result.json / 配置文件等运行时资产无法写入，
	// 因此统一改写到可写的缓存 / 文件目录，跨安装类型都能稳定工作。
	if runtime.GOOS == "android" {
		if writable := getWritableDir(); writable != "" {
			targetDir = writable
		}
		// log.Printf("[GoOut] targetDir=%s ", targetDir)
	}

	return targetDir
}

// TargetDir 对外暴露运行时资产所在的目标目录（与 geosite.dat / result/result.json 同目录）：
// Android 上为应用可写私有目录，桌面端为可执行文件所在目录。
// 自定义线路的优选结果保存（ui/cfscanner.go）用它构造绝对路径，
// 保证与 v5-result 核心读取 result.json 的目录一致。
func TargetDir() string {
	return getTargetDir()
}

// writeFileIfContentChanged 仅在目标文件内容与 content 不一致时才执行写入。
//
// 防闪存磨损策略（geosite.dat ~2MB，每次 Start/CheckConfig/SetupV2rayHome 都会调用）：
//  1. 先用 os.Stat 比较长度——长度不同必然内容不同，可直接写入，省去一次读盘；
//  2. 长度相同时读取现有文件，对两侧各计算 SHA-256 并比较哈希；
//  3. 哈希一致 → 跳过写入（零写盘 I/O）；不一致 → 正常 WriteFile 覆盖。
//
// 读操作不产生 NAND 擦除损耗，磨损只来自写入路径，因此该门控在内容未变时
// 把每次启动/校验的 ~2MB 覆写降为一次只读比对。文件不存在或读取失败时
// 一律走写入分支（自愈语义：损坏/缺失的资源会被重新落盘）。
func writeFileIfContentChanged(path string, content []byte) error {
	if info, err := os.Stat(path); err == nil && info.Size() == int64(len(content)) {
		if existing, readErr := os.ReadFile(path); readErr == nil {
			want := sha256.Sum256(content)
			got := sha256.Sum256(existing)
			if want == got {
				return nil
			}
		}
	}
	// 写入走原子临时文件+rename 路径（见 WriteFileAtomic），避免崩溃时截断 geosite.dat 等大资源。
	return WriteFileAtomic(path, content)
}

// WriteFileAtomic 以"同目录临时文件 + 原子 rename"方式将 content 写入 path：
// 写入中途崩溃/断电只会残留临时文件，目标文件保持原有完整内容，
// 避免直接 os.WriteFile 原地覆盖导致 JSON/配置截断。成功后目标文件权限为 0600。
//
// 权限说明：goout.json / config_save.json 可能包含 VLESS UUID、Trojan 密码等
// 敏感凭证，0644 会使同机其他用户可读；统一降为 0600（仅属主读写）。
func WriteFileAtomic(path string, content []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".goout-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := tmp.Write(content); err != nil {
		return fail(err)
	}
	// 先 Sync 再 Close，确保 rename 前内容已落盘，避免断电后暴露空文件。
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	// CreateTemp 默认即 0600；含凭证的配置文件必须仅属主可读写，
	// 不再放宽到 0644（避免同机其他用户读取 UUID/密码）。
	if err := tmp.Chmod(0600); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	return nil
}

// NormalizeInboundsProtocol 在 Android 平台把所有 inbounds 的 protocol 归一为 "socks"：
// TUN 路径下 tun2socks 对上游入站只说 SOCKS5（jni/tun2socks.go 把裸地址包装为 socks5://），
// 而内嵌模板的入站是 http——两者失配会导致 VPN 流量黑洞。归一化保证 Android 上无论
// 新装还是存量 goout.json 都与 SOCKS5 链路一致；非 Android 平台保持用户选择的协议不变。
// 解析失败/无 inbounds 时原样返回（自愈交给 v2ray 层与 UI 校验），不静默改写损坏配置。
func NormalizeInboundsProtocol(configBytes []byte) []byte {
	return normalizeInboundsProtocol(configBytes, isAndroidPlatform())
}

var isAndroidPlatform = func() bool { return runtime.GOOS == "android" }

func normalizeInboundsProtocol(configBytes []byte, android bool) []byte {
	if !android {
		return configBytes
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(configBytes, &raw); err != nil {
		return configBytes
	}
	inbounds, ok := raw["inbounds"].([]interface{})
	if !ok || len(inbounds) == 0 {
		return configBytes
	}
	changed := false
	for _, item := range inbounds {
		entry, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		proto, _ := entry["protocol"].(string)
		if strings.ToLower(strings.TrimSpace(proto)) != "socks" {
			entry["protocol"] = "socks"
			changed = true
		}
	}
	if !changed {
		return configBytes
	}
	out, err := json.MarshalIndent(raw, "", "    ")
	if err != nil {
		return configBytes
	}
	return out
}

// EnsureGeositeDat 确保 geosite.dat 在运行时写入且仅写入与运行文件同目录下，并设置 v2ray.location.asset 环境变量。
// 内容与磁盘一致时跳过写入（哈希比对，见 writeFileIfContentChanged），避免每次启动覆写 ~2MB。
func EnsureGeositeDat() {
	if len(embeddedGeosite) == 0 {
		return
	}

	targetDir := getTargetDir()

	if err := os.MkdirAll(targetDir, 0755); err == nil {
		p := filepath.Join(targetDir, "geosite.dat")
		_ = writeFileIfContentChanged(p, embeddedGeosite)
	}

	_ = os.Setenv("v2ray.location.asset", targetDir)
	_ = os.Setenv("V2RAY_LOCATION_ASSET", targetDir)
}

// EnsureResultJSON 确保 result.json 在运行时写入到与运行文件同目录下的 result/result.json 中
func EnsureResultJSON() {
	targetDir := getTargetDir()
	lineSelection := "移动线路"
	configPath := filepath.Join(targetDir, "goout.json")
	if content, err := os.ReadFile(configPath); err == nil {
		var raw map[string]interface{}
		if json.Unmarshal(content, &raw) == nil {
			if ls, ok := raw["line_selection"].(string); ok && ls != "" {
				lineSelection = ls
			}
		}
	}
	_ = SetLineSelectionAndWriteResult(lineSelection)
}

// cleanupResultDir 清理 result/ 目录中除顶层 result.json 以外的所有文件
// （递归所有层级）。由 SetLineSelectionAndWriteResult 在每次线路选择/启动时调用。
// v5-result 核心的 Configloads 用 filepath.WalkDir 递归遍历 result/ 目录、
// 把所有层级中文件名包含 "result" 的文件按 JSON 数组解析（result.csv、
// result.json.lock、result1.json、子目录中的 result* 都会命中），任何一个
// 解析失败都会让整个地址池加载中止并返回 nil（调用方忽略错误），导致
// result.json 也读不到；合法 JSON 的子目录文件则会混入额外地址。
// 删除这些文件以保证每次选择线路时只读入所选的 IP 源（唯一的顶层 result.json）：
//   - 联通/移动线路：result.json 随后由 SetLineSelectionAndWriteResult 用内嵌模板重写；
//   - 自定义线路：result.json 保留（cf-scanner 优选写入的 IP 池，模板不覆盖）。
//
// 历史遗留（如旧版扫描写入的 result/result.csv）也一并清理。
// 目录不存在/不可读时静默跳过；遍历出错（如权限）跳过该条目不中止。
// 只删除文件，不删除子目录本身（核心跳过目录，空目录无副作用）。
func cleanupResultDir() {
	resultDir := filepath.Join(getTargetDir(), "result")
	keep := filepath.Join(resultDir, "result.json")
	_ = filepath.WalkDir(resultDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// 遍历出错（目录不可读等）：跳过该条目，不中止整体清理。
			return nil
		}
		if d.IsDir() {
			return nil
		}
		// 顶层 result.json 是生效的 IP 源文件，保留；其余文件名包含 "result"
		// 的都会被核心收集解析（含子目录中的），一律删除——与核心的收集规则
		// 一致，用 contains 而非前缀匹配，避免漏掉 result.json.lock 这类变体。
		if path == keep || !strings.Contains(d.Name(), "result") {
			return nil
		}
		if rerr := os.Remove(path); rerr == nil {
			log.Printf("[ResultJSON] 已清理 result 目录文件: %s", path)
		}
		return nil
	})
}

// CustomLineSelection 是线路选择中「自定义线路」选项的标识值。
// 该线路的 result/result.json 由 cf-scanner 优选结果写入（见 ui/cfscanner.go），
// 不属于任何内嵌模板：SetLineSelectionAndWriteResult 对它跳过覆写，
// 避免重启/切换线路时把已优选的 IP 池冲掉。
const CustomLineSelection = "自定义线路"

func SetLineSelectionAndWriteResult(lineSelection string) error {
	// 每次线路选择/启动都先清理 result/ 目录中 result.json 以外的文件
	// （见 cleanupResultDir），保证 v5-result 核心只读入所选的 IP 源。
	// 放在自定义线路守卫之前：自定义线路虽不覆写 result.json，
	// 同样需要清理目录中的其他文件。
	cleanupResultDir()
	if lineSelection == CustomLineSelection {
		// 自定义线路：保留 cf-scanner 优选写入的 result/result.json，不用内嵌模板覆盖。
		return nil
	}
	targetDir := getTargetDir()
	resultDir := filepath.Join(targetDir, "result")
	if err := os.MkdirAll(resultDir, 0755); err != nil {
		return err
	}
	p := filepath.Join(resultDir, "result.json")
	var dataBytes []byte
	if lineSelection == "联通线路" {
		if len(embeddedCuResultJSON) > 0 {
			dataBytes = embeddedCuResultJSON
		} else {
			dataBytes = embeddedResultJSON
		}
	} else {
		dataBytes = embeddedResultJSON
	}
	// 输出保存路径（绝对路径）：Android 上 getTargetDir() 为应用可写私有目录，
	// 桌面端为可执行文件所在目录；内容未变化时 writeFileIfContentChanged
	// 会跳过实际写入（防闪存磨损），但落盘位置不变。
	log.Printf("[ResultJSON] 保存线路 %s 的 result.json: %s", lineSelection, p)
	return writeFileIfContentChanged(p, dataBytes)
}

type Config struct {
	V2RayConfigPath string   `json:"v2ray_config_path"`
	SocksPort       int      `json:"socks_port"`
	TunIP           string   `json:"tun_ip"`
	ServerAddress   string   `json:"server_address"`
	ServerPort      int      `json:"server_port"`
	Subscriptions   []string `json:"subscriptions"`
	RoutingBypass   []string `json:"routing_bypass"`
	LineSelection   string   `json:"line_selection"`
	ProxyApps       []string `json:"proxy_apps"`
	// LogEnabled 控制日志输出开关（主界面"静默运行"开关）。
	// true = 日志开启（默认，与历史行为一致）；false = 静默运行，
	// 从数据源头切断日志产生（文件写入、内存缓存、UI 推送全部短路）。
	// 持久化在 config_save.json 中，重启后保持用户选择。
	LogEnabled bool `json:"log_enabled"`
	// ThemeMode 控制界面主题："light"（默认明亮）或 "dark"（深暗）。
	// 用户在主面板切换后立即生效并持久化，重启后保持选择。
	ThemeMode string `json:"theme_mode"`
}

var (
	// writableDirOnce 保证可写目录解析（候选枚举 + MkdirAll + 写入探测文件）每进程仅执行一次并缓存：
	// Android 上 getTargetDir→getWritableDir 会经 ResolvePath/EnsureGeositeDat/DefaultConfig 等反复触发，
	// 此前每次调用都全量重算；目录在进程生命周期内不变，缓存后后续调用零开销。
	writableDirOnce sync.Once
	writableDir     string
)

// getWritableDir 返回本进程的可写目录（首次调用时解析并缓存）。
func getWritableDir() string {
	writableDirOnce.Do(func() {
		writableDir = resolveWritableDir()
	})
	return writableDir
}

// resolveWritableDir 按优先级枚举候选目录（UserCacheDir → UserHomeDir → TempDir），
// 返回第一个绝对定位、MkdirAll 成功且写入测试通过的目录；全部失败则回退
// TempDir/goout（尽力创建）。
func resolveWritableDir() string {
	candidates := []string{}

	if cache, err := os.UserCacheDir(); err == nil && cache != "" && filepath.IsAbs(cache) {
		if strings.HasPrefix(cache, "/data") {
			pkgDir := filepath.Dir(cache)
			if filepath.IsAbs(pkgDir) {
				candidates = append(candidates, filepath.Join(pkgDir, "files"))
			}
		}
		candidates = append(candidates, cache)
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" && filepath.IsAbs(home) {
		if strings.HasPrefix(home, "/data") {
			pkgDir := home
			if filepath.Base(home) == "cache" {
				pkgDir = filepath.Dir(home)
			}
			if filepath.IsAbs(pkgDir) {
				candidates = append(candidates, filepath.Join(pkgDir, "files"))
			}
		} else {
			candidates = append(candidates, filepath.Join(home, ".goout"))
		}
	}

	if tmp := os.TempDir(); tmp != "" && filepath.IsAbs(tmp) {
		candidates = append(candidates, filepath.Join(tmp, "goout"))
	}

	for _, dir := range candidates {
		if dir == "" || dir == "/" || !filepath.IsAbs(dir) {
			continue
		}
		if err := os.MkdirAll(dir, 0700); err == nil {
			testFile := filepath.Join(dir, ".write_test")
			if err := os.WriteFile(testFile, []byte("test"), 0600); err == nil {
				_ = os.Remove(testFile)
				return dir
			}
		}
	}

	fallback := filepath.Join(os.TempDir(), "goout")
	_ = os.MkdirAll(fallback, 0700)
	return fallback
}

// newDefaultConfig 返回内置默认值构成的 Config，不含任何文件系统操作，
// 因此在只读环境下也能安全调用。
func newDefaultConfig() *Config {
	return &Config{
		V2RayConfigPath: "goout.json",
		SocksPort:       10909,
		TunIP:           "10.0.0.2",
		ServerAddress:   "127.0.0.1",
		ServerPort:      10809,
		Subscriptions:   []string{},
		RoutingBypass:   []string{"10.0.0.0/8", "192.168.0.0/16"},
		LineSelection:   "移动线路",
		ProxyApps:       []string{},
		LogEnabled:      true, // 默认开启日志，与历史行为一致
	}
}

// DefaultConfig 返回内置默认值构成的 Config，并在默认配置文件缺失时将其写入磁盘。
// 该函数会进行文件系统访问（Stat + 必要时 WriteFile），仅应在确实需要
// 创建/兜底默认配置时调用；仅需要默认值的场景请使用 newDefaultConfig()。
func DefaultConfig() (*Config, error) {
	configDir := getTargetDir()
	configPath := filepath.Join(configDir, "goout.json")

	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		if err := WriteFileAtomic(configPath, defaultConfigFile); err != nil {
			return nil, fmt.Errorf("failed to write default config %s: %w", configPath, err)
		}
	}

	return newDefaultConfig(), nil
}

// ErrConfigNotFound 是 LoadConfig 的哨兵错误：表示配置文件不存在。
// 此时 LoadConfig 仍会返回可用的默认配置（回退语义），调用方应使用
// errors.Is(err, ErrConfigNotFound) 区分"文件不存在（正常回退）"与
// "文件损坏/权限错误（真异常）"。
var ErrConfigNotFound = errors.New("config file not found")

// LoadConfig 加载指定路径的配置文件。
//
// 回退语义（保留原设计）：
//   - 文件不存在：返回 (默认配置, ErrConfigNotFound)，调用方可用 errors.Is 识别；
//     不再内部调用 DefaultConfig()，避免 Stat/WriteFile 的重复 I/O 副作用。
//   - 文件存在但解析失败：返回 (默认配置, 解析错误)，调用方可据此提示用户。
//   - 文件存在且解析成功：返回 (解析后的配置, nil)。
func LoadConfig(path string) (*Config, error) {
	path = ResolvePath(path)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// 文件不存在：返回纯内存默认配置 + 哨兵错误，无 I/O 副作用。
			return newDefaultConfig(), fmt.Errorf("%w: %s", ErrConfigNotFound, path)
		}
		// 其他读取错误（权限等）：同样回退默认配置，但错误可被调用方区分。
		return newDefaultConfig(), fmt.Errorf("failed to read config %s: %w", path, err)
	}
	// 文件存在且读取成功：直接解析。
	cfg := newDefaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return cfg, fmt.Errorf("failed to parse config %s: %w", path, err)
	}
	// 只读取执行目录下的文件：规范化 V2RayConfigPath
	cfg.V2RayConfigPath = ResolvePath(cfg.V2RayConfigPath)
	return cfg, nil
}

func SaveConfig(path string, cfg *Config) error {
	path = ResolvePath(path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data)
}

// BackupConfigFile 将 path 的当前磁盘内容复制为 backupPath（覆盖旧备份）。
// 用于配置损坏/不可解析时保留原始字节：回退默认配置后若直接 SaveConfig
// 会覆盖用户原文件，先备份则主题/日志/TUN 等偏好仍可找回。
// 两个路径都经 ResolvePath 归一到执行目录；源文件不可读时返回错误由调用方提示。
func BackupConfigFile(path, backupPath string) error {
	src, err := os.ReadFile(ResolvePath(path))
	if err != nil {
		return fmt.Errorf("read config for backup %s: %w", path, err)
	}
	return WriteFileAtomic(ResolvePath(backupPath), src)
}

func GetDefaultConfigBytes() []byte {
	return defaultConfigFile
}

func MergeConfigTemplate(baseBytes, userBytes []byte) ([]byte, error) {
	var base, user map[string]interface{}
	if err := json.Unmarshal(baseBytes, &base); err != nil {
		return userBytes, err
	}
	if err := json.Unmarshal(userBytes, &user); err != nil {
		return baseBytes, err
	}

	mergeMap(base, user)

	return json.MarshalIndent(base, "", "    ")
}

// ============================================================================
// goout.json 模板合并模型（MergeConfigTemplate）
//
// 匹配规则：
//   - 条目仅按 tag 精确匹配（map[tag] 哈希查找），绝不退化为按下标位置配对——
//     任一侧列表发生增删时，按位置匹配会静默错配 protocol/port 等字段。
//   - tag 未命中模板的用户条目原样透传，不做任何静默合并。
// ============================================================================

// entryPatch 描述单条配置中允许被用户修改的字段集合，由强类型结构体实现。
// 各字段零值（nil 指针 / nil map，含 JSON null）表示"用户未提供该字段"，
// 此时保留 base 模板值——不允许用 null 清空必需字段。
type entryPatch interface {
	// fields 仅返回用户实际提供的可修改字段，用于覆盖写入合并条目。
	fields() map[string]interface{}
}

// inboundPatch 定义 inbound 条目允许被用户修改的全部字段（强类型）。
type inboundPatch struct {
	Tag      *string `json:"tag"`
	Port     *int    `json:"port"`
	Listen   *string `json:"listen"`
	Protocol *string `json:"protocol"`
}

func (p inboundPatch) fields() map[string]interface{} {
	out := make(map[string]interface{}, 4)
	if p.Tag != nil {
		out["tag"] = *p.Tag
	}
	if p.Port != nil {
		out["port"] = *p.Port
	}
	if p.Listen != nil {
		out["listen"] = *p.Listen
	}
	if p.Protocol != nil {
		out["protocol"] = *p.Protocol
	}
	return out
}

// outboundPatch 定义 outbound 条目允许被用户修改的全部字段（强类型）。
type outboundPatch struct {
	Tag            *string                `json:"tag"`
	Protocol       *string                `json:"protocol"`
	Settings       map[string]interface{} `json:"settings"`
	StreamSettings map[string]interface{} `json:"streamSettings"`
	Mux            map[string]interface{} `json:"mux"`
}

func (p outboundPatch) fields() map[string]interface{} {
	out := make(map[string]interface{}, 5)
	if p.Tag != nil {
		out["tag"] = *p.Tag
	}
	if p.Protocol != nil {
		out["protocol"] = *p.Protocol
	}
	if p.Settings != nil {
		out["settings"] = p.Settings
	}
	if p.StreamSettings != nil {
		out["streamSettings"] = p.StreamSettings
	}
	if p.Mux != nil {
		out["mux"] = p.Mux
	}
	return out
}

// mergeTaggedEntries 以 tag（map[tag]）精确匹配，将 userList 合并到 baseList 条目的副本上，
// 返回合并后的列表；结果长度由用户条目数决定，与历史行为一致。
// T 为该类条目的强类型补丁结构：base 模板的其余字段原样保留，
// 仅以 T 中用户实际提供的字段覆盖对应模板值。
func mergeTaggedEntries[T entryPatch](baseList, userList []interface{}) []interface{} {
	// 建立 tag → 模板条目哈希表。非对象条目与无 tag 条目不参与匹配；
	// tag 重复时保留首条，与旧线性扫描的 break 语义一致。
	baseByTag := make(map[string]map[string]interface{}, len(baseList))
	for _, item := range baseList {
		entry, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		tag, _ := entry["tag"].(string)
		if tag == "" {
			continue
		}
		if _, exists := baseByTag[tag]; !exists {
			baseByTag[tag] = entry
		}
	}

	merged := make([]interface{}, len(userList))
	for i, item := range userList {
		userEntry, ok := item.(map[string]interface{})
		if !ok {
			// 非对象条目原样透传。
			merged[i] = item
			continue
		}
		tag, _ := userEntry["tag"].(string)
		baseEntry, matched := baseByTag[tag] // tag=="" 时不会命中空键，自然落入下方透传分支
		if !matched {
			// 无同 tag 的模板条目：用户条目原样透传。绝不按数组下标兜底配对——
			// 列表增删会让位置匹配导致 protocol/port 等字段错位。
			merged[i] = item
			continue
		}
		// 上游已将用户配置解码为泛型 map，此处经序列化往返投影到强类型补丁结构；
		// 可修改字段类型不合法（例如 port 写成字符串）时整条透传，不把畸形值静默合入模板。
		raw, err := json.Marshal(userEntry)
		if err != nil {
			merged[i] = item
			continue
		}
		var patch T
		if err := json.Unmarshal(raw, &patch); err != nil {
			merged[i] = item
			continue
		}
		newEntry := make(map[string]interface{}, len(baseEntry))
		for k, v := range baseEntry {
			newEntry[k] = v
		}
		for k, v := range patch.fields() {
			newEntry[k] = v
		}
		merged[i] = newEntry
	}
	return merged
}

// mergeMap 将用户配置的可修改字段应用到基础模板：
// inbounds（tag/port/listen/protocol）、outbounds（tag/protocol/settings/streamSettings/mux）；
// 其余顶层字段直接以用户值覆盖。
func mergeMap(base, user map[string]interface{}) {
	if userInbounds, ok := user["inbounds"].([]interface{}); ok {
		if baseInbounds, ok := base["inbounds"].([]interface{}); ok {
			base["inbounds"] = mergeTaggedEntries[inboundPatch](baseInbounds, userInbounds)
		} else {
			base["inbounds"] = user["inbounds"]
		}
	}

	if userOutbounds, ok := user["outbounds"].([]interface{}); ok {
		if baseOutbounds, ok := base["outbounds"].([]interface{}); ok {
			base["outbounds"] = mergeTaggedEntries[outboundPatch](baseOutbounds, userOutbounds)
		} else {
			base["outbounds"] = user["outbounds"]
		}
	}

	for k, v := range user {
		if k != "inbounds" && k != "outbounds" {
			base[k] = v
		}
	}
}
