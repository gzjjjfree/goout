package com.gzjjjfree.goout;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;

/**
 * 应用分类与白名单状态的持久化存储（SharedPreferences + JSON）。
 *
 * <p>数据模型：
 * <pre>
 * {
 *   "version": 2,
 *   "apps": {
 *     "com.example.app": {
 *       "category": "MAYBE_PROXY",   // UNCLASSIFIED | MAYBE_PROXY | NEVER_PROXY | SYSTEM
 *       "checked": true,             // 当前栏的临时勾选状态（不等于白名单）
 *       "whitelisted": true,         // 是否进入代理白名单（独立于分类，任何移动都不清除）
 *       "firstSeen": 1700000000000,  // 首次发现时间（毫秒）
 *       "lastSeen": 1700000000000    // 最近一次扫描时间（毫秒）
 *     }
 *   }
 * }
 * </pre>
 *
 * <p>设计要点：
 * <ul>
 *   <li>键为包名，值为分类枚举 + 勾选布尔状态 + 白名单布尔状态，进程/应用/系统重启后不丢失。</li>
 *   <li>白名单语义：最终生效的代理白名单 = 所有 whitelisted=true 的应用包名并集。
 *       白名单独立于分类，任何分类移动都不清除白名单状态。</li>
 *   <li>分类互斥：一个应用同一时刻只能属于一个分类（category 字段单值），
 *       从分类栏"移回总览"即把 category 置为 UNCLASSIFIED，但保留 checked 与 whitelisted。</li>
 *   <li>勾选（checked）只是当前栏的临时选中状态，不等于白名单；
 *       白名单（whitelisted）由「应用白名单」按钮显式设置。</li>
 *   <li>系统应用初始默认归入 SYSTEM 栏（第四栏）；分类互斥：每个应用只归属一个
 *       分类、只出现在一个分栏中（总览栏仅显示 UNCLASSIFIED 的未归类应用）。</li>
 *   <li>卸载清理：{@link #pruneMissingApps(Set)} 在每次扫描后调用，删除已卸载应用的残留记录。</li>
 *   <li>使用 SharedPreferences 而非 Room：本应用数据量小（数百条），
 *       无需 SQL 查询能力，SharedPreferences 更轻量且无额外依赖
 *       （当前 APK 构建流程仅合并单个 classes.dex，引入 Room 会显著增加构建复杂度）。</li>
 * </ul>
 */
public final class AppClassificationStore {

    /** 分类枚举。与 UI 四栏一一对应（分类互斥：每个应用只归属一个分类，只出现在一个分栏）。 */
    public enum Category {
        /** 总览栏：未分类的应用（总览栏仅显示此分类的应用；此分类表示"未归类"）。 */
        UNCLASSIFIED("UNCLASSIFIED"),
        /** 第二栏：可能会进入代理（用户判断可能走代理的应用）。 */
        MAYBE_PROXY("MAYBE_PROXY"),
        /** 第三栏：不可能进入代理（用户判断不走代理的应用；勾选仍进白名单，见类注释）。 */
        NEVER_PROXY("NEVER_PROXY"),
        /** 第四栏：系统应用（初始默认归入此栏，默认未勾选）。 */
        SYSTEM("SYSTEM");

        private final String value;

        Category(String value) {
            this.value = value;
        }

        public String getValue() {
            return value;
        }

        public static Category fromValue(String value) {
            if (value == null) {
                return UNCLASSIFIED;
            }
            for (Category c : values()) {
                if (c.value.equals(value)) {
                    return c;
                }
            }
            return UNCLASSIFIED;
        }
    }

    /** 单个应用的分类记录。 */
    public static final class AppRecord {
        public Category category;
        /** 当前栏的临时勾选状态（不等于白名单，与白名单显示无关）。 */
        public boolean checked;
        /** 是否进入代理白名单（独立于分类与勾选，任何移动都不清除；UI 仅以底色标识）。 */
        public boolean whitelisted;
        public long firstSeen;
        public long lastSeen;

        public AppRecord(Category category, boolean checked, boolean whitelisted, long firstSeen, long lastSeen) {
            this.category = category == null ? Category.UNCLASSIFIED : category;
            this.checked = checked;
            this.whitelisted = whitelisted;
            this.firstSeen = firstSeen;
            this.lastSeen = lastSeen;
        }

        JSONObject toJson() throws JSONException {
            JSONObject o = new JSONObject();
            o.put("category", category.getValue());
            o.put("checked", checked);
            o.put("whitelisted", whitelisted);
            o.put("firstSeen", firstSeen);
            o.put("lastSeen", lastSeen);
            return o;
        }

