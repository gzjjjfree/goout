// data/config.go
package data

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// ResolvePath 将任意路径解析为执行目录下的文件路径（只读取执行目录下的文件）
func ResolvePath(path string) string {
	dir := getTargetDir()
	if path == "" {
		return filepath.Join(dir, "goout.json")
	}
	if filepath.IsAbs(path) {
		// 仅允许执行目录下的文件；否则回退到执行目录下的同名文件
		rel, err := filepath.Rel(dir, path)
		if err == nil && !strings.HasPrefix(rel, "..") {
			return path
		}
		return filepath.Join(dir, filepath.Base(path))
	}
	return filepath.Join(dir, path)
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

// EnsureGeositeDat 确保 geosite.dat 在运行时写入且仅写入与运行文件同目录下，并设置 v2ray.location.asset 环境变量
func EnsureGeositeDat() {
	if len(embeddedGeosite) == 0 {
		return
	}

	targetDir := getTargetDir()

	if err := os.MkdirAll(targetDir, 0755); err == nil {
		p := filepath.Join(targetDir, "geosite.dat")
		_ = os.WriteFile(p, embeddedGeosite, 0644)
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

func SetLineSelectionAndWriteResult(lineSelection string) error {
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
	return os.WriteFile(p, dataBytes, 0644)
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

func getWritableDir(subPath ...string) string {
	candidates := []string{}

	if cache, err := os.UserCacheDir(); err == nil && cache != "" && filepath.IsAbs(cache) {
		if strings.HasPrefix(cache, "/data") {
			pkgDir := filepath.Dir(cache)
			if filepath.IsAbs(pkgDir) {
				candidates = append(candidates, filepath.Join(append([]string{pkgDir, "files"}, subPath...)...))
			}
		}
		candidates = append(candidates, filepath.Join(append([]string{cache}, subPath...)...))
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" && filepath.IsAbs(home) {
		if strings.HasPrefix(home, "/data") {
			pkgDir := home
			if filepath.Base(home) == "cache" {
				pkgDir = filepath.Dir(home)
			}
			if filepath.IsAbs(pkgDir) {
				candidates = append(candidates, filepath.Join(append([]string{pkgDir, "files"}, subPath...)...))
			}
		} else {
			candidates = append(candidates, filepath.Join(append([]string{home, ".goout"}, subPath...)...))
		}
	}

	if tmp := os.TempDir(); tmp != "" && filepath.IsAbs(tmp) {
		candidates = append(candidates, filepath.Join(append([]string{tmp, "goout"}, subPath...)...))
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

	fallback := filepath.Join(append([]string{os.TempDir(), "goout"}, subPath...)...)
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
		if err := os.WriteFile(configPath, defaultConfigFile, 0644); err != nil {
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
	return os.WriteFile(path, data, 0644)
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

func mergeMap(base, user map[string]interface{}) {
	if userInbounds, ok := user["inbounds"].([]interface{}); ok {
		if baseInbounds, ok := base["inbounds"].([]interface{}); ok {
			mergedInbounds := make([]interface{}, len(userInbounds))
			for i, uItem := range userInbounds {
				uMap, ok := uItem.(map[string]interface{})
				if !ok {
					mergedInbounds[i] = uItem
					continue
				}
				tag, _ := uMap["tag"].(string)
				var matchedBaseMap map[string]interface{}
				for _, bItem := range baseInbounds {
					if bMap, ok := bItem.(map[string]interface{}); ok {
						if bTag, _ := bMap["tag"].(string); bTag == tag && tag != "" {
							matchedBaseMap = bMap
							break
						}
					}
				}
				if matchedBaseMap == nil && i < len(baseInbounds) {
					if bMap, ok := baseInbounds[i].(map[string]interface{}); ok {
						matchedBaseMap = bMap
					}
				}

				if matchedBaseMap != nil {
					newItem := make(map[string]interface{})
					for k, v := range matchedBaseMap {
						newItem[k] = v
					}
					// Only update modifiable fields: tag, port, listen, protocol
					if t, exists := uMap["tag"]; exists {
						newItem["tag"] = t
					}
					if p, exists := uMap["port"]; exists {
						newItem["port"] = p
					}
					if l, exists := uMap["listen"]; exists {
						newItem["listen"] = l
					}
					if pr, exists := uMap["protocol"]; exists {
						newItem["protocol"] = pr
					}
					mergedInbounds[i] = newItem
				} else {
					mergedInbounds[i] = uItem
				}
			}
			base["inbounds"] = mergedInbounds
		} else {
			base["inbounds"] = user["inbounds"]
		}
	}

	if userOutbounds, ok := user["outbounds"].([]interface{}); ok {
		if baseOutbounds, ok := base["outbounds"].([]interface{}); ok {
			mergedOutbounds := make([]interface{}, len(userOutbounds))
			for i, uItem := range userOutbounds {
				uMap, ok := uItem.(map[string]interface{})
				if !ok {
					mergedOutbounds[i] = uItem
					continue
				}
				tag, _ := uMap["tag"].(string)
				var matchedBaseMap map[string]interface{}
				for _, bItem := range baseOutbounds {
					if bMap, ok := bItem.(map[string]interface{}); ok {
						if bTag, _ := bMap["tag"].(string); bTag == tag && tag != "" {
							matchedBaseMap = bMap
							break
						}
					}
				}
				if matchedBaseMap == nil && i < len(baseOutbounds) {
					if bMap, ok := baseOutbounds[i].(map[string]interface{}); ok {
						matchedBaseMap = bMap
					}
				}

				if matchedBaseMap != nil {
					newItem := make(map[string]interface{})
					for k, v := range matchedBaseMap {
						newItem[k] = v
					}
					if t, exists := uMap["tag"]; exists {
						newItem["tag"] = t
					}
					if pr, exists := uMap["protocol"]; exists {
						newItem["protocol"] = pr
					}
					if us, exists := uMap["settings"]; exists {
						newItem["settings"] = us
					}
					if ust, exists := uMap["streamSettings"]; exists {
						newItem["streamSettings"] = ust
					}
					if mux, exists := uMap["mux"]; exists {
						newItem["mux"] = mux
					}
					mergedOutbounds[i] = newItem
				} else {
					mergedOutbounds[i] = uItem
				}
			}
			base["outbounds"] = mergedOutbounds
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
