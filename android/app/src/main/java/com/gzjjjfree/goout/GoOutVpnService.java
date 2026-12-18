package com.gzjjjfree.goout;

import android.app.Activity;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.VpnService;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.util.Log;
import java.io.IOException;
import java.util.ArrayList;
import java.util.List;
import java.util.Set;

/**
 * Android VpnService 宿主：负责调起系统 VPN、建立 TUN 接口，
 * 支持按 APP 包名指定进入代理的应用（白名单模式），并通过 JNI 把真实 fd 传回 Go 侧。
 *
 * 前台服务化：onStartCommand 在 establish() 之前调用 startForeground 并持有常驻通知，
 * 否则 Android 8+ 后台限制与国产 ROM 省电策略会在息屏后杀掉进程，导致 TUN 消失、
 * 连接中断（表现为息屏后偶发 TCP 错误）。前台提升失败时仍继续建立 VPN（降级运行），
 * 不阻断主流程。
 */
public class GoOutVpnService extends VpnService {
    private static final String TAG = "GoOutVpnService";
    public static final int REQUEST_VPN_PERMISSION = 0x1001;

    // 前台服务常驻通知：固定渠道 ID 与通知 ID，避免重复创建/ID 冲突。
    private static final String FGS_CHANNEL_ID = "goout_vpn_service";
    private static final int FGS_NOTIFICATION_ID = 0x6E01;

    private ParcelFileDescriptor mInterface;
    // establish() 后保存的隧道 fd：隧道存活期间重复收到启动请求时，
    // 用该 fd 重新交付给 Go 侧（见 startVpn），避免双端状态失配。closeInterface 时复位。
    private int mFd = -1;
    private static volatile GoOutVpnService sInstance;
    // 前台提升幂等标记：同一实例生命周期内只提升一次，防止重复 startForeground。
    private boolean mForegroundPromoted = false;
    // 通知渠道进程级幂等标记（API 26+）：创建失败时保持 false，下次启动自动重试。
    private static volatile boolean sNotificationChannelCreated = false;

    // 需要进入代理（VPN）的 APP 包名列表（例如 "com.tencent.mm"）。
    // 通过 setProxyApps 设置，在 startVpn 中循环调用 addAllowedApplication。
    // 列表为空时表示代理全部应用（不限制）。
    // 注意：白名单变更不会自动重建 TUN（Android VpnService 的 allowedApplications
    // 在 establish() 时固定），需用户停止并重启 VPN 后生效（见设计文档 §5.2）。
    // volatile 保证 JNI 调用（非主线程）与主线程之间的可见性。
    private static volatile List<String> proxyApps = new ArrayList<>();

    // 看门狗：隧道存活轮询（5s）。Java 侧是隧道事实来源，检测到死亡即主动通知 Go 侧
    // 同步清理（notifyServiceDestroyed），消除"应用显示已启动但系统无图标/代理黑洞"的
    // 窗口期——Go 侧 active 状态由此跟随系统真实状态收敛。
    private static final long WATCHDOG_INTERVAL_MS = 5000;
    private final Handler watchdogHandler = new Handler(Looper.getMainLooper());
    private final Runnable watchdogTask = new Runnable() {
        @Override
        public void run() {
            if (mInterface != null) {
                if (!isTunnelAlive()) {
                    Log.w(TAG, "watchdog: tunnel died without callback, syncing cleanup to Go side");
                    notifyServiceDestroyed();
                    demoteFromForeground();
                    closeInterface();
                    unregisterNetworkCallback();
                    stopSelf();
                    return;
                }
            }
            watchdogHandler.postDelayed(this, WATCHDOG_INTERVAL_MS);
        }
    };

    // 默认网络监听：Wi-Fi↔蜂窝切换可观测性（onAvailable/onLost → Go 侧日志）。
    private ConnectivityManager connectivityManager;
    private ConnectivityManager.NetworkCallback networkCallback;

    static {
        try {
            System.loadLibrary("GoOut");
        } catch (Throwable t) {
            Log.e(TAG, "Failed to load native library GoOut in static block", t);
        }
    }

    public GoOutVpnService() {
        try {
            System.loadLibrary("GoOut");
        } catch (Throwable t) {
            Log.e(TAG, "Failed to load native library GoOut in constructor", t);
        }
    }