        static AppRecord fromJson(JSONObject o) {
            Category c = Category.fromValue(o.optString("category", null));
            boolean checked = o.optBoolean("checked", false);
            boolean whitelisted = o.optBoolean("whitelisted", false);
            long firstSeen = o.optLong("firstSeen", 0L);
            long lastSeen = o.optLong("lastSeen", 0L);
            return new AppRecord(c, checked, whitelisted, firstSeen, lastSeen);
        }
    }

    private static final String PREFS_NAME = "goout_app_classification";
    private static final String KEY_DATA = "classification_data";
    private static final String KEY_GLOBAL_PROXY = "global_proxy_enabled";
    private static final int DATA_VERSION = 2;

    private static final Object LOCK = new Object();
    private static volatile AppClassificationStore sInstance;

    private final SharedPreferences prefs;
    // 内存缓存：包名 -> 记录。避免每次读取都解析 JSON。
    private final Map<String, AppRecord> cache = new HashMap<>();
    private boolean cacheLoaded = false;
    // 全局代理开关：true = 全局代理（白名单为空），false = 白名单模式（只代理 whitelisted=true 的应用）
    private boolean globalProxyEnabled = false;

    private AppClassificationStore(Context context) {
        Context appContext = context.getApplicationContext();
        this.prefs = appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE);
    }

    public static AppClassificationStore getInstance(Context context) {
        if (sInstance == null) {
            synchronized (LOCK) {
                if (sInstance == null) {
                    sInstance = new AppClassificationStore(context.getApplicationContext());
                }
            }
        }
        return sInstance;
    }

    // ------------------------------------------------------------------
    // 读取
    // ------------------------------------------------------------------

    /** 获取单个应用的记录；不存在时返回 null（不写入）。 */
    public AppRecord getRecord(String packageName) {
        if (packageName == null) {
            return null;
        }
        ensureLoaded();
        synchronized (LOCK) {
            AppRecord r = cache.get(packageName);
            return r == null ? null : copyOf(r);
        }
    }

    /** 获取全部记录（只读快照）。 */
    public Map<String, AppRecord> getAllRecords() {
        ensureLoaded();
        synchronized (LOCK) {
            Map<String, AppRecord> result = new HashMap<>(cache.size());
            for (Map.Entry<String, AppRecord> e : cache.entrySet()) {
                result.put(e.getKey(), copyOf(e.getValue()));
            }
            return result;
        }
    }

    /**
     * 计算最终生效的代理白名单：
     * - 如果全局代理开关开启（globalProxyEnabled=true），返回空集合（表示代理所有应用）
     * - 否则，返回所有 whitelisted=true 的应用包名并集。
     * 白名单独立于分类，任何分类移动都不清除白名单状态。
     */
    public Set<String> computeWhitelist() {
        ensureLoaded();
        synchronized (LOCK) {
            // 全局代理模式：返回空集合，表示代理所有应用
            if (globalProxyEnabled) {
                return Collections.emptySet();
            }
            Set<String> whitelist = new HashSet<>();
            for (Map.Entry<String, AppRecord> e : cache.entrySet()) {
                AppRecord r = e.getValue();
                if (r == null || !r.whitelisted) {
                    continue;
                }
                whitelist.add(e.getKey());
            }
            return whitelist;
        }
    }

    // ------------------------------------------------------------------
    // 写入（单条）
    // ------------------------------------------------------------------

    /**
     * 设置应用的分类。分类互斥：设置新分类会覆盖旧分类。
     * 任何分类移动（包括移回总览 UNCLASSIFIED）都保留 checked 与 whitelisted 状态——
     * 白名单是长期生效的配置，只有用户通过「应用白名单」按钮显式设置/取消时才改变。
     */
    public void setCategory(String packageName, Category category) {
        if (packageName == null || category == null) {
            return;
        }
        synchronized (LOCK) {
            ensureLoaded();
            long now = System.currentTimeMillis();
            AppRecord r = cache.get(packageName);
            if (r == null) {
                r = new AppRecord(category, false, false, now, now);
            } else {
                r.category = category;
                r.lastSeen = now;
                // 注意：任何分类移动都不清除 checked 与 whitelisted，
                // 保留白名单状态（白名单独立于分类，任何移动都不清除）。
            }
            cache.put(packageName, r);
            persistLocked();
        }
    }

    /**
     * 设置应用的勾选状态（当前栏的临时选中状态，不等于白名单）。
     * 对所有分类的应用都有效（包括 UNCLASSIFIED 总览栏）。
     */
    public void setChecked(String packageName, boolean checked) {
        if (packageName == null) {
            return;
        }
        synchronized (LOCK) {
            ensureLoaded();
            AppRecord r = cache.get(packageName);
            if (r == null) {
                // 未分类应用不允许勾选（防御性处理：静默忽略）
                return;
            }
            r.checked = checked;
            r.lastSeen = System.currentTimeMillis();
            cache.put(packageName, r);
            persistLocked();
        }
    }

    /** 批量设置勾选状态（全选/反选/批量分类时使用）。 */
    public void setCheckedBatch(Map<String, Boolean> checks) {
        if (checks == null || checks.isEmpty()) {
            return;
        }
        synchronized (LOCK) {
            ensureLoaded();
            long now = System.currentTimeMillis();
            for (Map.Entry<String, Boolean> e : checks.entrySet()) {
                AppRecord r = cache.get(e.getKey());
                if (r == null) {
                    continue;
                }
                r.checked = Boolean.TRUE.equals(e.getValue());
                r.lastSeen = now;
            }
            persistLocked();
        }
    }

    /**
     * 设置应用的白名单状态（独立于分类，任何移动都不清除）。
     * 由「应用白名单」按钮显式调用。
     */
    public void setWhitelisted(String packageName, boolean whitelisted) {
        if (packageName == null) {
            return;
        }
        synchronized (LOCK) {
            ensureLoaded();
            AppRecord r = cache.get(packageName);
            if (r == null) {
                return;
            }
            r.whitelisted = whitelisted;
            r.lastSeen = System.currentTimeMillis();
            cache.put(packageName, r);
            persistLocked();
        }
    }

    /** 批量设置白名单状态（「应用白名单」按钮批量操作时使用）。 */
    public void setWhitelistedBatch(Map<String, Boolean> whitelists) {
        if (whitelists == null || whitelists.isEmpty()) {
            return;
        }
        synchronized (LOCK) {
            ensureLoaded();
            long now = System.currentTimeMillis();
            for (Map.Entry<String, Boolean> e : whitelists.entrySet()) {
                AppRecord r = cache.get(e.getKey());
                if (r == null) {
                    continue;
                }
                r.whitelisted = Boolean.TRUE.equals(e.getValue());
                r.lastSeen = now;
            }
            persistLocked();
        }
    }

    /**
     * 批量把应用移入指定分类（总览栏分流操作）。
     * 任何分类移动都保留 checked 与 whitelisted 状态。
     */
    public void setCategoryBatch(Map<String, Category> assignments) {
        if (assignments == null || assignments.isEmpty()) {
            return;
        }
        synchronized (LOCK) {
            ensureLoaded();
            long now = System.currentTimeMillis();
            for (Map.Entry<String, Category> e : assignments.entrySet()) {
                String pkg = e.getKey();
                Category cat = e.getValue();
                if (pkg == null || cat == null) {
                    continue;
                }
                AppRecord r = cache.get(pkg);
                if (r == null) {
                    r = new AppRecord(cat, false, false, now, now);
                } else {
                    r.category = cat;
                    r.lastSeen = now;
                    // 注意：任何分类移动都不清除 checked 与 whitelisted
                }
                cache.put(pkg, r);
            }
            persistLocked();
        }
    }

    // ------------------------------------------------------------------
    // 扫描同步
    // ------------------------------------------------------------------

    /**
     * 扫描后同步：
     * <ol>
     *   <li>新安装的应用自动以 UNCLASSIFIED 出现（调用方负责把新包加入缓存）。</li>
     *   <li>已卸载的应用删除残留记录（{@code installedPackages} 为当前已安装集合）。</li>
     *   <li>刷新所有现存记录的 lastSeen。</li>
     * </ol>
     *
     * @param installedPackages 当前设备上已安装的全部包名（含系统应用，不含 GoOut 自身）
     * @param systemPackages    其中被判定为系统应用的包名子集
     * @return 本次扫描中"新出现"的包名集合（之前无记录），供 UI 提示
     */
    public Set<String> syncAfterScan(Set<String> installedPackages, Set<String> systemPackages) {
        if (installedPackages == null) {
            return Collections.emptySet();
        }
        synchronized (LOCK) {
            ensureLoaded();
            long now = System.currentTimeMillis();
            Set<String> newlySeen = new HashSet<>();

            // 1. 新应用登记 + 刷新 lastSeen
            for (String pkg : installedPackages) {
                if (pkg == null) {
                    continue;
                }
                AppRecord r = cache.get(pkg);
                if (r == null) {
                    // 系统应用初始默认归入 SYSTEM 栏（第四栏，未勾选）；
                    // 普通应用归入 UNCLASSIFIED（总览栏）。分类互斥：
                    // 此分类决定应用归属的唯一分栏，应用只出现在该分栏中。
                    Category initial = (systemPackages != null && systemPackages.contains(pkg))
                            ? Category.SYSTEM : Category.UNCLASSIFIED;
                    cache.put(pkg, new AppRecord(initial, false, false, now, now));
                    newlySeen.add(pkg);
                } else {
                    r.lastSeen = now;
                    // 系统应用标志变化时（如被更新为普通应用）不自动改分类，
                    // 尊重用户已有归类；仅新应用才按系统标志初始化。
                }
            }

            // 2. 卸载清理：删除不在已安装集合中的记录
            cache.keySet().removeIf(pkg -> !installedPackages.contains(pkg));

            persistLocked();
            return newlySeen;
        }
    }

    /** 删除单个应用的记录（应用卸载时调用）。 */
    public void removeApp(String packageName) {
        if (packageName == null) {
            return;
        }
        synchronized (LOCK) {
            ensureLoaded();
            if (cache.remove(packageName) != null) {
                persistLocked();
            }
        }
    }

    /** 清空全部记录（"恢复默认"时使用）。 */
    public void clearAll() {
        synchronized (LOCK) {
            ensureLoaded();
            cache.clear();
            persistLocked();
        }
    }

    // ------------------------------------------------------------------
    // 全局代理设置
    // ------------------------------------------------------------------

    /**
     * 获取全局代理开关状态。
     * true = 全局代理（白名单为空，代理所有应用）
     * false = 白名单模式（只代理 whitelisted=true 的应用）
     */
    public boolean isGlobalProxyEnabled() {
        ensureLoaded();
        synchronized (LOCK) {
            return globalProxyEnabled;
        }
    }

    /**
     * 设置全局代理开关状态。
     * @param enabled true = 全局代理（白名单为空），false = 白名单模式（只代理 whitelisted=true 的应用）
     */
    public void setGlobalProxyEnabled(boolean enabled) {
        synchronized (LOCK) {
            ensureLoaded();
            this.globalProxyEnabled = enabled;
            prefs.edit().putBoolean(KEY_GLOBAL_PROXY, enabled).apply();
        }
    }

    // ------------------------------------------------------------------
    // 内部
    // ------------------------------------------------------------------

    private void ensureLoaded() {
        if (cacheLoaded) {
            return;
        }
        synchronized (LOCK) {
            if (cacheLoaded) {
                return;
            }
            cache.clear();
            // 加载全局代理设置
            globalProxyEnabled = prefs.getBoolean(KEY_GLOBAL_PROXY, false);
            String raw = prefs.getString(KEY_DATA, null);
            if (raw != null) {
                try {
                    JSONObject root = new JSONObject(raw);
                    int version = root.optInt("version", 0);
                    JSONObject apps = root.optJSONObject("apps");
                    if (apps != null) {
                        // 注意：org.json 的 keySet() 在 Android 平台不可用，
                        // 必须用 keys() 迭代器遍历
                        java.util.Iterator<String> it = apps.keys();
                        while (it.hasNext()) {
                            String key = it.next();
                            try {
                                cache.put(key, AppRecord.fromJson(apps.getJSONObject(key)));
                            } catch (JSONException ignored) {
                                // 单条记录损坏时跳过，不影响整体加载
                            }
                        }
                    }
                    if (version != DATA_VERSION) {
                        // 版本升级策略：当前仅 v1，未来版本可在此做迁移
                    }
                } catch (JSONException e) {
                    // 数据损坏：回退为空存储（用户归类丢失属于可接受降级，
                    // 因为分类状态是用户偏好而非关键数据）
                    cache.clear();
                }
            }
            cacheLoaded = true;
        }
    }

    private void persistLocked() {
        try {
            JSONObject root = new JSONObject();
            root.put("version", DATA_VERSION);
            JSONObject apps = new JSONObject();
            for (Map.Entry<String, AppRecord> e : cache.entrySet()) {
                apps.put(e.getKey(), e.getValue().toJson());
            }
            root.put("apps", apps);
            prefs.edit().putString(KEY_DATA, root.toString()).apply();
        } catch (JSONException e) {
            // 理论上不会发生（JSONObject.put 对 String/boolean/long 不会抛异常）
            throw new IllegalStateException("Failed to serialize classification data", e);
        }
    }

    private static AppRecord copyOf(AppRecord r) {
        return new AppRecord(r.category, r.checked, r.whitelisted, r.firstSeen, r.lastSeen);
    }
}