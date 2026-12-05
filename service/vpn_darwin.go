// service/vpn_darwin.go
//go:build darwin

package service

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// numPrefixRe 剥离 networksetup -listallnetworkservices 输出每行开头的数字序号前缀（如 "1. "、"2. "）。
var numPrefixRe = regexp.MustCompile(`^\d+\.\s+`)

// darwinCmdTimeout 限制单次 networksetup 调用的时长，避免命令挂起时
// StartVPN/StopVPN 持有 v.mu 无限阻塞导致 UI 按钮永久禁用。
const darwinCmdTimeout = 15 * time.Second

// runCommand 执行外部命令并返回合并输出，带超时保护。
func runCommand(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), darwinCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}

// runCommandRun 执行外部命令（不捕获输出），带超时保护。
func runCommandRun(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), darwinCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.Run()
}

// getActiveNetworkServices returns a list of network services on macOS
func getActiveNetworkServices() []string {
	out, err := runCommand("networksetup", "-listallnetworkservices")
	if err != nil {
		return []string{"Wi-Fi", "Ethernet"}
	}
	lines := strings.Split(string(out), "\n")
	var services []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		// networksetup 输出带数字序号前缀（如 "1. Wi-Fi"），需剥离后再解析。
		line = numPrefixRe.ReplaceAllString(line, "")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "An asterisk") || strings.HasPrefix(line, "*") {
			continue
		}
		services = append(services, line)
	}
	if len(services) == 0 {
		services = []string{"Wi-Fi", "Ethernet"}
	}
	return services
}

// CheckVPNPermission 在 macOS 上恒返回 true（系统代理无需额外授权）。
func CheckVPNPermission() bool {
	return true
}

// SetProxyApps 在 macOS 上为 no-op（按 APP 代理仅 Android 支持）。
func SetProxyApps(packageNames []string) error {
	return nil
}

// InstalledApp 表示一个已安装的应用（非 Android 平台为空类型）。
type InstalledApp struct {
	Name    string `json:"name"`
	Package string `json:"package"`
	System  bool   `json:"system"`
}

// GetInstalledApps 在 macOS 上返回空列表。
func GetInstalledApps() ([]InstalledApp, error) {
	return []InstalledApp{}, nil
}

// GetProxyAppsJson 在 macOS 上返回空 JSON 数组（按 APP 代理仅 Android 支持）。
func GetProxyAppsJson() (string, error) {
	return "[]", nil
}

// OpenAppClassification 在 macOS 上为 no-op（按 APP 代理设置界面仅 Android 支持）。
func OpenAppClassification() error {
	return nil
}

// parseProxyState 解析 networksetup -getwebproxy 等命令输出中的
// "Enabled: Yes/No"、"Server: ..."、"Port: ..." 行。
func parseProxyState(out string) (enabled bool, host, port string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "enabled:"):
			enabled = strings.EqualFold(strings.TrimSpace(line[len("enabled:"):]), "yes")
		case strings.HasPrefix(lower, "server:"):
			host = strings.TrimSpace(line[len("server:"):])
		case strings.HasPrefix(lower, "port:"):
			port = strings.TrimSpace(line[len("port:"):])
		}
	}
	return
}

// backupServiceProxy 备份单个网络服务的 Web/SecureWeb/SOCKS/FTP 代理状态。
// 备份失败不阻断启动流程，仅记录日志（恢复时对应项会被跳过）。
func (v *VPNServiceManager) backupServiceProxy(svc string) darwinProxyBackup {
	b := darwinProxyBackup{service: svc}

	if out, err := runCommand("networksetup", "-getwebproxy", svc); err == nil {
		enabled, host, port := parseProxyState(string(out))
		b.webEnabled, b.webHost, b.webPort = &enabled, &host, &port
	} else {
		v.emitLog("[macOS-SystemProxy] Failed to backup web proxy on %s: %v", svc, err)
	}

	if out, err := runCommand("networksetup", "-getsecurewebproxy", svc); err == nil {
		enabled, host, port := parseProxyState(string(out))
		b.secureWebEnabled, b.secureWebHost, b.secureWebPort = &enabled, &host, &port
	} else {
		v.emitLog("[macOS-SystemProxy] Failed to backup secure web proxy on %s: %v", svc, err)
	}

	if out, err := runCommand("networksetup", "-getsocksfirewallproxy", svc); err == nil {
		enabled, host, port := parseProxyState(string(out))
		b.socksEnabled, b.socksHost, b.socksPort = &enabled, &host, &port
	} else {
		v.emitLog("[macOS-SystemProxy] Failed to backup socks proxy on %s: %v", svc, err)
	}

	if out, err := runCommand("networksetup", "-getftpproxy", svc); err == nil {
		enabled, host, port := parseProxyState(string(out))
		b.ftpEnabled, b.ftpHost, b.ftpPort = &enabled, &host, &port
	} else {
		v.emitLog("[macOS-SystemProxy] Failed to backup ftp proxy on %s: %v", svc, err)
	}

	return b
}

