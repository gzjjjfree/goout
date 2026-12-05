package com.gzjjjfree.goout;

import android.content.Context;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;

import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/**
 * 已安装应用扫描器。
 *
 * <p>职责：
 * <ul>
 *   <li>枚举全部已安装应用（含系统应用），排除 GoOut 自身（避免 VPN 流量循环）。</li>
 *   <li>系统应用判定：{@link ApplicationInfo#FLAG_SYSTEM} 或
 *       {@link ApplicationInfo#FLAG_UPDATED_SYSTEM_APP}（预装应用被更新后仍视为系统应用）。</li>
 *   <li>处理 Android 11+ 包可见性：清单已声明 QUERY_ALL_PACKAGES（见 AndroidManifest.xml
 *       与 release.yml 注入逻辑），getInstalledApplications 可返回全量列表；
 *       若权限被用户撤销，则退化为可见子集并记录日志。</li>
 *   <li>处理被禁用的应用：enabled=false 的应用仍列出但标记 disabled，
 *       UI 层可灰显；用户仍可对其归类（重新启用后生效）。</li>
 *   <li>多用户/工作资料（work profile）：getInstalledApplications 默认只返回
 *       当前用户（含工作资料若已启用）的可见应用；跨用户包名可能带 :user 后缀，
 *       此处按包名去重，保留首个出现的实例。</li>
 *   <li>第三方启动器/桌面组件类应用：不特殊处理——它们与普通应用同等对待，
 *       由用户自行决定是否放行（启动器本身通常不需要网络）。</li>
 * </ul>
 *
 * <p>输出 JSON 格式（与 Go 侧 GetInstalledApps 的 JNI 约定兼容，新增字段向后兼容）：
 * <pre>
 * [{"name":"应用名","package":"包名","system":true/false,"disabled":true/false,
 *   "firstInstall":1700000000000,"lastUpdate":1600000000000}, ...]
 * </pre>
 */
public final class AppScanner {

    /** 扫描结果条目。 */
    public static final class AppEntry {
        public final String name;
        public final String packageName;
        public final boolean system;
        public final boolean disabled;
        public final long firstInstallTime;
        public final long lastUpdateTime;

        public AppEntry(String name, String packageName, boolean system, boolean disabled,
                        long firstInstallTime, long lastUpdateTime) {
            this.name = name;
            this.packageName = packageName;
            this.system = system;
            this.disabled = disabled;
            this.firstInstallTime = firstInstallTime;
            this.lastUpdateTime = lastUpdateTime;
        }

        JSONObject toJson() throws JSONException {
            JSONObject o = new JSONObject();
            o.put("name", name);
            o.put("package", packageName);
            o.put("system", system);
            o.put("disabled", disabled);
            o.put("firstInstall", firstInstallTime);
            o.put("lastUpdate", lastUpdateTime);
            return o;
        }
    }

    private AppScanner() {
    }

    /**
     * 扫描全部已安装应用。
     *
     * @param context 应用上下文
     * @return 应用列表（已按名称排序，排除 GoOut 自身）；出错时返回空列表
     */
    public static List<AppEntry> scan(Context context) {
        if (context == null) {
            return Collections.emptyList();
        }
        try {
            PackageManager pm = context.getPackageManager();
            String selfPackage = context.getPackageName();

            // 0 标志位：返回全部已安装应用（含系统应用、被禁用应用）。
            // Android 11+ 依赖 QUERY_ALL_PACKAGES 权限保证全量可见。
            List<ApplicationInfo> apps = pm.getInstalledApplications(0);

            List<AppEntry> result = new ArrayList<>(apps.size());
            Set<String> seenPackages = new HashSet<>(apps.size());

            for (ApplicationInfo ai : apps) {
                if (ai == null || ai.packageName == null) {
                    continue;
                }
                // 排除 GoOut 自身：永远不进 VPN（避免流量循环），UI 也不显示
                if (ai.packageName.equals(selfPackage)) {
                    continue;
                }
                // 多用户/工作资料去重：同一包名只保留首个实例
                if (!seenPackages.add(ai.packageName)) {
                    continue;
                }

                String label;
                try {
                    label = pm.getApplicationLabel(ai).toString();
                } catch (Throwable t) {
                    label = ai.packageName;
                }
                if (label == null || label.trim().isEmpty()) {
                    label = ai.packageName;
                }

                boolean isSystem = isSystemApp(ai);
                boolean disabled = isDisabled(pm, ai.packageName);

                // firstInstallTime/lastUpdateTime 是 API 9+ 的公开字段，
                // 但部分 ROM 的 ApplicationInfo 子类可能未填充，用 PackageInfo 兜底
                long firstInstall = 0L;
                long lastUpdate = 0L;
                try {
                    android.content.pm.PackageInfo pi = pm.getPackageInfo(ai.packageName, 0);
                    if (pi != null) {
                        firstInstall = pi.firstInstallTime;
                        lastUpdate = pi.lastUpdateTime;
                    }
                } catch (Throwable ignored) {
                    // 获取失败时保持 0，不影响列表展示
                }

                result.add(new AppEntry(
                        label,
                        ai.packageName,
                        isSystem,
                        disabled,
                        firstInstall,
                        lastUpdate));
            }

            // 按应用名排序（不区分大小写），名称相同时按包名排序保证稳定性
            result.sort((a, b) -> {
                int c = a.name.compareToIgnoreCase(b.name);
                if (c != 0) {
                    return c;
                }
                return a.packageName.compareTo(b.packageName);
            });

            return result;
        } catch (Throwable t) {
            android.util.Log.e("AppScanner", "scan error", t);
            return Collections.emptyList();
        }
    }

