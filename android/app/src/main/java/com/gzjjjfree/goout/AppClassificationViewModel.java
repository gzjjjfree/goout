package com.gzjjjfree.goout;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * 应用分类模块的"ViewModel"（Java 版，对应 Kotlin Jetpack Compose 架构中的 ViewModel 角色）。
 *
 * <p>架构说明：
 * <ul>
 *   <li>本项目 APK 由 Fyne/Go 构建流程注入单个 classes.dex，无法引入 Jetpack/Compose 依赖，
 *       因此用纯 Java 实现等价的单向数据流：
 *       <b>UI 事件 → ViewModel 方法 → Store 持久化 → 重新计算四栏快照 → 回调通知 UI</b>。</li>
 *   <li>StateFlow 的等价物：{@link UiState} 不可变快照 + {@link Listener} 回调
 *       （主线程分发）。UI 层只读取快照，不直接修改 Store。</li>
 *   <li>扫描在后台线程执行（避免 ANR），完成后切回主线程回调。</li>
 *   <li>懒加载/分页：UI 层按 {@link UiState} 中各栏列表的索引区间渲染
 *       （RecyclerView 的 onLoadMore 模式），ViewModel 一次性提供完整列表，
 *       数百条应用的过滤/排序在内存中完成（O(n log n)，无 IO）。</li>
 * </ul>
 *
 * <p>四栏不变量（由 {@link #buildState()} 强制保证）：
 * <pre>
 *   总览栏 = category == UNCLASSIFIED 的应用（未归类应用）
 *   第二栏 = category == MAYBE_PROXY 的应用
 *   第三栏 = category == NEVER_PROXY 的应用
 *   第四栏 = category == SYSTEM 的应用（系统应用初始默认归入此栏）
 *   白名单 = 所有 whitelisted == true 的应用包名并集（独立于分类，任何移动都不清除）
 * </pre>
 *
 * <p>分类互斥不变量：category 是单值字段，每个应用同一时刻只归属一个分类，
 * 因此每个应用只出现在一个分栏中（各分栏显示内容严格由 category 推导，
 * 不存在同一应用同时出现在多个分栏的重复归属状态）。
 * 系统应用初始默认归入第四栏（「系统应用」栏）；「恢复默认」把系统应用
 * 重置回 SYSTEM 分类后，它们只出现在第四栏，不再出现在总览栏。
 */
public final class AppClassificationViewModel {

    // ------------------------------------------------------------------
    // UI 状态模型（不可变快照）
    // ------------------------------------------------------------------

    /** 单个应用在某一栏中的展示条目。 */
    public static final class AppItem {
        public final String packageName;
        public final String name;
        public final boolean system;
        public final boolean disabled;
        public final long firstInstallTime;
        public final long lastUpdateTime;
        /** 是否进入代理白名单（独立于分类与勾选，任何移动都不清除；UI 仅以底色标识）。 */
        public final boolean whitelisted;
        /** 首次发现时间（用于"按安装时间排序"的兜底）。 */
        public final long firstSeen;

        public AppItem(String packageName, String name, boolean system, boolean disabled,
                       long firstInstallTime, long lastUpdateTime, boolean whitelisted, long firstSeen) {
            this.packageName = packageName;
            this.name = name;
            this.system = system;
            this.disabled = disabled;
            this.firstInstallTime = firstInstallTime;
            this.lastUpdateTime = lastUpdateTime;
            this.whitelisted = whitelisted;
            this.firstSeen = firstSeen;
        }
    }

    /** 排序方式。 */
    public enum SortMode {
        /** 按应用名（不区分大小写）。 */
        BY_NAME,
        /** 按安装时间（新→旧）。 */
        BY_INSTALL_TIME_DESC,
        /** 按安装时间（旧→新）。 */
        BY_INSTALL_TIME_ASC
    }

    /** 四栏 UI 状态快照。 */
    public static final class UiState {
        /** 第一栏：总览（仅 category == UNCLASSIFIED 的未归类应用；已归类应用只出现在其分类栏）。 */
        public final List<AppItem> overview;
        /** 第二栏：需要代理。 */
        public final List<AppItem> maybeProxy;
        /** 第三栏：不需要代理。 */
        public final List<AppItem> neverProxy;
        /** 第四栏：系统应用（系统应用初始默认归入此栏）。 */
        public final List<AppItem> systemApps;
        /** 最终白名单（所有 whitelisted=true 的应用包名并集），已排序。 */
        public final List<String> whitelist;
        /** 是否正在扫描。 */
        public final boolean scanning;
        /** 扫描错误信息（null 表示无错误）。 */
        public final String scanError;

        public UiState(List<AppItem> overview, List<AppItem> maybeProxy, List<AppItem> neverProxy,
                       List<AppItem> systemApps, List<String> whitelist,
                       boolean scanning, String scanError) {
            this.overview = Collections.unmodifiableList(overview);
            this.maybeProxy = Collections.unmodifiableList(maybeProxy);
            this.neverProxy = Collections.unmodifiableList(neverProxy);
            this.systemApps = Collections.unmodifiableList(systemApps);
            this.whitelist = Collections.unmodifiableList(whitelist);
            this.scanning = scanning;
            this.scanError = scanError;
        }

        /** 各栏计数（用于 Tab 徽标）。 */
        public int countOverview() { return overview.size(); }
        public int countMaybeProxy() { return maybeProxy.size(); }
        public int countNeverProxy() { return neverProxy.size(); }
        public int countSystemApps() { return systemApps.size(); }
    }

    // ------------------------------------------------------------------
    // 状态变更监听器
    // ------------------------------------------------------------------

    public interface Listener {
        /** 在主线程回调。 */
        void onStateChanged(UiState state);
    }

    // ------------------------------------------------------------------
    // 内部状态
    // ------------------------------------------------------------------

    private final Context appContext;
    private final AppClassificationStore store;
    private final ExecutorService scanExecutor = Executors.newSingleThreadExecutor();
    private final Handler mainHandler = new Handler(Looper.getMainLooper());
    private final AtomicBoolean scanning = new AtomicBoolean(false);

    // 全量应用信息缓存（包名 -> AppEntry），扫描后填充
    private volatile Map<String, AppScanner.AppEntry> appInfoCache = Collections.emptyMap();

    /**
     * 获取扫描缓存快照（包名 -> AppEntry，只读引用）。
     * 供 UI 层以扫描结果为准收集系统应用包名（与 resetSystemAppsToDefault 的
     * 判定依据一致），避免依赖 UI 快照中某一栏的列表（分类互斥后系统应用
     * 只出现在系统应用栏，不在总览栏）。
     */
    public Map<String, AppScanner.AppEntry> getScanInfoCache() {
        return appInfoCache;
    }
    // 当前排序方式与每栏独立搜索词（由 UI 层设置，影响 computeState 的输出顺序）
    private volatile SortMode sortMode = SortMode.BY_NAME;
    private final String[] tabSearchQueries = new String[4];
    // 多选状态（包名集合），由 UI 层维护
    private final Set<String> selection = Collections.synchronizedSet(new HashSet<>());

    // 勾选状态（包名集合），纯内存字段，仅存在于当前界面会话，不做任何持久化。
    // 退出界面（finish/销毁/进程被杀）后重新进入时，此集合为空，所有条目未勾选。
    private final Set<String> checkedPackages = Collections.synchronizedSet(new HashSet<>());

    private volatile Listener listener;
    private volatile UiState lastState;

    public AppClassificationViewModel(Context context) {
        this.appContext = context.getApplicationContext();
        this.store = AppClassificationStore.getInstance(appContext);
    }

    public void setListener(Listener listener) {
        this.listener = listener;
    }

    // ------------------------------------------------------------------
    // 扫描与状态计算
    // ------------------------------------------------------------------

    /**
     * 触发后台扫描：枚举已安装应用 → 同步分类存储（新应用登记/卸载清理）→ 重算四栏快照 → 回调。
     * 重复调用时若上一次扫描未完成则忽略（防抖）。
     */
    public void refresh() {
        if (!scanning.compareAndSet(false, true)) {
            return;
        }
        emitState(buildState(true, null));
        scanExecutor.execute(() -> {
            String error = null;
            try {
                List<AppScanner.AppEntry> apps = AppScanner.scan(appContext);
                Map<String, AppScanner.AppEntry> infoMap = new HashMap<>(apps.size());
                for (AppScanner.AppEntry e : apps) {
                    infoMap.put(e.packageName, e);
                }
                appInfoCache = infoMap;

                Set<String> installed = AppScanner.extractPackageNames(apps);
                Set<String> systemPkgs = AppScanner.extractSystemPackageNames(apps);
                store.syncAfterScan(installed, systemPkgs);
            } catch (Throwable t) {
                error = t.getMessage() != null ? t.getMessage() : t.toString();
                android.util.Log.e("AppClassificationVM", "refresh error", t);
            }
            final String finalError = error;
            mainHandler.post(() -> {
                scanning.set(false);
                emitState(buildState(false, finalError));
            });
        });
    }

    /**
     * 计算四栏快照（纯内存计算，可在任意线程调用）。
     *
     * <p>分类互斥不变量：每个应用只归属一个分类（category 单值），
     * 各分栏显示内容严格由 category 推导——总览栏只含 UNCLASSIFIED 应用，
     * 已归类应用只出现在其对应分类栏，任何应用不会同时出现在多个分栏。
     */
    private UiState buildState(boolean isScanning, String scanError) {
        Map<String, AppScanner.AppEntry> info = appInfoCache;
        Map<String, AppClassificationStore.AppRecord> records = store.getAllRecords();

        List<AppItem> overview = new ArrayList<>();
        List<AppItem> maybeProxy = new ArrayList<>();
        List<AppItem> neverProxy = new ArrayList<>();
        List<AppItem> systemApps = new ArrayList<>();

        for (Map.Entry<String, AppClassificationStore.AppRecord> e : records.entrySet()) {
            String pkg = e.getKey();
            AppClassificationStore.AppRecord rec = e.getValue();
            if (rec == null) {
                continue;
            }
            AppScanner.AppEntry info2 = info.get(pkg);
            // 已卸载的应用（不在扫描缓存中）不出现在任何栏
            if (info2 == null) {
                continue;
            }
            AppItem item = new AppItem(
                    pkg, info2.name, info2.system, info2.disabled,
                    info2.firstInstallTime, info2.lastUpdateTime,
                    rec.whitelisted, rec.firstSeen);

            // 分类互斥：每个应用只进入其 category 对应的唯一分栏。
            // 总览栏只含 UNCLASSIFIED（未归类）应用；已归类应用（含系统应用）
            // 只出现在其分类栏，不再重复出现在总览栏。
            switch (rec.category) {
                case UNCLASSIFIED:
                    overview.add(item);
                    break;
                case MAYBE_PROXY:
                    maybeProxy.add(item);
                    break;
                case NEVER_PROXY:
                    neverProxy.add(item);
                    break;
                case SYSTEM:
                    systemApps.add(item);
                    break;
            }
        }

        // 兜底：扫描缓存中存在但存储中无记录的应用（理论上 syncAfterScan 已登记，
        // 此处防御存储损坏/竞态）——按与 syncAfterScan 相同的初始规则归类：
        // 系统应用归第四栏，其余归总览栏。每个应用仍只进入一个分栏。
        for (Map.Entry<String, AppScanner.AppEntry> e : info.entrySet()) {
            if (records.containsKey(e.getKey())) {
                continue;
            }
            AppScanner.AppEntry info2 = e.getValue();
            AppItem item = new AppItem(
                    info2.packageName, info2.name, info2.system, info2.disabled,
                    info2.firstInstallTime, info2.lastUpdateTime,
                    false, System.currentTimeMillis());
            if (info2.system) {
                systemApps.add(item);
            } else {
                overview.add(item);
            }
        }

        applyFilterAndSort(overview, 0);
        applyFilterAndSort(maybeProxy, 1);
        applyFilterAndSort(neverProxy, 2);
        applyFilterAndSort(systemApps, 3);

        List<String> whitelist = new ArrayList<>(store.computeWhitelist());
        Collections.sort(whitelist);

        return new UiState(overview, maybeProxy, neverProxy, systemApps, whitelist,
                isScanning, scanError);
    }

    /** 对单栏列表应用搜索过滤与排序（原地修改）。tabIndex: 0=总览 1=需要代理 2=不需要代理 3=系统应用 */
    private void applyFilterAndSort(List<AppItem> list, int tabIndex) {
        String q = (tabIndex >= 0 && tabIndex < tabSearchQueries.length) ? tabSearchQueries[tabIndex] : null;
        if (q != null && !q.isEmpty()) {
            String lower = q.toLowerCase();
            list.removeIf(item ->
                    !item.name.toLowerCase().contains(lower)
                            && !item.packageName.toLowerCase().contains(lower));
        }
        switch (sortMode) {
            case BY_INSTALL_TIME_DESC:
                list.sort((a, b) -> Long.compare(b.firstInstallTime, a.firstInstallTime));
                break;
            case BY_INSTALL_TIME_ASC:
                list.sort((a, b) -> Long.compare(a.firstInstallTime, b.firstInstallTime));
                break;
            case BY_NAME:
            default:
                list.sort((a, b) -> {
                    int c = a.name.compareToIgnoreCase(b.name);
                    return c != 0 ? c : a.packageName.compareTo(b.packageName);
                });
                break;
        }
    }

    private void emitState(UiState state) {
        lastState = state;
        // 检查 listener 是否为 null：Activity 销毁后 listener 被置 null，
        // 此时不应再回调 UI（避免访问已销毁的 Activity）。
        Listener l = listener;
        if (l != null) {
            l.onStateChanged(state);
        }
    }

    /** 获取最近一次状态快照（可能为 null，表示尚未扫描）。 */
    public UiState getLastState() {
        return lastState;
    }

    // ------------------------------------------------------------------
    // 用户操作（UI 事件入口）
    // ------------------------------------------------------------------

    /**
     * 把应用从总览栏移入指定分类栏（分流操作）。
     *
     * <p>白名单持久化语义：任何分类移动（包括移回总览 UNCLASSIFIED）都保留
     * checked 与 whitelisted 状态——白名单独立于分类，只有用户通过「应用白名单」
     * 按钮显式设置/取消时才改变。本方法不做任何额外的勾选/白名单清除。
     */
    public void assignToCategory(List<String> packageNames, AppClassificationStore.Category category) {
        if (packageNames == null || packageNames.isEmpty() || category == null) {
            return;
        }
        Map<String, AppClassificationStore.Category> assignments = new HashMap<>();
        for (String pkg : packageNames) {
            assignments.put(pkg, category);
        }
        store.setCategoryBatch(assignments);
        selection.removeAll(packageNames);
        recomputeAndEmit();
    }

    /**
     * 把应用移回总览栏（撤销分类）。
     *
     * <p>白名单持久化语义：移回总览（UNCLASSIFIED）只改变分类，保留 checked 与
     * whitelisted 状态——白名单独立于分类，任何移动都不清除。
     */
    public void moveToOverview(List<String> packageNames) {
        assignToCategory(packageNames, AppClassificationStore.Category.UNCLASSIFIED);
    }

    /**
     * 「应用白名单」按钮：把当前栏中已勾选的应用加入白名单，未勾选的应用取消白名单。
     * 所有栏同一逻辑。白名单独立于分类，任何移动都不清除。
     * 注意：勾选状态是纯内存临时状态，白名单是持久化状态，两者独立。
     *
     * @param packageNames 当前栏中所有应用的包名列表
     * @param checkedPackages 当前栏中已勾选的应用包名集合（来自内存 checkedPackages）
     */
    public void applyWhitelistForTab(List<String> packageNames, Set<String> checkedPackages) {
        if (packageNames == null || packageNames.isEmpty()) {
            return;
        }
        Map<String, Boolean> whitelists = new HashMap<>();
        for (String pkg : packageNames) {
            boolean checked = checkedPackages != null && checkedPackages.contains(pkg);
            whitelists.put(pkg, checked);
        }
        store.setWhitelistedBatch(whitelists);
        recomputeAndEmit();
    }

    /**
     * 是否存在"需要恢复默认"的系统应用：
     * 扫描缓存中 system=true 但当前分类不是 SYSTEM（或无记录）的应用。
     * 用于 UI 层决定「恢复默认」按钮的启用/禁用状态。
     */
    public boolean hasSystemAppsNeedingReset() {
        Map<String, AppScanner.AppEntry> info = appInfoCache;
        if (info == null || info.isEmpty()) {
            return false;
        }
        Map<String, AppClassificationStore.AppRecord> records = store.getAllRecords();
        for (Map.Entry<String, AppScanner.AppEntry> e : info.entrySet()) {
            if (e.getValue() == null || !e.getValue().system) {
                continue;
            }
            AppClassificationStore.AppRecord rec = records.get(e.getKey());
            if (rec == null || rec.category != AppClassificationStore.Category.SYSTEM) {
                return true;
            }
        }
        return false;
    }

    /**
     * 把所有系统应用移回「系统应用」栏（恢复默认）。
     *
     * <p>判定依据：以当前扫描缓存中 {@link AppScanner.AppEntry#system} 为 true
     * 的应用集合为准（与 {@link AppScanner#isSystemApp} 的判定一致），
     * 把它们的分类统一重置为 {@link AppClassificationStore.Category#SYSTEM}。
     * 勾选状态保留（与分类栏之间移动的语义一致），仅重置分类归属。
     *
     * @return 本次被移回系统应用栏的应用数量（0 表示无需移动）
     */
    public int resetSystemAppsToDefault() {
        Map<String, AppScanner.AppEntry> info = appInfoCache;
        if (info == null || info.isEmpty()) {
            return 0;
        }
        List<String> systemPkgs = new ArrayList<>();
        for (Map.Entry<String, AppScanner.AppEntry> e : info.entrySet()) {
            if (e.getValue() != null && e.getValue().system) {
                systemPkgs.add(e.getKey());
            }
        }
        if (systemPkgs.isEmpty()) {
            return 0;
        }
        assignToCategory(systemPkgs, AppClassificationStore.Category.SYSTEM);
        return systemPkgs.size();
    }

    /** 切换单个应用的勾选状态（纯内存临时状态，不做任何持久化）。 */
    public void toggleChecked(String packageName) {
        if (packageName == null) {
            return;
        }
        synchronized (checkedPackages) {
            if (!checkedPackages.remove(packageName)) {
                checkedPackages.add(packageName);
            }
        }
        recomputeAndEmit();
    }

    /** 批量设置勾选状态（全选，纯内存临时状态，不做任何持久化）。 */
    public void setCheckedBatch(List<String> packageNames, boolean checked) {
        if (packageNames == null || packageNames.isEmpty()) {
            return;
        }
        synchronized (checkedPackages) {
            if (checked) {
                checkedPackages.addAll(packageNames);
            } else {
                checkedPackages.removeAll(packageNames);
            }
        }
        recomputeAndEmit();
    }

    /**
     * 反选：把给定包名列表中每个应用的勾选状态逐个取反（纯内存临时状态，不做任何持久化）。
     * 规则无条件成立：无论初始是全选、部分选中还是零个勾选，点击一次后都得到
     * 与之前完全互补的选择结果（原来勾选的变为不勾选，原来不勾选的变为勾选）。
     */
    public void invertCheckedForTab(List<String> packageNames) {
        if (packageNames == null || packageNames.isEmpty()) {
            return;
        }
        synchronized (checkedPackages) {
            for (String pkg : packageNames) {
                if (!checkedPackages.remove(pkg)) {
                    checkedPackages.add(pkg);
                }
            }
        }
        recomputeAndEmit();
    }

    /** 清空给定包名列表的勾选状态（「应用白名单」按钮处理后调用，纯内存临时状态）。 */
    public void clearCheckedForTab(List<String> packageNames) {
        if (packageNames == null || packageNames.isEmpty()) {
            return;
        }
        synchronized (checkedPackages) {
            checkedPackages.removeAll(packageNames);
        }
        recomputeAndEmit();
    }

    /** 清空所有勾选状态（退出界面时调用，确保重新进入时全部未勾选）。 */
    public void clearChecked() {
        checkedPackages.clear();
    }

    /** 判断某应用是否处于勾选状态（纯内存查询）。 */
    public boolean isChecked(String packageName) {
        synchronized (checkedPackages) {
            return checkedPackages.contains(packageName);
        }
    }

    /** 当前栏内全选/反选（UI 层传入当前栏的包名列表）。 */
    public void toggleSelectAll(List<String> packageNames, boolean selectAll) {
        if (selectAll) {
            selection.addAll(packageNames);
        } else {
            selection.removeAll(packageNames);
        }
    }

    /**
     * 反选：把给定包名列表中每个应用的选中状态逐个取反（总览栏多选用）。
     * 规则无条件成立：无论初始是全选、部分选中还是零个选中，点击一次后都得到
     * 与之前完全互补的选择结果（原来选中的变为不选中，原来不选中的变为选中）。
     */
    public void invertSelectionForTab(List<String> packageNames) {
        if (packageNames == null || packageNames.isEmpty()) {
            return;
        }
        synchronized (selection) {
            for (String pkg : packageNames) {
                if (!selection.remove(pkg)) {
                    selection.add(pkg);
                }
            }
        }
    }

    /**
     * 切换单个应用的选中状态（总览栏多选用）。
     * 直接操作内部 selection 集合（区别于 getSelection() 返回的防御性副本），
     * 修改后由 UI 层调用 updateSelectionUi()/notifyDataSetChanged() 刷新视觉。
     */
    public void toggleSelection(String packageName) {
        if (packageName == null) {
            return;
        }
        synchronized (selection) {
            if (!selection.remove(packageName)) {
                selection.add(packageName);
            }
        }
    }

    public Set<String> getSelection() {
        return new HashSet<>(selection);
    }

    public void clearSelection() {
        selection.clear();
    }

    /** 设置指定栏的搜索词（触发重新过滤）。tabIndex: 0=总览 1=需要代理 2=不需要代理 3=系统应用 */
    public void setSearchQueryForTab(int tabIndex, String query) {
        if (tabIndex < 0 || tabIndex >= tabSearchQueries.length) {
            return;
        }
        tabSearchQueries[tabIndex] = query == null ? "" : query.trim();
        recomputeAndEmit();
    }

    /** 设置排序方式（触发重新排序）。 */
    public void setSortMode(SortMode mode) {
        if (mode == null) {
            return;
        }
        this.sortMode = mode;
        recomputeAndEmit();
    }

    /**
     * 计算当前白名单并同步到代理层（Go 侧 SetProxyApps）。
     * 由 UI 层在"应用白名单"按钮点击时调用；返回白名单列表供日志/调试。
     *
     * 注意：如果全局代理开关开启，白名单为空列表（表示代理所有应用）。
     */
    public List<String> applyWhitelist() {
        UiState s = lastState;
        List<String> whitelist = s != null ? s.whitelist : new ArrayList<>(store.computeWhitelist());
        // 通过 JNI 桥接把白名单推送到 Go 侧（见 GoOutVpnService.setProxyApps）
        GoOutVpnService.setProxyApps(whitelist);
        return whitelist;
    }

    /**
     * 获取全局代理开关状态。
     * @return true = 全局代理（白名单为空），false = 白名单模式
     */
    public boolean isGlobalProxyEnabled() {
        return store.isGlobalProxyEnabled();
    }

    /**
     * 设置全局代理开关状态。
     * @param enabled true = 全局代理，false = 白名单模式
     */
    public void setGlobalProxyEnabled(boolean enabled) {
        store.setGlobalProxyEnabled(enabled);
        recomputeAndEmit();
    }


    private void recomputeAndEmit() {
        emitState(buildState(false, null));
    }

    /** 释放后台线程池（Activity/页面销毁时调用）。
     *  等待正在执行的扫描任务完成（最多 5 秒），避免 Activity 销毁后
     *  回调仍触发访问已销毁的 UI。 */
    public void shutdown() {
        scanExecutor.shutdown();
        try {
            if (!scanExecutor.awaitTermination(5, java.util.concurrent.TimeUnit.SECONDS)) {
                scanExecutor.shutdownNow();
            }
        } catch (InterruptedException e) {
            scanExecutor.shutdownNow();
            Thread.currentThread().interrupt();
        }
    }
}