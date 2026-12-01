package com.gzjjjfree.goout;

import android.content.Intent;
import android.util.Log;

/**
 * GoOut 宿主 Activity：继承 Fyne 的 GoNativeActivity，
 * 在 onActivityResult 中转发 VPN 授权结果回 Go 侧。
 */
public class GoOutActivity extends org.golang.app.GoNativeActivity {
    private static final String TAG = "GoOutActivity";
    private static GoOutActivity sInstance;

    @Override
    protected void onCreate(android.os.Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        sInstance = this;
    }

    @Override
    protected void onResume() {
        super.onResume();
        sInstance = this;
    }

    @Override
    protected void onDestroy() {
        super.onDestroy();
        if (sInstance == this) {
            sInstance = null;
        }
    }

    public static GoOutActivity getInstance() {
        return sInstance;
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        // VPN 授权请求码由 GoOutVpnService.REQUEST_VPN_PERMISSION 定义
        if (requestCode == GoOutVpnService.REQUEST_VPN_PERMISSION) {
            Log.i(TAG, "onActivityResult: VPN permission requestCode=" + requestCode + ", resultCode=" + resultCode);
            GoOutVpnService.onVpnPermissionResult(this, requestCode, resultCode);
            return;
        }
        super.onActivityResult(requestCode, resultCode, data);
    }
}