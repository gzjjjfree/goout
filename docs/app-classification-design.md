# 按应用包名配置代理 — 设计与实现文档

> 版本：1.0 ｜ 适用：GoOut Android（Fyne APK 注入架构）｜ 日期：2026-07

## 1. 需求概述

让用户逐个应用决定其网络流量是否进入代理（VPN TUN 接口）。界面采用**四个分栏**组织，
手机屏幕小，同一时刻只显示当前栏。四栏之间对同一个应用的归属**互斥且状态一致**。

### 1.1 四栏定义

| 栏 | 名称 | 内容 | 勾选语义 |
|---|---|---|---|
| 1 | **总览** | **全部应用**（含系统应用与已归类应用；不过滤系统应用） | 无勾选框，仅"选中待分流" |
| 2 | **可能会进入代理** | 用户判断可能走代理的应用 | 勾选 = 进入白名单 |
| 3 | **不可能进入代理** | 用户判断无需代理的应用 | 勾选 = 进入白名单（见 §1.2 语义澄清） |
| 4 | **系统应用** | 全部系统应用（**初始默认归入此栏**） | 默认全部未勾选，可按需放行 |

### 1.2 白名单语义（统一规则）

> **最终生效的代理白名单 = 第二、三、四栏中所有被勾选应用包名的并集。**

- 总览栏的应用**永远不进白名单**（未分类 = 不处理）。
- 第三栏名称「不可能进入代理」表达的是**用户判断语义**（"我认为这个应用不需要代理"），
  但**勾选行为与第二栏一致**：勾选 = 确认放行（进入白名单），未勾选 = 不处理。
- ⚠ **语义澄清**：第三栏的"勾选"并不表示"禁止代理"，而是"确认该应用放行"。
  为避免用户误解，界面顶部有说明文案：
  > 「⚠ 本栏指『用户判断无需代理』的应用。勾选 = 确认放行（进入白名单）；未勾选 = 不处理。命名仅为分类语义，不影响白名单规则。」
- **更贴切的命名建议**（供后续迭代参考）：
  - 「已确认不走代理（勾选=放行）」
  - 「代理排除清单」
  - 「直连应用（勾选=允许直连）」

### 1.3 状态一致性不变量

```
总览栏 = 全部应用集合（含系统应用与已归类应用；不过滤任何应用）
第二栏 = { app | app.category == MAYBE_PROXY }
第三栏 = { app | app.category == NEVER_PROXY }
第四栏 = { app | app.category == SYSTEM }   // 系统应用初始默认归入；无论是否已勾选
白名单 = { app.pkg | app ∈ 二∪三∪四 且 app.checked == true }
```

任何分类/勾选操作都通过 `AppClassificationStore` 持久化后**重算全部四栏快照**，
保证上述不变量始终成立（见 §4 同步刷新机制）。

## 2. 系统应用判定

使用 Android 标准标志（`android.content.pm.ApplicationInfo`）：

```java
boolean isSystem = (ai.flags & ApplicationInfo.FLAG_SYSTEM) != 0
        || (ai.flags & ApplicationInfo.FLAG_UPDATED_SYSTEM_APP) != 0;
```

| 情形 | 处理 |
|---|---|
| 预装应用（/system 分区） | `FLAG_SYSTEM` → 系统应用，归第四栏 |
| 预装应用被更新 | 更新后 flags 带 `FLAG_UPDATED_SYSTEM_APP`（`FLAG_SYSTEM` 通常保留），取并集确保仍归系统应用 |
| 被禁用的应用 | 仍列出，标记 `disabled`，UI 可灰显；用户仍可归类（重新启用后生效） |
| 多用户/工作资料（work profile） | `getInstalledApplications(0)` 返回当前用户可见应用；跨用户同包名按包名去重，保留首个实例 |
| 第三方启动器/桌面组件 | 不特殊处理，与普通应用同等对待，由用户自行决定是否放行 |
| Android 11+ 包可见性 | 清单声明 `QUERY_ALL_PACKAGES`（见 §5.3）；若用户撤销权限，退化为可见子集并记录日志 |

## 3. 数据模型

