// service/vpn_darwin.go
//go:build darwin

package service

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// numPrefixRe 剥离 networksetup -listallnetworkservices 输出每行开头的数字序号前缀（如 "1. "、"2. "）。
var numPrefixRe = regexp.MustCompile(`^\d+\.\s+`)

func runCommand(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	return cmd.CombinedOutput()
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

// SetExcludedApps 在 macOS 上为 no-op（按 APP 排除仅 Android 支持）。
func SetExcludedApps(packageNames []string) error {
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

	for _, svc := range services {
		// 复位对侧代理类型 state：切换 inbound 协议（SOCKS↔HTTP）时避免旧代理残留导致流量走错通道。
		if isHttp {
			// 当前用 HTTP：确保 SOCKS firewall proxy 关闭。
			if err := exec.Command("networksetup", "-setsocksfirewallproxystate", svc, "off").Run(); err != nil {
				v.emitLog("[macOS-SystemProxy] Failed to turn off socks proxy on %s: %v", svc, err)
			}
		} else {
			// 当前用 SOCKS：确保 Web / SecureWeb 代理关闭。
			if err := exec.Command("networksetup", "-setwebproxystate", svc, "off").Run(); err != nil {
				v.emitLog("[macOS-SystemProxy] Failed to turn off web proxy on %s: %v", svc, err)
			}
			if err := exec.Command("networksetup", "-setsecurewebproxystate", svc, "off").Run(); err != nil {
				v.emitLog("[macOS-SystemProxy] Failed to turn off secure web proxy on %s: %v", svc, err)
			}
		}

		// 复位 FTP 代理 state：用户此前手动配置的 FTP proxy 与 inbound 协议无关，
		// 若不在此复位，切换 HTTP/SOCKS 时会残留导致 FTP 流量走错通道。
		if err := exec.Command("networksetup", "-setftpproxystate", svc, "off").Run(); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to turn off ftp proxy on %s: %v", svc, err)
		}

		var proxyErr error
		if isHttp {
			if err := exec.Command("networksetup", "-setwebproxy", svc, host, port).Run(); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set web proxy on %s: %v", svc, err)
			} else if err := exec.Command("networksetup", "-setwebproxystate", svc, "on").Run(); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set web proxy state on for %s: %v", svc, err)
			} else if err := exec.Command("networksetup", "-setsecurewebproxy", svc, host, port).Run(); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set secure web proxy on %s: %v", svc, err)
			} else if err := exec.Command("networksetup", "-setsecurewebproxystate", svc, "on").Run(); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set secure web proxy state on for %s: %v", svc, err)
			} else {
				v.emitLog("[macOS-SystemProxy] Configured Web/SecureWeb proxy on %s -> %s:%s", svc, host, port)
			}
		} else {
			if err := exec.Command("networksetup", "-setsocksfirewallproxy", svc, host, port).Run(); err != nil {
				proxyErr = err
				v.emitLog("[macOS-SystemProxy] Failed to set socks firewall proxy on %s: %v", svc, err)
			} else if err := exec.Command("networksetup", "-setsocksfirewallproxystate", svc, "on").Run(); err != nil {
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
		if err := exec.Command("networksetup", bypassArgs...).Run(); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to set proxy bypass domains on %s: %v", svc, err)
		} else {
			v.emitLog("[macOS-SystemProxy] Configured proxy bypass domains on %s", svc)
		}
	}

	if len(services) > 0 && successCount == 0 && lastErr != nil {
		v.emitLog("[macOS-SystemProxy] Failed to configure system proxy on any network service: %v", lastErr)
		return fmt.Errorf("failed to configure macOS system proxy: %w", lastErr)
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
	for _, svc := range services {
		if err := exec.Command("networksetup", "-setwebproxystate", svc, "off").Run(); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable web proxy on %s: %v", svc, err)
		}
		if err := exec.Command("networksetup", "-setsecurewebproxystate", svc, "off").Run(); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable secure web proxy on %s: %v", svc, err)
		}
		if err := exec.Command("networksetup", "-setsocksfirewallproxystate", svc, "off").Run(); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable socks firewall proxy on %s: %v", svc, err)
		}
		if err := exec.Command("networksetup", "-setftpproxystate", svc, "off").Run(); err != nil {
			v.emitLog("[macOS-SystemProxy] Failed to disable ftp proxy on %s: %v", svc, err)
		}
	}

	v.active = false
	v.notifyStateChange()
	v.emitLog("[macOS-SystemProxy] macOS System Proxy disabled successfully.")
	return nil
}
