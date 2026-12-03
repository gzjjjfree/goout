package com.gzjjjfree.goout;

import android.app.Activity;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.net.VpnService;
import android.os.ParcelFileDescriptor;
import android.util.Log;
import java.io.IOException;
import java.util.ArrayList;
import java.util.List;

/**
 * Android VpnService 宿主：负责调起系统 VPN、建立 TUN 接口，
 * 支持按 APP 包名排除特定应用，并通过 JNI 把真实 fd 传回 Go 侧。
 */
public class GoOutVpnService extends VpnService {
    private static final String TAG = "GoOutVpnService";
    public static final int REQUEST_VPN_PERMISSION = 0x1001;

    private ParcelFileDescriptor mInterface;
    private static GoOutVpnService sInstance;
    private static String currentSocksAddr = "127.0.0.1:10909";

    // 需要排除出 TUN 路由的 APP 包名列表（例如 "com.tencent.mm"）。
    // 通过 setExcludedApps 设置，在 startVpn 中循环调用 addDisallowedApplication。
    private static List<String> excludedApps = new ArrayList<>();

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
     * 设置需要排除出 TUN 路由的 APP 包名列表（例如 "com.tencent.mm"）。
     * 被排除的应用流量将完全绕过 TUN 接口，不经过 tun2socks/v2ray。
     */
    public static void setExcludedApps(List<String> packageNames) {
        if (packageNames == null || packageNames.isEmpty()) {
            excludedApps = new ArrayList<>();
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
        excludedApps = normalized;
        Log.i(TAG, "setExcludedApps: " + excludedApps);
    }

    /**
     * 获取已安装应用列表，返回 JSON 字符串。
     * 格式: [{"name":"应用名","package":"包名","system":true/false}, ...]
     * 返回所有已安装的应用（含系统应用），仅排除本应用。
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
                // 仅排除本应用（自身应用由 UI 的"排除 GoOut 自身应用"复选框单独处理）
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

    private static String escapeJson(String s) {
        if (s == null) return "";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default: sb.append(c);
            }
        }
        return sb.toString();
    }

    public static void setCurrentSocksAddr(String addr) {
        if (addr != null && !addr.isEmpty()) {
            currentSocksAddr = addr;
        }
    }

    public static String getCurrentSocksAddr() {
        return currentSocksAddr;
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
        setCurrentSocksAddr(socksAddr);

        Context appContext = context.getApplicationContext() != null ? context.getApplicationContext() : context;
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
    }

    /**
     * 当系统移除任务栈（如"清除应用"/"全部清除"）时回调。
     * 与 onDestroy 一样回收 sInstance 并通知 Go 侧同步清理，
     * 避免系统重建 Service 后 Go 侧 activeVPN 与 Java 侧 sInstance 不同步。
     */
    @Override
    public void onTaskRemoved(android.content.Intent rootIntent) {
        Log.i(TAG, "onTaskRemoved: notifying Go side to sync cleanup");
        notifyServiceDestroyed();
        super.onTaskRemoved(rootIntent);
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

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        Log.i(TAG, "onStartCommand: action=" + (intent != null ? intent.getAction() : "null") + ", startId=" + startId);
        if (intent != null && "STOP".equals(intent.getAction())) {
            stopVpn();
            return START_NOT_STICKY;
        }
        startVpn();
        return START_STICKY;
    }

    private void startVpn() {
        if (mInterface != null) {
            Log.i(TAG, "startVpn: interface already established");
            return;
        }
        try {
            Builder builder = new Builder();
            builder.setSession("GoOut")
                    .addAddress("10.0.0.2", 24);

            // 循环排除用户指定的 APP 包名（含 GoOut 自身，若用户选择排除）
            if (excludedApps != null && !excludedApps.isEmpty()) {
                for (String pkgName : excludedApps) {
                    if (pkgName == null || pkgName.trim().isEmpty()) {
                        continue;
                    }
                    try {
                        builder.addDisallowedApplication(pkgName.trim());
                        Log.i(TAG, "startVpn: disallowed package " + pkgName + " from VPN");
                    } catch (Throwable t) {
                        Log.w(TAG, "startVpn: addDisallowedApplication failed for " + pkgName + ", continuing", t);
                    }
                }
            }

            // 接管全部路由；按 APP 包名排除的应用流量将绕过 TUN
            builder.addRoute("0.0.0.0", 0);

            mInterface = builder.establish();
            if (mInterface == null) {
                Log.e(TAG, "startVpn: builder.establish() returned null");
                nativeOnVpnPermissionDenied();
                return;
            }
            int fd = mInterface.detachFd();
            Log.i(TAG, "startVpn: VPN interface established, detached FD=" + fd + ", socks=" + currentSocksAddr);
            try {
                nativeStartVPNWithFD(fd, currentSocksAddr);
            } catch (Throwable t) {
                Log.e(TAG, "nativeStartVPNWithFD failed", t);
            }
        } catch (Throwable t) {
            Log.e(TAG, "startVpn: exception", t);
        }
    }

    private void stopVpn() {
        Log.i(TAG, "stopVpn called");
        closeInterface();
        stopSelf();
    }

    private void closeInterface() {
        if (mInterface != null) {
            try {
                mInterface.close();
            } catch (IOException e) {
                Log.e(TAG, "closeInterface: error closing", e);
            }
            mInterface = null;
        }
    }

    @Override
    public void onDestroy() {
        Log.i(TAG, "onDestroy");
        // 先通知 Go 侧同步清理（清除失效的 activeVPN 与 tun2socks），
        // 再回收本地接口与 sInstance，避免重建后两端不同步。
        notifyServiceDestroyed();
        super.onDestroy();
        closeInterface();
        sInstance = null;
    }

    public native void nativeStartVPNWithFD(int fd, String socksAddr);

    public static native void nativeOnVpnPermissionDenied();

    public static native void nativeNotifyServiceDestroyed();
}