### 3.1 持久化结构（SharedPreferences + JSON）

文件：`android/app/src/main/java/com/gzjjjfree/goout/AppClassificationStore.java`

```json
{
  "version": 1,
  "apps": {
    "com.example.app": {
      "category": "MAYBE_PROXY",
      "checked": true,
      "firstSeen": 1700000000000,
      "lastSeen": 1700000000000
    }
  }
}
```

- **键**：包名（`String`）
- **值**：`AppRecord { category: Category, checked: boolean, firstSeen: long, lastSeen: long }`
- **Category 枚举**：`UNCLASSIFIED | MAYBE_PROXY | NEVER_PROXY | SYSTEM`
- **持久化介质**：`SharedPreferences`（`goout_app_classification.xml`）

> **为什么不用 Room/DataStore？**
> 当前 APK 由 Fyne/Go 构建流程注入单个 `classes.dex`（CI 用 javac + d8 编译少量 Java 文件），
> 无法引入 Room（需要 AndroidX + 注解处理器 + 多 dex）。SharedPreferences + JSON
> 对数百条记录足够（O(n) 全量读写，无 SQL 查询需求），且零额外依赖。
> 若未来迁移到独立 Gradle 工程，可平滑替换为 Room（数据模型不变）。

### 3.2 分类互斥与白名单持久化保证

`category` 是单值字段，`setCategory()` 直接覆盖旧值 → 一个应用同一时刻只属于一个分类。

**白名单持久化语义（缺陷修复）**：白名单（`checked=true`）是长期生效的配置，
在分类栏之间移动应用（如 MAYBE_PROXY → NEVER_PROXY / SYSTEM）时，`checked` 状态
**必须保留**——`setCategory()` / `setCategoryBatch()` 仅在移回总览（`UNCLASSIFIED`）
时才清除 `checked`。只有用户显式取消勾选（`setChecked(pkg, false)`）或移回总览，
白名单状态才应被移除。这保证已加入白名单的应用被移动到其它栏后，界面显示与
底层持久化保持一致，重启应用后状态不丢失。

### 3.3 卸载清理与新装登记

`AppClassificationStore.syncAfterScan(installedPackages, systemPackages)` 在每次扫描后调用：

1. **新装应用**：不在缓存中的包名自动登记（系统应用 → `SYSTEM` 栏未勾选；普通应用 → `UNCLASSIFIED` 总览栏）。
2. **卸载清理**：`cache.keySet().removeIf(pkg -> !installedPackages.contains(pkg))` 删除残留记录。
3. **刷新 lastSeen**：所有现存记录更新时间戳。

## 4. 架构与数据流

### 4.1 组件分层（Java 版 ViewModel + StateFlow 等价物）

```
┌─────────────────────────────────────────────────────────┐
│ AppClassificationActivity（UI 层）                       │
│  - 顶部标签行（仿 Fyne AppTabs）+ 下方内容区切换           │
│  - 每栏：搜索框 + ListView + 计数徽标 + 空状态            │
│  - 底部操作栏：多选分流 / 全选反选 / 应用白名单            │
│  - 长按快捷菜单 / Snackbar 撤销                          │
└──────────────────────┬──────────────────────────────────┘
                       │ Listener.onStateChanged(UiState)
┌──────────────────────▼──────────────────────────────────┐
│ AppClassificationViewModel（ViewModel 层）               │
│  - refresh()：后台线程扫描 → syncAfterScan → buildState  │
│  - buildState()：纯内存计算四栏快照（不变量强制保证）      │
│  - assignToCategory / toggleChecked / moveToOverview     │
│  - applyFilterAndSort：每栏独立搜索词 + 排序              │
│  - applyWhitelist()：推送白名单到 Go 侧                   │
└──────────────────────┬──────────────────────────────────┘
                       │ getAllRecords / setCategory / setChecked
┌──────────────────────▼──────────────────────────────────┐
│ AppClassificationStore（持久化层）                        │
│  - SharedPreferences + JSON                              │
│  - computeWhitelist()：二/三/四栏勾选并集                 │
│  - syncAfterScan()：新装登记 + 卸载清理                   │
└──────────────────────┬──────────────────────────────────┘
                       │ JNI（GoOutVpnService.setProxyApps / getProxyAppsJson）
┌──────────────────────▼──────────────────────────────────┐
│ Go/Fyne 侧（service/vpn_android.go）                     │
│  - SetProxyApps([]string)：推送白名单到 Java 静态字段     │
│  - VPN 启动时 GoOutVpnService.startVpn 循环 addAllowedApplication │
└─────────────────────────────────────────────────────────┘
```