    public static GoOutVpnService getInstance() {
        return sInstance;
    }

    /**
     * 设置需要进入代理（VPN）的 APP 包名列表（例如 "com.tencent.mm"）。
     * 只有列表中的应用流量才会经过 TUN 接口（tun2socks/v2ray），
     * 其余应用流量绕过 VPN 直连。
     *
     * 注意：列表为空时表示代理全部应用（全局代理模式）。
     * 这是由 AppClassificationStore 的全局代理开关控制的：
     * - 全局代理开启：白名单为空，代理所有应用
     * - 全局代理关闭：白名单为勾选的应用包名列表
     */
    public static void setProxyApps(List<String> packageNames) {
        if (packageNames == null || packageNames.isEmpty()) {
            proxyApps = new ArrayList<>();
            return;
        }
        List<String> normalized = new ArrayList<>();
        for (String item : packageNames) {
            if (item == null) {
                continue;
            }
            String trimmed = item.trim();
            if (trimmed.isEmpty()) {
                continue;
            }
            normalized.add(trimmed);
        }
        proxyApps = normalized;
        Log.i(TAG, "setProxyApps: " + proxyApps);
    }

    /**
     * 获取持久化的代理白名单（JSON 数组字符串，如 ["com.tencent.mm", ...]）。
     * 白名单语义：AppClassificationStore 中三个分类栏（MAYBE_PROXY / NEVER_PROXY / SYSTEM）
     * 里所有 checked=true 的应用包名并集。供 Go 侧在 VPN 启动前读取并调用 setProxyApps。
     */
    public static String getProxyAppsJson(Context context) {
        if (context == null) {
            return "[]";
        }
        try {
            java.util.Set<String> whitelist = AppClassificationStore.getInstance(context).computeWhitelist();
            StringBuilder sb = new StringBuilder("[");
            boolean first = true;
            for (String pkg : whitelist) {
                if (!first) {
                    sb.append(",");
                }
                first = false;
                sb.append("\"").append(escapeJson(pkg)).append("\"");
            }
            sb.append("]");
            return sb.toString();
        } catch (Throwable t) {
            Log.e(TAG, "getProxyAppsJson error", t);
            return "[]";
        }
    }

    /**
     * 打开「按应用包名配置代理」的四栏设置界面。
     * 由 Go/Fyne 侧通过 JNI 调用（见 service/vpn_android.go 的 androidOpenAppClassification）。
     */
    public static void openAppClassification(Context context) {
        if (context == null) {
            Log.e(TAG, "openAppClassification: context is null");
            return;
        }
        try {
            Intent intent = new Intent(context, AppClassificationActivity.class);
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            context.startActivity(intent);
        } catch (Throwable t) {
            Log.e(TAG, "openAppClassification error", t);
        }
    }

    /**
     * 获取已安装应用列表，返回 JSON 字符串。
     * 格式: [{"name":"应用名","package":"包名","system":true/false}, ...]
     * 返回所有已安装的应用（含系统应用），仅排除本应用（GoOut 自身）。
     */
    public static String getInstalledApps(Context context) {
        if (context == null) {
            return "[]";
        }
        try {
            android.content.pm.PackageManager pm = context.getPackageManager();
            android.content.pm.ApplicationInfo ai = context.getApplicationInfo();
            String selfPackage = ai != null ? ai.packageName : "com.gzjjjfree.goout";
            List<android.content.pm.ApplicationInfo> apps = pm.getInstalledApplications(0);
            StringBuilder json = new StringBuilder("[");
            boolean first = true;
            for (android.content.pm.ApplicationInfo app : apps) {
                if (app == null || app.packageName == null) continue;
                // 仅排除本应用：GoOut 自身永远不进 VPN（避免 VPN 流量循环），UI 中也不显示
                if (app.packageName.equals(selfPackage)) continue;
                String label = "";
                try {
                    label = pm.getApplicationLabel(app).toString();
                } catch (Throwable t) {
                    label = app.packageName;
                }
                if (label == null || label.trim().isEmpty()) label = app.packageName;
                boolean isSystem = (app.flags & android.content.pm.ApplicationInfo.FLAG_SYSTEM) != 0;
                if (!first) json.append(",");
                first = false;
                json.append("{\"name\":\"").append(escapeJson(label)).append("\",\"package\":\"").append(escapeJson(app.packageName)).append("\",\"system\":").append(isSystem ? "true" : "false").append("}");
            }
            json.append("]");
            return json.toString();
        } catch (Throwable t) {
            Log.e(TAG, "getInstalledApps error", t);
            return "[]";
        }
    }

