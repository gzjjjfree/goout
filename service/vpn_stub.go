// service/vpn_stub.go
//go:build !windows && !android && !darwin

package service

import (
	"fmt"

	"github.com/gzjjjfree/goout/jni"
)

// platformState 是 VPNServiceManager 内嵌的平台专属状态（stub 构建：linux 及其他非
// Windows/Android/darwin 平台）：无平台专属字段，TUN 模拟直接走 jni stub。
type platformState struct{}

// StartVPN initiates cross-platform TUN simulation/stub for non-Windows/non-Android OS.
// Linux 分支明确为 stub：无真实 TUN fd 来源，StartTun2Socks 会返回 stub 错误。
func (v *VPNServiceManager) StartVPN(socksAddr string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.active {
		return nil
	}

	v.emitLog("[Stub-VPN] Starting cross-platform TUN simulation: IP=%s, Gateway=%s, SOCKS=%s", v.tunIP, v.gateway, socksAddr)
	if err := jni.StartTun2Socks(-1, v.tunIP, v.gateway, socksAddr); err != nil {
		v.emitLog("[Stub-VPN] Failed to start tun2socks: %v", err)
		return fmt.Errorf("start tun2socks: %w", err)
	}

	v.active = true
	v.notifyStateChange()
	return nil
}

// CheckVPNPermission 在非 Android 平台恒返回 true（系统 VPN 权限始终可用）。
func CheckVPNPermission() bool {
	return true
}

// SetProxyApps 在非 Android 平台为 no-op（按 APP 代理仅 Android 支持）。
func SetProxyApps(packageNames []string) error {
	return nil
}

// GetInstalledApps 在非 Android 平台返回空列表。
func GetInstalledApps() ([]InstalledApp, error) {
	return []InstalledApp{}, nil
}

// GetProxyAppsJson 在非 Android 平台返回空 JSON 数组（按 APP 代理仅 Android 支持）。
func GetProxyAppsJson() (string, error) {
	return "[]", nil
}

// OpenAppClassification 在非 Android 平台为 no-op（按 APP 代理设置界面仅 Android 支持）。
func OpenAppClassification() error {
	return nil
}

// StopVPN stops cross-platform TUN simulation.
func (v *VPNServiceManager) StopVPN() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if !v.active {
		return nil
	}

	v.emitLog("[Stub-VPN] Stopping cross-platform TUN simulation")
	jni.StopTun2Socks()
	// 秒停接线：取消 StartTun2Socks 建立的代理 Context，使在途转发任务立即中止。
	jni.CancelProxyContext()
	v.active = false
	v.notifyStateChange()
	return nil
}
