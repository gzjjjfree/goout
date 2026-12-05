# GoOut

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

GoOut 是一个基于 [v2ray](https://github.com/gzjjjfree/v5-result) 的跨平台代理与系统工具应用，使用 Go + Fyne 构建桌面/移动端 GUI。

## 功能特性

- 内嵌 v2ray 核心（以 Go 库形式运行，不依赖外部原生二进制）
- Fyne 图形界面：仪表盘、日志查看、配置管理
- 系统托盘 / 状态栏集成
- Android VPN 支持（TUN + tun2socks，gVisor netstack）
- 跨平台：Linux / Windows / macOS / Android

## 技术栈

- Go 1.27+
- [Fyne](https://fyne.io/) v2.8.2（GUI）
- [v5-result](https://github.com/gzjjjfree/v5-result)（v2ray 核心）
- [tun2socks](https://github.com/xjasonlyu/tun2socks) v2（Android TUN）

## 项目结构

```
main.go            # 入口：初始化 v2ray home、日志捕获、启动 Fyne 窗口
core/               # v2ray 生命周期管理、日志捕获、状态栏
data/               # 配置加载/保存、内嵌资产（goout.json、geosite.dat、result.json）
service/            # VPN 服务（Android / Windows / macOS / Stub）
ui/                 # Fyne 仪表盘与设置界面
jni/                # Android tun2socks JNI 绑定
util/               # 工具函数（端口等）
```

## 构建与运行

### Linux 桌面

```bash
go build -o goout .
./goout
```

### Android 发布

```bash
./build.sh
```

该脚本会：
1. 使用 `fyne release --os android/arm64` 编译 AAB
2. 用 `bundletool` 转换为 APKS 并提取通用 APK

> 需要 `Icon.png`、`upload-keystore.jks` 和 `bundletool` 位于仓库根目录。

### Android 构建说明（VpnService manifest 注入）

Android 平台需要 `GoOutVpnService` 声明在 APK 的 `AndroidManifest.xml` 中，
但 Fyne 生成的 manifest 默认不包含该 Service。**完整的 Android 构建流程依赖
CI 脚本中的 manifest 注入逻辑**（见 [`.github/workflows/release.yml`](.github/workflows/release.yml)
中的 Python 注入步骤），本地开发环境无法直接复现：

1. CI 使用 `apktool` 解码 Fyne 生成的 APK
2. 将 [`android/app/src/main/AndroidManifest.xml`](android/app/src/main/AndroidManifest.xml)
   中的 `GoOutVpnService` 声明合并进解码后的 manifest
3. 用 `build-android-dex.sh` 编译 Go 代码为 `classes.dex` 并合并
4. 重新编码 → zipalign → apksigner 签名

**本地开发建议**：
- 桌面平台（Linux/Windows/macOS）可直接 `go build` 开发调试，无需上述流程
- Android 真机调试请提交代码后由 CI 构建，或使用 Android Studio 手动执行
  apktool 解码/注入/重编码流程（参考 CI 脚本）
- `jni/tun2socks.go` 仅包含纯 Go 侧的 tun2socks 引擎控制；真正的 JNI/CGO
  绑定位于 `service/vpn_android.go` 的 cgo 块中（仅 Android 构建标签生效）

### 测试

```bash
go test -v ./...
```

## 配置

默认配置内嵌于 [`data/goout.json`](data/goout.json)，运行时可通过 UI 修改并保存。日志级别由配置中的 `log.loglevel` 控制。

## CI

`.github/workflows/release.yml` 在 `v*` tag 上构建所有平台（Go 1.26.4，Temurin 17）。

## 许可证

本项目采用 [MIT 许可证](LICENSE) 授权。

> 注意：本项目内嵌 [v5-result](https://github.com/gzjjjfree/v5-result)（v2ray 核心），其遵循 AGPL-3.0 许可证。使用本项目时请同时遵守 v5-result 的许可证条款。