    /**
     * 将字符串转义为合法 JSON 字符串内容（不含外层引号）。
     * JSON 规范禁止裸控制字符（U+0000..U+001F）出现在字符串中，必须转义：
     * - "\ → \"，\ → \\；
     * - \n/\r/\t/\b/\f 用标准短别名；
     * - 其余控制字符输出 \\uXXXX。
     * 非 ASCII 可打印字符保持原样。
     */
    private static String escapeJson(String s) {
        if (s == null) return "";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x20) {
                switch (c) {
                    case '\n': sb.append("\\n"); break;
                    case '\r': sb.append("\\r"); break;
                    case '\t': sb.append("\\t"); break;
                    case '\b': sb.append("\\b"); break;
                    case '\f': sb.append("\\f"); break;
                    default:
                        sb.append("\\u");
                        for (int shift = 12; shift >= 0; shift -= 4) {
                            sb.append(Character.forDigit((c >> shift) & 0xF, 16));
                        }
                }
            } else if (c == '"') {
                sb.append("\\\"");
            } else if (c == '\\') {
                sb.append("\\\\");
            } else {
                sb.append(c);
            }
        }
        return sb.toString();
    }

    public static boolean isPermissionGranted(Context context) {
        if (context == null) {
            return false;
        }
        try {
            return VpnService.prepare(context) == null;
        } catch (Throwable t) {
            Log.e(TAG, "isPermissionGranted error", t);
            return false;
        }
    }

    /**
     * 检查授权状态并返回结果。
     * 返回 true 表示已授权（可直接启动 VPN）；
     * 返回 false 表示未授权（需弹窗，由调用方处理）。
     */
    public static boolean checkPermission(Context context) {
        return isPermissionGranted(context);
    }

    public static void startVpnService(Context context, String socksAddr) {
        if (context == null) {
            Log.e(TAG, "startVpnService: context is null");
            nativeOnVpnPermissionDenied();
            return;
        }

        Context appContext = context.getApplicationContext() != null ? context.getApplicationContext() : context;

        // 电池优化豁免：国产 ROM 息屏杀进程的头号原因。每进程仅请求一次（SharedPreferences
        // 持久化），非阻塞——用户拒绝不影响 VPN 建立；前台服务 + 看门狗仍提供基础保活。
        requestBatteryExemptionOnce(appContext);

        Intent prepareIntent;
        try {
            prepareIntent = VpnService.prepare(appContext);
        } catch (Throwable t) {
            Log.e(TAG, "VpnService.prepare failed", t);
            nativeOnVpnPermissionDenied();
            return;
        }

        if (prepareIntent != null) {
            Log.i(TAG, "VPN permission intent required, context=" + context.getClass().getName());
            Activity act = GoOutActivity.getInstance();
            if (act == null && context instanceof Activity) {
                act = (Activity) context;
            }
            try {
                if (act != null && !act.isFinishing() && !act.isDestroyed()) {
                    act.startActivityForResult(prepareIntent, REQUEST_VPN_PERMISSION);
                    Log.i(TAG, "VPN permission intent launched via Activity.startActivityForResult");
                } else {
                    prepareIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
                    context.startActivity(prepareIntent);
                    Log.i(TAG, "VPN permission intent launched via Context.startActivity(NEW_TASK)");
                }
            } catch (Throwable t) {
                Log.e(TAG, "Failed to start VPN permission activity", t);
                nativeOnVpnPermissionDenied();
            }
        } else {
            Log.i(TAG, "VPN permission already granted, starting GoOutVpnService");
            startServiceInternal(appContext);
        }
    }

    public static void onVpnPermissionResult(Context context, int requestCode, int resultCode) {
        if (requestCode != REQUEST_VPN_PERMISSION) {
            return;
        }
        if (resultCode == Activity.RESULT_OK) {
            Log.i(TAG, "VPN permission granted by user, starting GoOutVpnService");
            startServiceInternal(context);
        } else {
            Log.w(TAG, "VPN permission denied or cancelled, resultCode=" + resultCode);
            nativeOnVpnPermissionDenied();
        }
    }

    public static void stopVpnService(Context context) {
        if (context == null) {
            Log.e(TAG, "stopVpnService: context is null");
            return;
        }
        try {
            Intent intent = new Intent(context, GoOutVpnService.class);
            intent.setAction("STOP");
            context.startService(intent);
        } catch (Throwable t) {
            Log.e(TAG, "Failed to stop VPN service", t);
        }
    }

    private static void startServiceInternal(Context context) {
        if (context == null) {
            return;
        }
        Intent intent = new Intent(context, GoOutVpnService.class);
        try {
            ComponentName cn = context.startService(intent);
            Log.i(TAG, "startService called, ComponentName=" + cn);
        } catch (Throwable t) {
            Log.e(TAG, "Failed to start GoOutVpnService", t);
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        sInstance = this;
        Log.i(TAG, "onCreate: GoOutVpnService created");
        registerNetworkCallback();
    }

    /**
     * 当系统移除任务栈（如"清除应用"/"全部清除"）时回调。
     * 与 onDestroy 一样回收 sInstance 并通知 Go 侧同步清理，
     * 避免系统重建 Service 后 Go 侧 activeVPN 与 Java 侧 sInstance 不同步。
     */
    @Override
    public void onTaskRemoved(android.content.Intent rootIntent) {
        // 与 onDestroy 对齐的完整清理：此前只通知 Go 侧却保留 Java 隧道/sInstance，
        // 形成"Go 已清、Java 仍持有（可能已死）fd"的不对称残留——下次 StartVPN 走重投
        // 路径即命中死 fd。现统一收敛两端状态后再 stopSelf。
        Log.i(TAG, "onTaskRemoved: full cleanup aligned with onDestroy");
        demoteFromForeground();
        notifyServiceDestroyed();
        closeInterface();
        unregisterNetworkCallback();
        sInstance = null;
        super.onTaskRemoved(rootIntent);
        stopSelf();
    }

    /**
     * 通知 Go 侧当前 VpnService 实例已销毁（系统回收或任务清除）。
     * Go 侧据此检测并清除失效的 activeVPN 与 tun2socks，保持两端同步。
     */
    private void notifyServiceDestroyed() {
        try {
            nativeNotifyServiceDestroyed();
        } catch (Throwable t) {
            Log.e(TAG, "notifyServiceDestroyed: exception", t);
        }
    }

    /**
     * 创建前台服务通知渠道（仅 API 26+ 需要；低版本无渠道概念）。
     * IMPORTANCE_LOW：静默、不打断用户（息屏场景下尤其重要）。
     * 进程级幂等：sNotificationChannelCreated 成功后不再重复创建；
     * 失败时不置位，下次 onStartCommand 自动重试。
     */
    private void ensureNotificationChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O || sNotificationChannelCreated) {
            return;
        }
        try {
            NotificationManager nm = (NotificationManager) getSystemService(Context.NOTIFICATION_SERVICE);
            if (nm == null) {
                Log.w(TAG, "ensureNotificationChannel: NotificationManager unavailable");
                return;
            }
            NotificationChannel channel = new NotificationChannel(
                    FGS_CHANNEL_ID, "VPN 连接", NotificationManager.IMPORTANCE_LOW);
            channel.setShowBadge(false);
            channel.setSound(null, null);
            nm.createNotificationChannel(channel);
            sNotificationChannelCreated = true;
            Log.i(TAG, "ensureNotificationChannel: channel created");
        } catch (Throwable t) {
            Log.e(TAG, "ensureNotificationChannel error", t);
        }
    }

    /**
     * 构建常驻通知。小图标直接复用应用图标资源（ApplicationInfo.icon），
     * 无需引入 res/ 资源目录（本模块仅 javac + android.jar 编译，无 R 类）。
     * API 26+ 用带渠道的 Builder；低版本回退到已废弃但仍可用的旧构造器。
     */
    private Notification buildForegroundNotification() {
        Notification.Builder builder;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            builder = new Notification.Builder(this, FGS_CHANNEL_ID);
        } else {
            //noinspection Deprecation：API 26 以下唯一可用的 Builder 构造器。
            builder = new Notification.Builder(this);
        }
        int iconRes = 0;
        try {
            android.content.pm.ApplicationInfo ai = getApplicationInfo();
            if (ai != null) {
                iconRes = ai.icon;
            }
        } catch (Throwable t) {
            Log.w(TAG, "buildForegroundNotification: applicationInfo error", t);
        }
        if (iconRes == 0) {
            iconRes = android.R.drawable.sym_def_app_icon;
        }
        return builder.setSmallIcon(iconRes)
                .setContentTitle("GoOut VPN 已连接")
                .setContentText("保持 VPN 连接以维持代理流量，点按状态栏可管理")
                .setOngoing(true)
                .build();
    }

    /**
     * 提升为前台服务：在 establish() 之前调用，持有常驻通知。
     * Android 8+ 后台限制与国产 ROM 省电策略会杀掉非前台进程（息屏后 TUN 消失、
     * 连接中断的根因）；前台化后系统将其视为用户可感知的关键服务，显著降低被杀概率。
     * manifest 已声明 android:foregroundServiceType="dataSync"（API 34+ 强制要求
     * 声明类型并持有 FOREGROUND_SERVICE_DATA_SYNC 权限，否则 startForeground 抛出
     * MissingForegroundServiceTypeException）；两参 startForeground 自动采用清单类型。
     * Android 12+ 后台提升会抛 ForegroundServiceStartNotAllowedException、Android 13+
     * 未授予 POST_NOTIFICATIONS 时通知不显示但前台身份仍生效——以上失败均仅记日志，
     * 继续建立 VPN（降级运行），不阻断主流程。幂等：同一实例只提升一次。
     */
    private void promoteToForeground() {
        if (mForegroundPromoted) {
            return;
        }
        try {
            ensureNotificationChannel();
            Notification notification = buildForegroundNotification();
            startForeground(FGS_NOTIFICATION_ID, notification);
            mForegroundPromoted = true;
            Log.i(TAG, "promoteToForeground: foreground promotion succeeded, id=" + FGS_NOTIFICATION_ID);
        } catch (Throwable t) {
            Log.e(TAG, "promoteToForeground failed, VPN will still be established (degraded)", t);
            // 不再静默降级：通知 Go 侧记录 UI 可见告警，提示用户加电池白名单/自启动。
            try { nativeOnForegroundPromoteFailed(); } catch (Throwable ignored) {}
        }
    }

    /**
     * 取消前台身份与常驻通知（幂等）。stopForeground(boolean) 自 API 1 可用，
     * 全版本兼容；API 24+ 的 stopForeground(int) 变体无额外收益，故不分支。
     */
    private void demoteFromForeground() {
        if (!mForegroundPromoted) {
            return;
        }
        try {
            //noinspection Deprecation：boolean 版本全 API 级别可用，避免版本分支。
            stopForeground(true);
            Log.i(TAG, "demoteFromForeground: foreground stopped, notification removed");
        } catch (Throwable t) {
            Log.e(TAG, "demoteFromForeground error", t);
        } finally {
            mForegroundPromoted = false;
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        Log.i(TAG, "onStartCommand: action=" + (intent != null ? intent.getAction() : "null") + ", startId=" + startId);
        if (intent != null && "STOP".equals(intent.getAction())) {
            stopVpn();
            return START_NOT_STICKY;
        }
        // 先提升前台再 establish()：保证息屏后进程不被省电策略杀掉。
        promoteToForeground();
        startVpn();
        // START_STICKY：系统杀死 Service 后自动重投（intent=null），重新前台化并重建 VPN。
        // Go 侧对"无进行中会话却收到新 fd"会自动接管重建的隧道并重拉 v2ray 核心
        // （updateAndroidFD → readoptTunnel + onReadoptCore），避免图标在而代理断的僵尸态；
        // 仅当整个进程被杀（Go 宿主/回调尚不存在）时无法接管，此时用户重新打开应用后
        // 手动启动即可恢复。
        return START_STICKY;
    }

    private void startVpn() {
        if (mInterface != null) {
            if (isTunnelAlive()) {
                // 隧道已存在（系统 START_STICKY 重建、或任务移除后服务存活）：不重复 establish，
                // 而是把现有 fd 重新交付 Go 侧，让等待中的会话接管这条活隧道。否则 Java 认为
                // 已建立而 Go 收不到 fd，StartVPN 只能超时失败——应用被自动关闭后再打开时
                // "VPN 看似在、v2ray 无法启动"的失配即源于此。
                Log.i(TAG, "startVpn: interface already established, redelivering fd=" + mFd);
                if (mFd >= 0) {
                    try {
                        nativeStartVPNWithFD(mFd);
                    } catch (Throwable t) {
                        Log.e(TAG, "startVpn: redeliver existing fd failed", t);
                    }
                }
                ensureWatchdog();
                return;
            }
            // fd 已失效（系统拆除隧道但未回调 onRevoke/onDestroy）：清理后走全新 establish，
            // 避免向 Go 侧重投死 fd——那会让 tun2socks 在死 fd 上"启动成功"，形成
            // "应用显示已启动但系统无图标、代理黑洞"的状态分裂（症状 4 的根因）。
            Log.w(TAG, "startVpn: stale interface detected (fd=" + mFd + "), closing and re-establishing");
            closeInterface();
        }
        try {
            Builder builder = new Builder();
            builder.setSession("GoOut")
                    .addAddress("10.0.0.2", 24);

            // 白名单模式：只有列表中的应用进入 VPN（代理），其余应用绕过 TUN 直连。
            // 列表为空时不限制，代理全部应用。
            // GoOut 自身应用永远不进 VPN（避免 VPN 流量循环），即使被误加入列表也强制排除。
            if (proxyApps != null && !proxyApps.isEmpty()) {
                for (String pkgName : proxyApps) {
                    if (pkgName == null || pkgName.trim().isEmpty()) {
                        continue;
                    }
                    String pkg = pkgName.trim();
                    if (pkg.equals(getPackageName())) {
                        Log.i(TAG, "startVpn: skip self package " + pkg + " (avoid VPN loop)");
                        continue;
                    }
                    try {
                        builder.addAllowedApplication(pkg);
                        Log.i(TAG, "startVpn: allowed package " + pkg + " through VPN");
                    } catch (Throwable t) {
                        Log.w(TAG, "startVpn: addAllowedApplication failed for " + pkg + ", continuing", t);
                    }
                }
            }

            // 接管全部路由；白名单模式下未允许的应用流量将绕过 TUN
            builder.addRoute("0.0.0.0", 0);

            mInterface = builder.establish();
            if (mInterface == null) {
                Log.e(TAG, "startVpn: builder.establish() returned null");
                nativeOnVpnPermissionDenied();
                return;
            }
            int fd = mInterface.detachFd();
            mFd = fd;
            Log.i(TAG, "startVpn: VPN interface established, detached FD=" + fd);
            try {
                nativeStartVPNWithFD(fd);
            } catch (Throwable t) {
                Log.e(TAG, "startVpn: nativeStartVPNWithFD failed", t);
            }
            ensureWatchdog();
        } catch (Throwable t) {
            Log.e(TAG, "startVpn: exception", t);
        }
    }

    private void stopVpn() {
        Log.i(TAG, "stopVpn called");
        demoteFromForeground();
        closeInterface();
        stopSelf();
    }

    private void closeInterface() {
        stopWatchdog();
        if (mInterface != null) {
            try {
                mInterface.close();
            } catch (IOException e) {
                Log.e(TAG, "closeInterface: error closing", e);
            }
            mInterface = null;
            mFd = -1;
        }
    }

    /**
     * 系统回调：VPN 授权被撤销（用户在系统设置中关闭 VPN、或其他应用接管 VPN）。
     * 此时 TUN 已失效且无法再用，清理前台通知与接口，并通知 Go 侧同步释放状态，
     * 避免 UI 显示"已连接"但流量黑洞。notifyServiceDestroyed 幂等，重复调用安全。
     */
    @Override
    public void onRevoke() {
        Log.i(TAG, "onRevoke: VPN permission revoked by system");
        demoteFromForeground();
        closeInterface();
        notifyServiceDestroyed();
        stopSelf();
        super.onRevoke();
    }

    @Override
    public void onDestroy() {
        Log.i(TAG, "onDestroy");
        // 先取消前台通知，再通知 Go 侧同步清理（清除失效的 activeVPN 与 tun2socks），
        // 最后回收本地接口、网络监听与 sInstance，避免重建后两端不同步。
        demoteFromForeground();
        notifyServiceDestroyed();
        super.onDestroy();
        closeInterface();
        unregisterNetworkCallback();
        sInstance = null;
    }

    /**
     * 隧道存活判定（Java 侧为唯一事实来源）：接口非空、ParcelFileDescriptor 有效、
     * fd >= 0 且 /proc/self/fd 下仍存在。供重投前校验与看门狗轮询使用——
     * 三者任一不满足即视为隧道已死，Go 侧不得据此报"已启动"。
     */
    public static boolean isTunnelAlive() {
        GoOutVpnService inst = sInstance;
        if (inst == null || inst.mInterface == null || inst.mFd < 0) {
            return false;
        }
        try {
            if (!inst.mInterface.isValid()) {
                return false;
            }
        } catch (Throwable t) {
            return false;
        }
        return new java.io.File("/proc/self/fd/" + inst.mFd).exists();
    }

    private void ensureWatchdog() {
        watchdogHandler.removeCallbacks(watchdogTask);
        watchdogHandler.postDelayed(watchdogTask, WATCHDOG_INTERVAL_MS);
    }

    private void stopWatchdog() {
        watchdogHandler.removeCallbacks(watchdogTask);
    }

    /**
     * 电池优化豁免请求（每进程一次，SharedPreferences 持久化）：国产 ROM 息屏杀后台的
     * 头号原因。非阻塞——用户拒绝不影响 VPN 建立；前台服务 + 看门狗仍提供基础保活。
     */
    private void requestBatteryExemptionOnce(Context appContext) {
        try {
            android.content.SharedPreferences sp =
                    appContext.getSharedPreferences("goout_prefs", Context.MODE_PRIVATE);
            if (sp.getBoolean("battery_exemption_requested", false)) {
                return;
            }
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) {
                return;
            }
            android.os.PowerManager pm =
                    (android.os.PowerManager) appContext.getSystemService(Context.POWER_SERVICE);
            if (pm == null || pm.isIgnoringBatteryOptimizations(appContext.getPackageName())) {
                sp.edit().putBoolean("battery_exemption_requested", true).apply();
                return;
            }
            Intent batIntent = new Intent(
                    android.provider.Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    android.net.Uri.parse("package:" + appContext.getPackageName()));
            batIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            appContext.startActivity(batIntent);
            sp.edit().putBoolean("battery_exemption_requested", true).apply();
            Log.i(TAG, "requestBatteryExemptionOnce: exemption dialog requested");
        } catch (Throwable t) {
            Log.w(TAG, "requestBatteryExemptionOnce failed", t);
        }
    }

    /**
     * 默认网络监听（API 24+）：Wi-Fi↔蜂窝切换可观测性。onAvailable/onLost 经 JNI 写入
     * Go 侧 UI 日志；隧道死亡由看门狗主动收敛，此处不强制重拉核心（v2ray 内部自带重连）。
     */
    private void registerNetworkCallback() {
        if (networkCallback != null) {
            return;
        }
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) {
            return;
        }
        try {
            connectivityManager = (ConnectivityManager)
                    getApplicationContext().getSystemService(Context.CONNECTIVITY_SERVICE);
            if (connectivityManager == null) {
                return;
            }
            networkCallback = new ConnectivityManager.NetworkCallback() {
                @Override
                public void onAvailable(android.network.Network network) {
                    Log.i(TAG, "networkCallback: default network available");
                    try { nativeOnNetworkChanged(1); } catch (Throwable ignored) {}
                }

                @Override
                public void onLost(android.network.Network network) {
                    Log.w(TAG, "networkCallback: default network lost");
                    try { nativeOnNetworkChanged(0); } catch (Throwable ignored) {}
                }
            };
            connectivityManager.registerDefaultNetworkCallback(networkCallback);
            Log.i(TAG, "registerNetworkCallback: registered");
        } catch (Throwable t) {
            Log.e(TAG, "registerNetworkCallback failed", t);
        }
    }

    private void unregisterNetworkCallback() {
        if (connectivityManager != null && networkCallback != null) {
            try {
                connectivityManager.unregisterNetworkCallback(networkCallback);
            } catch (Throwable ignored) {}
        }
        networkCallback = null;
    }

    public native void nativeStartVPNWithFD(int fd);

    public static native void nativeOnVpnPermissionDenied();

    public static native void nativeNotifyServiceDestroyed();

    public static native void nativeOnForegroundPromoteFailed();

    public static native void nativeOnNetworkChanged(int available);
}
