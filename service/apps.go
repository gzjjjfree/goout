// service/apps.go
// 公共类型定义：跨平台共享的应用列表结构体。
// 此文件无 build tag，所有平台均编译。
package service

// InstalledApp 表示一个已安装的应用。
// Android 平台通过 JNI 从 Java 侧获取真实数据；
// 其他平台返回空列表（按 APP 代理仅 Android 支持）。
type InstalledApp struct {
	Name    string `json:"name"`
	Package string `json:"package"`
	System  bool   `json:"system"`
}