### 4.2 状态同步刷新机制

1. 用户在任一栏操作（勾选/分流/移回总览）→ 调用 ViewModel 方法。
2. ViewModel 修改 `AppClassificationStore`（持久化，进程/应用/系统重启不丢失）。
3. ViewModel 调用 `buildState()` **重算全部四栏快照**（不是增量更新）：
   - 遍历 Store 全部记录 + 扫描缓存，按 category 分桶；
   - **总览栏显示全部应用（含系统应用与已归类应用），不过滤任何应用**；
   - 系统应用初始默认归第四栏（`syncAfterScan` 按系统标志初始化 category=SYSTEM）；
   - 已卸载应用（不在扫描缓存中）不出现在任何栏；
   - 每栏独立应用搜索过滤与排序。
4. 通过 `Listener.onStateChanged(UiState)` 回调 Activity，**一次性刷新四栏列表 + 计数徽标 + 空状态**。

> **为什么全量重算而非增量？** 数百条应用的内存分桶是 O(n) 操作（< 1ms），
> 全量重算保证不变量绝对成立，避免增量更新的边界 bug（如"移回总览后徽标未更新"）。

### 4.2.1 标签栏布局（仿 Fyne AppTabs 风格）

界面顶部为一行等宽标签（`LinearLayout` 水平排列，每个标签 `weight=1` 均分宽度），
样式与 Go 主界面 `ui/dashboard_settings.go` 的 `container.NewAppTabs` 一致：
选中项蓝色文字（`#1976D2`）+ 底部 2dp 蓝色指示条，未选中灰色（`#757575`）+ 透明指示条。
点击标签时，下方内容区只显示该栏的应用列表，其余栏隐藏。

实现要点（`AppClassificationActivity`）：

- **不使用 `TabHost`/`TabWidget`**：改为自定义标签行（`tabRow`）+ 内容容器（`tabContentFrame`），
  避免 `TabWidget` 默认样式干扰与窄屏横向滚动问题。
- **切换机制**：`switchTab(index)` 保存旧栏 `ListView` 滚动位置 → 旧栏 `View.GONE` →
  新栏 `View.VISIBLE` → 恢复新栏滚动位置 → 刷新标签样式（`updateTabStyles()`）。
- **状态保留**：四栏内容 View 常驻内容容器（仅切换可见性），因此搜索词、列表数据、
  滚动位置在切换后自然保留，无需额外缓存。
- **计数徽标**：每个标签右侧显示该栏应用数（`updateTabBadge()`），为 0 时隐藏。
- **底部操作栏**：总览栏显示分流按钮（→ 代理 / → 不代理），分类栏显示「→ 总览」。
  按钮文案通过 `AppClassificationActivity` 类顶部的 `SIDE_BTN_*` 字符串常量统一维护
  （本项目无 res/values/strings.xml 资源编译流程，见 §9 已知限制）。
- **顶部工具栏**：返回箭头（←）+ 标题「应用代理分类」。点击返回箭头或系统返回键/
  手势返回均只出栈一层（`finish()`），回到启动本界面的 Go/Fyne 侧界面；
  所有分类/勾选操作即时持久化，返回前无需保存确认。

### 4.3 懒加载与性能

- **列表渲染**：`ListView` 自带回收复用（`convertView`），数百条应用无压力。
- **搜索过滤**：内存中 `String.contains` 过滤，O(n)，无 IO。
- **排序**：`List.sort` O(n log n)，按名称/安装时间。
- **扫描**：`PackageManager.getInstalledApplications(0)` 在**后台线程**执行
  （`scanExecutor` 单线程池），完成后 `mainHandler.post` 回主线程回调，避免 ANR。
