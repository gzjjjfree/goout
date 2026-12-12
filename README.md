# GoOut

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

GoOut 是一个基于 [v5-result](https://github.com/gzjjjfree/v5-result)（v2ray 核心分支）的跨平台代理客户端，使用 Go + Fyne 构建桌面/移动端 GUI。本应用仅作为 V2Ray 客户端，**不提供任何代理服务**，使用前请自行准备可用的 V2Ray 配置。

## 功能特性

- **内嵌 v2ray 核心**：以 Go 库形式在进程内运行（`v5-result`），不依赖外部原生二进制
- **Fyne 图形界面**：仪表盘、日志查看、线路切换、设置管理、应用内使用说明
- **线路选择**：主面板可切换「移动线路」/「联通线路」（对应 `result.json` / `cu/result.json`），切换后重启核心生效
- **静默运行**：可关闭日志输出，降低 Android 耗电与资源消耗，开关状态持久化
- **主题切换**：明亮 / 深暗主题即时切换并持久化（自定义主题内部维护变体状态）
- **系统托盘 / 状态栏集成**：Android 状态栏适配（`core/statusbar/`）
- **Android VPN 分流**：TUN + tun2socks（gVisor netstack），支持按应用白名单分流
- **跨平台代理方式**：Windows / macOS 通过系统代理接管流量（Win10+ 使用 `socks=host:port` 前缀，旧版回退裸地址）；Android 通过 VPN（TUN）
- **启动前配置校验**：检测内置模板中 VLESS/VMess/Trojan 出站是否已填写凭据，未配置时拦截启动并在日志区给出引导提示

## 技术栈

- Go 1.26.4（见 [`go.mod`](go.mod)）
- [Fyne](https://fyne.io/) v2.8.2（GUI）
- [v5-result](https://github.com/gzjjjfree/v5-result) v1.0.4（v2ray 核心，AGPL-3.0）
- [tun2socks](https://github.com/xjasonlyu/tun2socks) v2.5.2（Android TUN）

## 项目结构

```
main.go            # 入口：初始化 v2ray home、日志捕获、主题、启动 Fyne 窗口
core/              # v2ray 生命周期管理、日志捕获（stdio）、代理凭据校验（validate.go）、状态栏适配
data/              # 配置加载/保存、内嵌资产（goout.json、geosite.dat、result.json、cu/result.json）
service/           # VPN 服务（Android / Windows / macOS / Stub）、应用列表类型
ui/                # Fyne 仪表盘、设置界面、使用说明面板、主题
jni/               # tun2socks 引擎控制（纯 Go 侧）
util/              # 工具函数（端口等）
android/           # Android Java 侧源码：GoOutVpnService、应用分类四栏 UI 等
docs/              # 设计文档（如按应用包名配置代理）
```

## 构建与运行

### Linux 桌面

```bash
go build -o goout .
./goout
```

### 测试

```bash
go test -v ./...
```

### Android 发布

Android 平台需要 `GoOutVpnService` 声明在 APK 的 `AndroidManifest.xml` 中，但 Fyne 生成的 manifest 默认不包含该 Service。**完整的 Android 构建流程依赖 CI 脚本中的 manifest 注入逻辑**（见 [`.github/workflows/release.yml`](.github/workflows/release.yml)），本地开发环境无法直接复现：

1. CI 使用 `fyne release --os android/arm64` 构建 AAB，再用 `bundletool` 提取通用 APK
2. CI 使用 `apktool` 解码 APK，将 [`android/app/src/main/AndroidManifest.xml`](android/app/src/main/AndroidManifest.xml) 中的 `GoOutVpnService` 声明合并进解码后的 manifest
3. 编译 Java 源码（`GoOutVpnService`、`GoOutActivity`、应用分类相关类）为 `classes.dex` 并与 Fyne 的 dex 合并
4. 重新编码 → zipalign → apksigner 签名

> 仓库根目录的 `build.sh` / `build-android-dex.sh` / `build-dex.sh` 仅为本地测试脚本，不参与正式构建流程；所有构建流程都在 CI yml 中。

**本地开发建议**：
- 桌面平台（Linux/Windows/macOS）可直接 `go build` 开发调试，无需上述流程
- Android 真机调试请提交代码后由 CI 构建，或使用 Android Studio 手动执行 apktool 解码/注入/重编码流程（参考 CI 脚本）
- [`jni/tun2socks.go`](jni/tun2socks.go) 仅包含纯 Go 侧的 tun2socks 引擎控制；真正的 JNI/CGO 绑定位于 [`service/vpn_android.go`](service/vpn_android.go) 的 cgo 块中（仅 Android 构建标签生效）

## 配置

- 默认配置内嵌于 [`data/goout.json`](data/goout.json)，**该模板不含任何真实凭据**：VLESS 出站的 `address` 与 UUID（`users[0].id`）均为空占位。首次使用时请在「设置 → 配置」中手动填写你自己节点的 Address / Port / ID（UUID），或将你的订阅/配置文件写入 `goout.json`；未配置时启动 V2Ray 核心会被 [`core/validate.go`](core/validate.go) 的凭据校验拦截（哨兵错误 `ErrProxyNotConfigured`）并给出引导提示，不会连接无效节点。运行时可通过 UI 修改并保存；用户偏好持久化到 `config_save.json`。
- 日志输出由「静默运行」开关控制（持久化于 `config_save.json`），而非配置中的 `log.loglevel`。
- 线路选择（`line_selection`）写入 `goout.json`，决定使用 `result.json`（移动线路）还是 `cu/result.json`（联通线路）。这两个文件只是公开的 CDN/优选 IP 池（仅含 `address` 字段），**不包含 UUID、密码等任何凭据**；核心解析时会把 tag 以 `cdn-` 开头的出站模板地址替换为该 IP 池中的地址。
- ⚠️ 请勿将真实服务器凭据（UUID、password 等）写入 `data/goout.json` 或提交到仓库——该文件会被 `//go:embed` 打进二进制并随 Release 分发，任何拿到源码或 APK 的人都可提取其中的凭据。用户凭据应只保存在本机运行目录的 `goout.json`（已被 `.gitignore` 忽略）中。

## CI

`.github/workflows/ci.yml` 在 push 到 `main`、pull request 及手动触发时运行，于 ubuntu / macOS / Windows 矩阵上执行 `go build ./service/...`、`go vet ./service/... ./data/...` 与 `go test ./service/... ./data/...`；仅做静态检查与单元测试，不构建 Fyne CLI 与完整产物。

`.github/workflows/release.yml` 在 `v*` tag 上构建所有平台（Go 1.26.4，Temurin 17），也支持手动触发并选择目标平台。Android job 执行 apktool 解码 → manifest 注入 + `classes.dex` 合并 → 重编码 → zipalign → apksigner 签名。

## 许可证

本项目采用 [MIT 许可证](LICENSE) 授权。

> 注意：本项目内嵌 [v5-result](https://github.com/gzjjjfree/v5-result)（v2ray 核心），其遵循 AGPL-3.0 许可证。使用本项目时请同时遵守 v5-result 的许可证条款。