// restoreServiceProxy 将单个网络服务的代理状态恢复为备份值。
func (v *VPNServiceManager) restoreServiceProxy(b darwinProxyBackup) error {
	var lastErr error
	fail := func(op string, err error) {
		if err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to restore %s proxy on %s: %v", op, b.service, err)
			if lastErr == nil {
				lastErr = err
			}
		}
	}

	if b.webEnabled != nil {
		if *b.webEnabled {
			fail("web", runCommandRun("networksetup", "-setwebproxy", b.service, *b.webHost, *b.webPort))
		}
		fail("web state", runCommandRun("networksetup", "-setwebproxystate", b.service, boolToOnOff(*b.webEnabled)))
	}
	if b.secureWebEnabled != nil {
		if *b.secureWebEnabled {
			fail("secure web", runCommandRun("networksetup", "-setsecurewebproxy", b.service, *b.secureWebHost, *b.secureWebPort))
		}
		fail("secure web state", runCommandRun("networksetup", "-setsecurewebproxystate", b.service, boolToOnOff(*b.secureWebEnabled)))
	}
	if b.socksEnabled != nil {
		if *b.socksEnabled {
			fail("socks", runCommandRun("networksetup", "-setsocksfirewallproxy", b.service, *b.socksHost, *b.socksPort))
		}
		fail("socks state", runCommandRun("networksetup", "-setsocksfirewallproxystate", b.service, boolToOnOff(*b.socksEnabled)))
	}
	if b.ftpEnabled != nil {
		if *b.ftpEnabled {
			fail("ftp", runCommandRun("networksetup", "-setftpproxy", b.service, *b.ftpHost, *b.ftpPort))
		}
		fail("ftp state", runCommandRun("networksetup", "-setftpproxystate", b.service, boolToOnOff(*b.ftpEnabled)))
	}
	return lastErr
}

func boolToOnOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// StartVPN enables macOS System Proxy pointing to the local proxy address (mirroring Windows System Proxy implementation).
func (v *VPNServiceManager) StartVPN(socksAddr string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.active {
		return nil
	}

	v.emitLog("[macOS-SystemProxy] Enabling macOS System Proxy: %s", socksAddr)

	isHttp, host, port := CheckHttpInbound(socksAddr)

	services := getActiveNetworkServices()
	successCount := 0
	var lastErr error

	// 若上次 StopVPN 因失败未清理备份，先尝试恢复旧备份，避免备份累积。
	if len(v.proxyBackups) > 0 {
		v.emitLog("[macOS-SystemProxy] WARNING: stale proxy backups from previous run; attempting restore first")
		for _, backup := range v.proxyBackups {
			if err := v.restoreServiceProxy(backup); err != nil {
				v.emitLog("[macOS-SystemProxy] Failed to restore stale backup on %s: %v", backup.service, err)
			}
		}
		v.proxyBackups = nil
	}

	for _, svc := range services {
		// 备份该服务原有代理配置，StopVPN 时恢复，避免清除用户手动配置的代理。
		backup := v.backupServiceProxy(svc)
		v.proxyBackups = append(v.proxyBackups, backup)

		// 复位对侧代理类型 state：切换 inbound 协议（SOCKS↔HTTP）时避免旧代理残留导致流量走错通道。
		if isHttp {
			// 当前用 HTTP：确保 SOCKS firewall proxy 关闭。
			if err := runCommandRun("networksetup", "-setsocksfirewallproxystate", svc, "off"); err != nil {
				v.emitLog("[macOS-SystemProxy] Failed to turn off socks proxy on %s: %v", svc, err)
			}
		} else {
			// 当前用 SOCKS：确保 Web / SecureWeb 代理关闭。
			if err := runCommandRun("networksetup", "-setwebproxystate", svc, "off"); err != nil {
				v.emitLog("[macOS-SystemProxy] Failed to turn off web proxy on %s: %v", svc, err)
			}
			if err := runCommandRun("networksetup", "-setsecurewebproxystate", svc, "off"); err != nil {
				v.emitLog("[macOS-SystemProxy] Failed to turn off secure web proxy on %s: %v", svc, err)
			}
		}

		// 复位 FTP 代理 state：用户此前手动配置的 FTP proxy 与 inbound 协议无关，
		// 若不在此复位，切换 HTTP/SOCKS 时会残留导致 FTP 流量走错通道。
		if err := runCommandRun("networksetup", "-setftpproxystate", svc, "off"); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to turn off ftp proxy on %s: %v", svc, err)
		}

		var proxyErr error
		if isHttp {
			if err := runCommandRun("networksetup", "-setwebproxy", svc, host, port); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set web proxy on %s: %v", svc, err)
			} else if err := runCommandRun("networksetup", "-setwebproxystate", svc, "on"); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set web proxy state on for %s: %v", svc, err)
			} else if err := runCommandRun("networksetup", "-setsecurewebproxy", svc, host, port); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set secure web proxy on %s: %v", svc, err)
			} else if err := runCommandRun("networksetup", "-setsecurewebproxystate", svc, "on"); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set secure web proxy state on for %s: %v", svc, err)
			} else {
				v.emitLog("[macOS-SystemProxy] Configured Web/SecureWeb proxy on %s -> %s:%s", svc, host, port)
			}
		} else {
			if err := runCommandRun("networksetup", "-setsocksfirewallproxy", svc, host, port); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set socks firewall proxy on %s: %v", svc, err)
			} else if err := runCommandRun("networksetup", "-setsocksfirewallproxystate", svc, "on"); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set socks firewall proxy state on for %s: %v", svc, err)
			} else {
				v.emitLog("[macOS-SystemProxy] Configured SOCKS firewall proxy on %s -> %s:%s", svc, host, port)
			}
		}

		if proxyErr != nil {
			lastErr = proxyErr
		} else {
			successCount++
		}

		// Set proxy bypass domains (mirroring Windows ProxyOverride: localhost, 127.*, 10.*, 172.16.*, 192.168.*, *.local)
		bypassArgs := append([]string{"-setproxybypassdomains", svc}, "127.*", "localhost", "10.*", "172.16.*", "192.168.*", "*.local")
		if err := runCommandRun("networksetup", bypassArgs...); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to set proxy bypass domains on %s: %v", svc, err)
		} else {
			v.emitLog("[macOS-SystemProxy] Configured proxy bypass domains on %s", svc)
		}
	}

	if len(services) > 0 && successCount == 0 && lastErr != nil {
		v.emitLog("[macOS-SystemProxy] Failed to configure system proxy on any network service: %v", lastErr)
		return fmt.Errorf("failed to configure macOS system proxy: %w", lastErr)
	}
	if successCount < len(services) {
		// 部分网络服务配置失败：仍标记 active（已成功的接口可用），
		// 但明确告警，避免用户误以为全部接口都已走代理。
		v.emitLog("[macOS-SystemProxy] WARNING: proxy configured on %d/%d network services; some interfaces may bypass the proxy: %v",
			successCount, len(services), lastErr)
	}

	v.socksHost = socksAddr
	v.active = true
	v.notifyStateChange()
	v.emitLog("[macOS-SystemProxy] macOS System Proxy enabled successfully.")
	return nil
}

// StopVPN disables macOS System Proxy and restores direct connection.
func (v *VPNServiceManager) StopVPN() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if !v.active {
		return nil
	}

	v.emitLog("[macOS-SystemProxy] Disabling macOS System Proxy...")

	services := getActiveNetworkServices()
	failCount := 0
	var lastErr error

	for _, svc := range services {
		if err := runCommandRun("networksetup", "-setwebproxystate", svc, "off"); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable web proxy on %s: %v", svc, err)
			failCount++
			lastErr = err
		}
		if err := runCommandRun("networksetup", "-setsecurewebproxystate", svc, "off"); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable secure web proxy on %s: %v", svc, err)
			failCount++
			lastErr = err
		}
		if err := runCommandRun("networksetup", "-setsocksfirewallproxystate", svc, "off"); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable socks firewall proxy on %s: %v", svc, err)
			failCount++
			lastErr = err
		}
		if err := runCommandRun("networksetup", "-setftpproxystate", svc, "off"); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable ftp proxy on %s: %v", svc, err)
			failCount++
			lastErr = err
		}
	}

	// 恢复用户原有代理配置（GoOut 启动前的备份），避免清除用户手动设置的代理。
	for _, backup := range v.proxyBackups {
		if err := v.restoreServiceProxy(backup); err != nil {
			failCount++
			lastErr = err
		}
	}
	v.proxyBackups = nil

	// 全部关闭操作都失败时返回错误，避免 UI 显示"已停止"但系统代理仍指向
	// 已关闭的 v2ray 端口，导致全部流量黑洞。
	if failCount > 0 && len(services) > 0 && failCount >= len(services)*4 {
		v.emitLog("[macOS-SystemProxy] ERROR: failed to disable system proxy on all services: %v", lastErr)
		return fmt.Errorf("failed to disable macOS system proxy: %w", lastErr)
	}

	v.active = false
	v.notifyStateChange()
	v.emitLog("[macOS-SystemProxy] macOS System Proxy disabled successfully.")
	return nil
}