- **图标**：当前版本未加载应用图标（纯文本列表）；若需图标，应使用
  `PackageManager.getApplicationIcon()` + LruCache 异步加载（避免主线程 IO）。

## 5. 与代理功能的衔接

### 5.1 白名单生效路径

```
UI 勾选变更
  → AppClassificationStore.setChecked()（持久化）
  → ViewModel.applyWhitelist()
  → GoOutVpnService.setProxyApps(whitelist)   // Java 静态字段
  → （下次 VPN 启动时）GoOutVpnService.startVpn()
      循环 builder.addAllowedApplication(pkg)  // 仅白名单应用进 TUN
```

**关键语义**（`GoOutVpnService.java`）：
- 白名单**非空**：仅列表中的应用流量经过 TUN（tun2socks/v2ray），其余绕过直连。
- 白名单**为空**：代理全部应用（不限制）。
- GoOut 自身包名**强制排除**（避免 VPN 流量循环），即使被误加入列表。

### 5.2 配置变更后的通知/重载时机

| 时机 | 行为 |
|---|---|
| 用户在四栏界面点击「应用白名单」 | 立即调用 `applyWhitelist()` → `setProxyApps()`，更新 Java 静态字段 |
| VPN 正在运行时变更白名单 | **不自动重建 TUN**（Android VpnService 的 allowedApplications 在 `establish()` 时固定）。需用户停止并重启 VPN 生效。UI 应提示"重启 VPN 后生效"。 |
| VPN 下次启动 | `startVpn()` 读取最新 `proxyApps` 静态字段，新白名单生效 |
| Go 侧启动 VPN 前 | `dashboard.go` 调用 `service.SetProxyApps(cfg.ProxyApps)`；若 Java 侧存在持久化白名单（`getProxyAppsJson()` 非空），优先使用持久化白名单 |

### 5.3 持久化白名单优先级

`ui/dashboard.go` 与 `ui/dashboard_settings.go` 在启动 VPN / 保存配置时：

```go
// 优先级：四栏界面持久化白名单 > 设置对话框临时勾选
persistedJson, _ := service.GetProxyAppsJson()
if persistedJson != "" && persistedJson != "[]" {
    var persisted []string
    if json.Unmarshal([]byte(persistedJson), &persisted) == nil && len(persisted) > 0 {
        proxyApps = persisted  // 使用持久化白名单
    }
}
service.SetProxyApps(proxyApps)
```

这保证用户在四栏界面的分类勾选是**最终生效状态**，不会被设置对话框的临时勾选覆盖。

## 6. 边界情况处理清单

| # | 边界情况 | 处理策略 |
|---|---|---|
| 1 | 应用卸载后残留记录 | `syncAfterScan` 每次扫描后 `removeIf(!installed)` 清理；UI 不显示已卸载应用 |
| 2 | 新安装应用 | `syncAfterScan` 自动登记：系统应用 → 第四栏未勾选（总览栏仍显示全部应用）；普通应用 → 总览栏 |
| 3 | 系统应用被更新（FLAG_UPDATED_SYSTEM_APP） | 仍归第四栏（flags 并集判定）；总览栏仍显示全部应用 |
| 4 | 应用被禁用 | 仍列出并标记 disabled；用户可归类，重新启用后生效 |
| 5 | 多用户/工作资料同包名 | 按包名去重，保留首个实例 |
| 6 | Android 11+ 包可见性受限 | 声明 `QUERY_ALL_PACKAGES`；权限被撤销时退化为可见子集 |
| 7 | 分类冲突（同一应用两栏） | 不可能发生：category 单值字段 + 全量重算 |
| 8 | 移回总览后勾选残留 | `setCategory(UNCLASSIFIED)` 自动清除 checked |
| 9 | 存储损坏（JSON 解析失败） | 回退为空存储（分类是用户偏好，丢失可接受），不崩溃 |
| 10 | 单条记录损坏 | 跳过该条，不影响整体加载 |
| 11 | 白名单为空 | 代理全部应用（GoOut 语义：空列表 = 不限制） |
| 12 | GoOut 自身被加入白名单 | `startVpn` 强制排除自身包名 |
| 13 | VPN 运行中变更白名单 | 不自动重建 TUN；提示用户重启 VPN |
| 14 | 进程重启后状态丢失 | SharedPreferences 持久化，重启后恢复 |
| 15 | 系统重启后状态丢失 | 同上（SharedPreferences 跨重启持久） |
| 16 | 数百个应用滚动卡顿 | ListView 回收复用 + 后台扫描 + 内存过滤排序 |
| 17 | 搜索无结果 | 显示空状态提示"无匹配应用" |
| 18 | 批量分类误操作 | Snackbar + Undo（4 秒内可撤销） |
| 19 | 并发扫描 | `AtomicBoolean.compareAndSet` 防抖，重复 refresh 忽略 |
| 20 | Activity 销毁后回调 | `onDestroy` 中 `setListener(null)` + `shutdown()` 线程池 |

