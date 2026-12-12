// ui/platform.go
package ui

import "runtime"

// platformPolicy 是 ui 层平台差异的单一事实来源：runtime.GOOS 判定只在
// buildPlatformPolicy 中出现一次，业务代码一律引用语义化字段（platform.xxx），
// 避免散落、易错且难以审查的 GOOS 分支。平台相关的实际实现（build tags 分文件）
// 位于 service 层；本策略只描述 UI 编排层面的行为差异。
type platformPolicy struct {
	// android 标识当前构建目标是否为 Android。
	android bool

	// coreFirstRequired：非 Android 的系统代理（Windows/macOS）指向本地 v2ray
	// 端口，核心未运行时开启代理会导致流量黑洞，故启动 VPN 前必须先启动 V2Ray 核心。
	coreFirstRequired bool

	// v2rayDisabledWithoutVpn：Android 上 TUN 链路依赖 VPN 先行建立，
	// VPN 未运行时禁用 v2ray 按钮（updateStatus）。
	v2rayDisabledWithoutVpn bool

	// stopCoreBeforeVpnStop：Android 关闭 VPN 前先强制停止 V2Ray 核心，
	// 避免隧道消失后核心继续运行。
	stopCoreBeforeVpnStop bool

	// configSavedNeedsAppRestart：Android 保存配置后监听端口变更需重启应用才生效，
	// 用于选择保存成功提示文案。
	configSavedNeedsAppRestart bool

	// inboundProtocolLockedSocks：Android 入站协议恒为 socks（TUN→tun2socks 仅说
	// SOCKS5），UI 中协议输入框锁定不可改。
	inboundProtocolLockedSocks bool
}

// platform 是本进程生效的 UI 平台策略（构建期一次性确定，运行期只读）。
var platform = buildPlatformPolicy()

func buildPlatformPolicy() platformPolicy {
	android := runtime.GOOS == "android"
	return platformPolicy{
		android:                    android,
		coreFirstRequired:          !android,
		v2rayDisabledWithoutVpn:    android,
		stopCoreBeforeVpnStop:      android,
		configSavedNeedsAppRestart: android,
		inboundProtocolLockedSocks: android,
	}
}