    /**
     * 系统应用判定。
     *
     * <p>规则：
     * <ul>
     *   <li>FLAG_SYSTEM：预装在 /system 分区的应用。</li>
     *   <li>FLAG_UPDATED_SYSTEM_APP：预装应用被更新（更新后 flags 会带上此标志，
     *       且 FLAG_SYSTEM 通常仍保留；两者取并集确保"预装被更新"仍归系统应用）。</li>
     *   <li>FLAG_UPDATED_SYSTEM_APP 单独出现的情况（极少数 ROM 更新后清除 FLAG_SYSTEM）
     *       也视为系统应用。</li>
     * </ul>
     *
     * <p>注意：不使用 FLAG_HAS_CODE 等启发式标志，避免把第三方应用误判为系统应用。
     */
    public static boolean isSystemApp(ApplicationInfo ai) {
        if (ai == null) {
            return false;
        }
        return (ai.flags & ApplicationInfo.FLAG_SYSTEM) != 0
                || (ai.flags & ApplicationInfo.FLAG_UPDATED_SYSTEM_APP) != 0;
    }

    /**
     * 应用是否被用户禁用。
     * 兼容三种状态：默认启用、组件级禁用、用户级禁用。
     */
    private static boolean isDisabled(PackageManager pm, String packageName) {
        try {
            int setting = pm.getApplicationEnabledSetting(packageName);
            return setting == PackageManager.COMPONENT_ENABLED_STATE_DISABLED
                    || setting == PackageManager.COMPONENT_ENABLED_STATE_DISABLED_USER;
        } catch (Throwable t) {
            return false;
        }
    }

    /**
     * 把扫描结果序列化为 JSON 字符串（供 Go 侧 JNI 调用，或调试用）。
     */
    public static String toJsonString(List<AppEntry> apps) {
        if (apps == null || apps.isEmpty()) {
            return "[]";
        }
        StringBuilder sb = new StringBuilder("[");
        boolean first = true;
        for (AppEntry e : apps) {
            try {
                if (!first) {
                    sb.append(",");
                }
                first = false;
                sb.append(e.toJson());
            } catch (JSONException ex) {
                // 单条失败跳过
            }
        }
        sb.append("]");
        return sb.toString();
    }

    /**
     * 从扫描结果中提取包名集合（供 AppClassificationStore.syncAfterScan 使用）。
     */
    public static Set<String> extractPackageNames(List<AppEntry> apps) {
        if (apps == null) {
            return Collections.emptySet();
        }
        Set<String> set = new HashSet<>(apps.size());
        for (AppEntry e : apps) {
            set.add(e.packageName);
        }
        return set;
    }

    /**
     * 从扫描结果中提取系统应用包名集合。
     */
    public static Set<String> extractSystemPackageNames(List<AppEntry> apps) {
        if (apps == null) {
            return Collections.emptySet();
        }
        Set<String> set = new HashSet<>();
        for (AppEntry e : apps) {
            if (e.system) {
                set.add(e.packageName);
            }
        }
        return set;
    }
}