## 7. 测试用例

### 7.1 单元测试（Robolectric，参考实现）

文件：`android/app/src/test/java/com/gzjjjfree/goout/AppClassificationStoreTest.java`

| 用例 | 验证点 |
|---|---|
| `testSetCategoryAndChecked` | 分类与勾选状态正确存储 |
| `testCategoryMutualExclusion` | 分类互斥：移入新分类覆盖旧分类 |
| `testMoveToOverviewClearsChecked` | 移回总览自动清除勾选 |
| `testWhitelistComputation` | 白名单 = 二/三/四栏勾选并集；UNCLASSIFIED 不进白名单 |
| `testUncheckedAppsNotInWhitelist` | 未勾选应用不进白名单 |
| `testPruneMissingApps` | 卸载清理 + 新装登记 |
| `testNewSystemAppGoesToSystemCategory` | 新系统应用归第四栏未勾选 |
| `testPersistenceAcrossRestarts` | 持久化跨"重启"恢复 |
| `testBatchOperations` | 批量分类/勾选 |
| `testSetCheckedOnUnclassifiedIsIgnored` | 未分类应用不允许勾选（防御） |
| `testRemoveApp` | 删除记录 |

文件：`android/app/src/test/java/com/gzjjjfree/goout/AppClassificationViewModelTest.java`

| 用例 | 验证点 |
|---|---|
| `testWhitelistIsUnionOfCheckedInThreeCategories` | 白名单并集语义 |
| `testCategoryAssignmentIsMutuallyExclusive` | 分类互斥 |
| `testMoveToOverviewRemovesFromWhitelist` | 撤销分类后移出白名单 |
| `testBatchCategoryAssignment` | 批量分类 |

> **运行方式**：当前项目无 Gradle 工程，这些测试作为参考实现保留。
> 引入独立 Android 工程后，配置 Robolectric 即可运行：
> `./gradlew testDebugUnitTest --tests "*AppClassification*"`

### 7.2 UI 测试（Espresso，参考实现）

| 用例 | 步骤 | 预期 |
|---|---|---|
| 四栏切换 | 点击各 Tab | 仅当前栏可见，其他栏隐藏 |
| 总览分流 | 勾选应用 → 点「→ 代理」 | 应用从总览移出，出现在第二栏 |
| 总览分流（不代理） | 勾选应用 → 点「→ 不代理」 | 应用从总览移出，出现在第三栏 |
| 勾选进白名单 | 第二栏勾选应用 | 应用背景变绿，白名单计数 +1 |
| 移回总览 | 第三栏长按 → 「移回总览」 | 应用回到总览栏，勾选状态清除 |
| 搜索过滤 | 输入包名关键字 | 仅显示匹配应用，计数徽标更新 |
| 空状态 | 搜索无结果 | 显示"无匹配应用"提示 |
| 撤销 | 分流后点 Snackbar Undo | 应用回到原分类 |
| 系统应用默认未勾选 | 打开第四栏 | 全部系统应用未勾选 |
| 返回箭头 | 点击顶部工具栏「←」 | 只出栈一层，回到 Go/Fyne 设置界面，不退出应用 |
| 系统返回键 | 按返回键 / 手势返回 | 同上，只出栈一层；软键盘展开时第一次返回先收起键盘 |
| 按钮文案 | 打开总览栏 | 右侧固定按钮显示「→ 代理」「→ 不代理」，无截断/换行 |
| 无障碍 | TalkBack 聚焦按钮 | 朗读「分流到可能代理」/「分流到不可能代理」 |

### 7.3 集成测试（手动验证清单）

1. 安装 GoOut APK → 打开四栏界面 → 总览栏显示全部应用（含系统应用）。
2. 勾选 3 个应用 → 分流到「可能代理」→ 第二栏增加 3 个（总览栏仍显示全部应用，不过滤）。
3. 点击「应用白名单」→ 查看日志确认 `setProxyApps` 收到 3 个包名。
4. 启动 VPN → 确认仅白名单应用流量经过 TUN（用抓包工具验证）。
5. 杀掉进程重启 → 分类与勾选状态保留。
6. 卸载一个已分类应用 → 重新打开界面 → 该应用消失（残留记录已清理）。
7. 安装一个新应用 → 重新打开界面 → 新应用出现在总览栏。
8. 打开第四栏 → 全部系统应用初始默认归入第四栏且未勾选；总览栏仍显示全部应用（含系统应用）。

## 8. 文件清单

| 文件 | 职责 |
|---|---|
| `android/app/src/main/java/com/gzjjjfree/goout/AppClassificationStore.java` | 分类与勾选状态持久化（SharedPreferences + JSON） |
| `android/app/src/main/java/com/gzjjjfree/goout/AppScanner.java` | 应用扫描 + 系统应用判定 |
| `android/app/src/main/java/com/gzjjjfree/goout/AppClassificationViewModel.java` | ViewModel：四栏快照计算 + 用户操作入口 |
| `android/app/src/main/java/com/gzjjjfree/goout/AppClassificationActivity.java` | 四栏标签 UI（仿 Fyne AppTabs，纯原生 View） |
| `android/app/src/main/java/com/gzjjjfree/goout/GoOutVpnService.java` | 新增 `getProxyAppsJson` / `openAppClassification` JNI 桥接 |
| `service/vpn_android.go` | 新增 `androidGetProxyAppsJson` / `androidOpenAppClassification` C 桥接 + Go 封装 |
| `ui/dashboard_settings.go` | 「代理设置」Tab（点击 Tab 头直接拉起原生四栏界面）+ 白名单优先级逻辑 |
| `.github/workflows/release.yml` | CI 编译新增 Java 文件并注入 dex |
| `android/app/src/test/java/.../AppClassificationStoreTest.java` | 单元测试（参考） |
| `android/app/src/test/java/.../AppClassificationViewModelTest.java` | ViewModel 测试（参考） |

## 9. 已知限制与后续迭代

1. **无 Gradle 工程**：当前 Java 文件通过 CI javac + d8 注入，无法运行 Robolectric/Espresso 测试。
   后续若迁移到独立 Android 工程，测试文件可直接使用。
2. **无应用图标**：当前列表为纯文本（应用名 + 包名）。后续可加 `LruCache` + 异步图标加载。
3. **白名单同步时机**：VPN 运行中变更白名单不会自动重建 TUN，需用户手动重启 VPN。
   后续可通过 `VpnService.revokeInterface()` + 重新 `establish()` 实现热重载（需验证 Android 版本兼容性）。
4. **多用户/工作资料**：当前按包名去重，未区分用户 profile。后续可扩展为按 userId 分组显示。
5. **QUERY_ALL_PACKAGES 权限**：Google Play 上架需声明权限理由；侧载分发无此限制。
6. **无字符串资源流程**：界面文案（含「→ 代理」「→ 不代理」等按钮文案）以 Java 常量
   集中维护在 `AppClassificationActivity` 类顶部（`SIDE_BTN_*` / `BACK_BUTTON_DESC`），
   因为 CI 仅 javac + d8 注入单个 classes.dex，没有 res/values/strings.xml 编译流程，
   也无法引入 AndroidX。若未来迁移到标准 Gradle 工程，应把这些常量迁移到
   `res/values/strings.xml`（默认中文）与 `res/values-en/strings.xml`（英文翻译），
   并改用 `getString()` 读取，即可获得多语言能力。