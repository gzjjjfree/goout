//go:build android

package service

import (
	"C"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"
	"unsafe"

	"fyne.io/fyne/v2/driver"

	"github.com/gzjjjfree/goout/jni"
)

/*
#cgo android LDFLAGS: -llog

#include <jni.h>
#include <android/log.h>
#include <stdlib.h>
#include <string.h>
#include <stdatomic.h>
#include <pthread.h>

#define GOOUT_LOG_TAG "GoOutVpnService"

static jclass goout_findVpnServiceClass(JNIEnv *env, jobject activity) {
    if (!activity) {
        __android_log_print(ANDROID_LOG_WARN, GOOUT_LOG_TAG, "goout_findVpnServiceClass: activity is null, using FindClass");
        return (*env)->FindClass(env, "com/gzjjjfree/goout/GoOutVpnService");
    }
    jclass activityClass = (*env)->GetObjectClass(env, activity);
    if (!activityClass) {
        __android_log_print(ANDROID_LOG_WARN, GOOUT_LOG_TAG, "GetObjectClass failed, fallback to FindClass");
        return (*env)->FindClass(env, "com/gzjjjfree/goout/GoOutVpnService");
    }
    jmethodID getClassLoader = (*env)->GetMethodID(env, activityClass, "getClassLoader", "()Ljava/lang/ClassLoader;");
    (*env)->DeleteLocalRef(env, activityClass);
    if (!getClassLoader) {
        return (*env)->FindClass(env, "com/gzjjjfree/goout/GoOutVpnService");
    }
    jobject classLoader = (*env)->CallObjectMethod(env, activity, getClassLoader);
    if (!classLoader) {
        return (*env)->FindClass(env, "com/gzjjjfree/goout/GoOutVpnService");
    }
    jclass classLoaderClass = (*env)->FindClass(env, "java/lang/ClassLoader");
    if (!classLoaderClass) {
        (*env)->DeleteLocalRef(env, classLoader);
        return (*env)->FindClass(env, "com/gzjjjfree/goout/GoOutVpnService");
    }
    jmethodID loadClass = (*env)->GetMethodID(env, classLoaderClass, "loadClass", "(Ljava/lang/String;)Ljava/lang/Class;");
    (*env)->DeleteLocalRef(env, classLoaderClass);
    if (!loadClass) {
        (*env)->DeleteLocalRef(env, classLoader);
        return (*env)->FindClass(env, "com/gzjjjfree/goout/GoOutVpnService");
    }
    jstring className = (*env)->NewStringUTF(env, "com.gzjjjfree.goout.GoOutVpnService");
    jclass cls = (jclass)(*env)->CallObjectMethod(env, classLoader, loadClass, className);
    (*env)->DeleteLocalRef(env, className);
    (*env)->DeleteLocalRef(env, classLoader);
    if ((*env)->ExceptionCheck(env)) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "Exception while loading GoOutVpnService via ClassLoader");
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
        return NULL;
    }
    return cls;
}

// g_jvm：一次性写入的 JavaVM 缓存，C11 原子类型保证指针读写的原子性即可。
static _Atomic(JavaVM *) g_jvm = NULL;

// g_activity：单槽 GlobalRef 生命周期管理，由 g_activity_mu 保护。
// 不变式：槽内最多一个存活 GlobalRef，且始终指向"最近一次看到的 Activity 实例"。
// 每次 JNI 入口用 IsSameObject 与槽内实例比较；不同时创建新 GlobalRef 换入槽中，
// 并由执行交换的线程删除被顶替的旧引用（恰好删除一次：不泄漏、无悬垂）。
// 删除旧 GlobalRef 只移除本进程的根引用，不影响 Java 侧对旧实例的其他引用，
// 因此 Activity 重建后旧实例可被正常 GC。注意：若未来有代码需要读取 g_activity，
// 必须接受"引用可能在下次缓存调用时被顶替删除"的契约（短生命周期使用），
// 或改由 Go 侧直接传入当前 activity（driver.AndroidContext.Ctx）。
static jobject g_activity = NULL; // guarded by g_activity_mu
static pthread_mutex_t g_activity_mu = PTHREAD_MUTEX_INITIALIZER;

static void goout_cache_jvm_and_activity(JNIEnv *env, jobject activity) {
    JavaVM *expected_jvm = NULL;
    if (!atomic_load_explicit(&g_jvm, memory_order_acquire)) {
        (*env)->GetJavaVM(env, &expected_jvm);
        // CAS 避免并发重复 GetJavaVM 覆盖；失败说明其他线程已缓存。
        JavaVM *jvm_expected_null = NULL;
        if (!atomic_compare_exchange_strong_explicit(&g_jvm, &jvm_expected_null,
                expected_jvm, memory_order_release, memory_order_acquire)) {
            // 其他线程已缓存，丢弃本次结果。
        }
    }

    if (!activity) {
        return;
    }

    // 快路径：槽内已是该 Activity 实例（同一 JNI 对象），不产生引用抖动。
    // IsSameObject 在锁内调用，防止读到刚被其他线程顶替删除的引用（use-after-free）。
    pthread_mutex_lock(&g_activity_mu);
    jobject current = g_activity;
    jboolean same = JNI_FALSE;
    if (current) {
        same = (*env)->IsSameObject(env, current, activity);
    }
    pthread_mutex_unlock(&g_activity_mu);
    if (same) {
        return;
    }

    // 跟踪最新 Activity 实例：创建新 GlobalRef → 换入槽中 → 释放被顶替的旧引用。
    jobject newRef = (*env)->NewGlobalRef(env, activity);
    if (!newRef) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "goout_cache_jvm_and_activity: NewGlobalRef failed");
        return;
    }
    pthread_mutex_lock(&g_activity_mu);
    jobject displaced = g_activity;
    g_activity = newRef;
    pthread_mutex_unlock(&g_activity_mu);
    if (displaced) {
        // 恰好一次删除：完成交换的线程负责释放旧引用。
        (*env)->DeleteGlobalRef(env, displaced);
    }
}

// goout_release_activity：生命周期收尾钩子——清空槽并释放缓存的 GlobalRef（槽为空时为 no-op）。
// 由 notifyServiceDestroyed 调用，使引用生命周期与服务会话对齐；后续 JNI 入口会按
// refresh-on-call 语义重新缓存最新 Activity。envPtr 约定同其他 C 入口：Go 侧以 uintptr_t 传入。
static void goout_release_activity(uintptr_t envPtr) {
    JNIEnv *env = (JNIEnv *)envPtr;
    if (!env) {
        return;
    }
    pthread_mutex_lock(&g_activity_mu);
    jobject ref = g_activity;
    g_activity = NULL;
    pthread_mutex_unlock(&g_activity_mu);
    if (ref) {
        (*env)->DeleteGlobalRef(env, ref);
    }
}

static void androidStartVpnService(uintptr_t envPtr, uintptr_t activityPtr, const char *socksAddr) {
    JNIEnv *env = (JNIEnv *)envPtr;
    jobject activity = (jobject)activityPtr;
    if (!env || !activity) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidStartVpnService: invalid env=%p or activity=%p", env, activity);
        return;
    }
    goout_cache_jvm_and_activity(env, activity);
    __android_log_print(ANDROID_LOG_INFO, GOOUT_LOG_TAG, "androidStartVpnService: env=%p, activity=%p, socks=%s",
                        env, activity, socksAddr ? socksAddr : "");
    jclass cls = goout_findVpnServiceClass(env, activity);
    if (!cls) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "FindClass/LoadClass GoOutVpnService failed");
        return;
    }
    jmethodID mid = (*env)->GetStaticMethodID(env, cls, "startVpnService",
                                              "(Landroid/content/Context;Ljava/lang/String;)V");
    if (!mid) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "GetStaticMethodID startVpnService failed");
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionDescribe(env);
            (*env)->ExceptionClear(env);
        }
        (*env)->DeleteLocalRef(env, cls);
        return;
    }
    const char *addr = socksAddr ? socksAddr : "127.0.0.1:10909";
    jstring jaddr = (*env)->NewStringUTF(env, addr);
    (*env)->CallStaticVoidMethod(env, cls, mid, activity, jaddr);
    if ((*env)->ExceptionCheck(env)) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "exception thrown by Java startVpnService");
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
    } else {
        __android_log_print(ANDROID_LOG_INFO, GOOUT_LOG_TAG, "Java startVpnService returned normally");
    }
    (*env)->DeleteLocalRef(env, jaddr);
    (*env)->DeleteLocalRef(env, cls);
}

static void androidSetProxyApps(uintptr_t envPtr, uintptr_t activityPtr, const char **packageNames, int count) {
    JNIEnv *env = (JNIEnv *)envPtr;
    jobject activity = (jobject)activityPtr;
    if (!env || !activity) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidSetProxyApps: invalid env=%p or activity=%p", env, activity);
        return;
    }
    goout_cache_jvm_and_activity(env, activity);
    jclass cls = goout_findVpnServiceClass(env, activity);
    if (!cls) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidSetProxyApps: FindClass/LoadClass GoOutVpnService failed");
        return;
    }
    jmethodID mid = (*env)->GetStaticMethodID(env, cls, "setProxyApps",
                                              "(Ljava/util/List;)V");
    if (!mid) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidSetProxyApps: GetStaticMethodID setProxyApps failed");
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionDescribe(env);
            (*env)->ExceptionClear(env);
        }
        (*env)->DeleteLocalRef(env, cls);
        return;
    }

    // 构建 java.util.ArrayList<String>
    jclass listClass = (*env)->FindClass(env, "java/util/ArrayList");
    if (!listClass) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidSetProxyApps: FindClass ArrayList failed");
        (*env)->DeleteLocalRef(env, cls);
        return;
    }
    jmethodID listCtor = (*env)->GetMethodID(env, listClass, "<init>", "()V");
    jobject list = (*env)->NewObject(env, listClass, listCtor);
    (*env)->DeleteLocalRef(env, listClass);
    if (!list) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidSetProxyApps: NewObject ArrayList failed");
        (*env)->DeleteLocalRef(env, cls);
        return;
    }

    jclass stringClass = (*env)->FindClass(env, "java/lang/String");
    jclass listObjClass = (*env)->GetObjectClass(env, list);
    jmethodID addMethod = NULL;
    if (listObjClass) {
        addMethod = (*env)->GetMethodID(env, listObjClass, "add", "(Ljava/lang/Object;)Z");
    }
    if (!addMethod || !stringClass) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidSetProxyApps: GetMethodID add failed");
        if (listObjClass) (*env)->DeleteLocalRef(env, listObjClass);
        if (stringClass) (*env)->DeleteLocalRef(env, stringClass);
        (*env)->DeleteLocalRef(env, list);
        (*env)->DeleteLocalRef(env, cls);
        return;
    }
    (*env)->DeleteLocalRef(env, listObjClass);
    (*env)->DeleteLocalRef(env, stringClass);

    for (int i = 0; i < count; i++) {
        if (packageNames[i] == NULL) continue;
        jstring jstr = (*env)->NewStringUTF(env, packageNames[i]);
        if (jstr) {
            (*env)->CallBooleanMethod(env, list, addMethod, jstr);
            (*env)->DeleteLocalRef(env, jstr);
        }
    }

    (*env)->CallStaticVoidMethod(env, cls, mid, list);
    if ((*env)->ExceptionCheck(env)) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "exception thrown by Java setProxyApps");
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
    } else {
        __android_log_print(ANDROID_LOG_INFO, GOOUT_LOG_TAG, "Java setProxyApps returned normally (count=%d)", count);
    }
    (*env)->DeleteLocalRef(env, list);
    (*env)->DeleteLocalRef(env, cls);
}

// androidGetInstalledApps 调用 Java 静态方法 getInstalledApps(Context)，
// 返回 JSON 字符串（格式: [{"name":"...","package":"..."}, ...]）。
// 返回的 C 字符串由调用者负责 free。
static char *androidGetInstalledApps(uintptr_t envPtr, uintptr_t activityPtr) {
    JNIEnv *env = (JNIEnv *)envPtr;
    jobject activity = (jobject)activityPtr;
    if (!env || !activity) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidGetInstalledApps: invalid env=%p or activity=%p", env, activity);
        return NULL;
    }
    goout_cache_jvm_and_activity(env, activity);
    jclass cls = goout_findVpnServiceClass(env, activity);
    if (!cls) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidGetInstalledApps: FindClass/LoadClass GoOutVpnService failed");
        return NULL;
    }
    jmethodID mid = (*env)->GetStaticMethodID(env, cls, "getInstalledApps",
                                              "(Landroid/content/Context;)Ljava/lang/String;");
    if (!mid) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidGetInstalledApps: GetStaticMethodID getInstalledApps failed");
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionDescribe(env);
            (*env)->ExceptionClear(env);
        }
        (*env)->DeleteLocalRef(env, cls);
        return NULL;
    }
    jstring jstr = (jstring)(*env)->CallStaticObjectMethod(env, cls, mid, activity);
    if ((*env)->ExceptionCheck(env)) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidGetInstalledApps: exception in Java getInstalledApps");
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
        (*env)->DeleteLocalRef(env, cls);
        return NULL;
    }
    if (!jstr) {
        (*env)->DeleteLocalRef(env, cls);
        return NULL;
    }
    const char *utf = (*env)->GetStringUTFChars(env, jstr, NULL);
    char *result = NULL;
    if (utf) {
        size_t len = strlen(utf) + 1;
        result = (char *)malloc(len);
        if (result) {
            strcpy(result, utf);
        }
        (*env)->ReleaseStringUTFChars(env, jstr, utf);
    }
    (*env)->DeleteLocalRef(env, jstr);
    (*env)->DeleteLocalRef(env, cls);
    return result;
}

static void androidStopVpnService(uintptr_t envPtr, uintptr_t activityPtr) {
    JNIEnv *env = (JNIEnv *)envPtr;
    jobject activity = (jobject)activityPtr;
    if (!env || !activity) {
        __android_log_print(ANDROID_LOG_WARN, GOOUT_LOG_TAG, "androidStopVpnService: invalid env or activity");
        return;
    }
    jclass cls = goout_findVpnServiceClass(env, activity);
    if (!cls) {
        return;
    }
    jmethodID mid = (*env)->GetStaticMethodID(env, cls, "stopVpnService",
                                              "(Landroid/content/Context;)V");
    if (!mid) {
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
        }
        (*env)->DeleteLocalRef(env, cls);
        return;
    }
    (*env)->CallStaticVoidMethod(env, cls, mid, activity);
    if ((*env)->ExceptionCheck(env)) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "exception thrown by Java stopVpnService");
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
    }
    (*env)->DeleteLocalRef(env, cls);
}

static jboolean androidCheckPermission(uintptr_t envPtr, uintptr_t activityPtr) {
    JNIEnv *env = (JNIEnv *)envPtr;
    jobject activity = (jobject)activityPtr;
    if (!env || !activity) {
        return JNI_FALSE;
    }
    goout_cache_jvm_and_activity(env, activity);
    jclass cls = goout_findVpnServiceClass(env, activity);
    if (!cls) {
        return JNI_FALSE;
    }
    jmethodID mid = (*env)->GetStaticMethodID(env, cls, "checkPermission",
                                              "(Landroid/content/Context;)Z");
    if (!mid) {
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
        }
        (*env)->DeleteLocalRef(env, cls);
        return JNI_FALSE;
    }
    jboolean res = (*env)->CallStaticBooleanMethod(env, cls, mid, activity);
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
        res = JNI_FALSE;
    }
    (*env)->DeleteLocalRef(env, cls);
    return res;
}

// androidGetProxyAppsJson 调用 Java 静态方法 getProxyAppsJson(Context)，
// 返回持久化的代理白名单 JSON 数组字符串（如 ["com.tencent.mm", ...]）。
// 返回的 C 字符串由调用者负责 free。
static char *androidGetProxyAppsJson(uintptr_t envPtr, uintptr_t activityPtr) {
    JNIEnv *env = (JNIEnv *)envPtr;
    jobject activity = (jobject)activityPtr;
    if (!env || !activity) {
        return NULL;
    }
    goout_cache_jvm_and_activity(env, activity);
    jclass cls = goout_findVpnServiceClass(env, activity);
    if (!cls) {
        return NULL;
    }
    jmethodID mid = (*env)->GetStaticMethodID(env, cls, "getProxyAppsJson",
                                              "(Landroid/content/Context;)Ljava/lang/String;");
    if (!mid) {
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
        }
        (*env)->DeleteLocalRef(env, cls);
        return NULL;
    }
    jstring jstr = (jstring)(*env)->CallStaticObjectMethod(env, cls, mid, activity);
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
        (*env)->DeleteLocalRef(env, cls);
        return NULL;
    }
    if (!jstr) {
        (*env)->DeleteLocalRef(env, cls);
        return NULL;
    }
    const char *utf = (*env)->GetStringUTFChars(env, jstr, NULL);
    char *result = NULL;
    if (utf) {
        size_t len = strlen(utf) + 1;
        result = (char *)malloc(len);
        if (result) {
            strcpy(result, utf);
        }
        (*env)->ReleaseStringUTFChars(env, jstr, utf);
    }
    (*env)->DeleteLocalRef(env, jstr);
    (*env)->DeleteLocalRef(env, cls);
    return result;
}

// androidOpenAppClassification 调用 Java 静态方法 openAppClassification(Context)，
// 打开「按应用包名配置代理」的四栏设置界面。
static void androidOpenAppClassification(uintptr_t envPtr, uintptr_t activityPtr) {
    JNIEnv *env = (JNIEnv *)envPtr;
    jobject activity = (jobject)activityPtr;
    if (!env || !activity) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidOpenAppClassification: invalid env=%lx or activity=%lx", envPtr, activityPtr);
        return;
    }
    goout_cache_jvm_and_activity(env, activity);
    jclass cls = goout_findVpnServiceClass(env, activity);
    if (!cls) {
        return;
    }
    jmethodID mid = (*env)->GetStaticMethodID(env, cls, "openAppClassification",
                                              "(Landroid/content/Context;)V");
    if (!mid) {
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
        }
        (*env)->DeleteLocalRef(env, cls);
        return;
    }
    (*env)->CallStaticVoidMethod(env, cls, mid, activity);
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
    }
    (*env)->DeleteLocalRef(env, cls);
}
*/
import "C"

// platformState 是 VPNServiceManager 内嵌的平台专属状态（android 构建）：
// tunDoneCh 在 StartVPN 创建，供 tun2socks 启动 goroutine 完成后回传结果
// （nil=成功，非 nil=错误）。StartVPN 必须等该通道关闭后才返回，从而保证
// active 反映真实状态，避免 UI 在中间态刷新导致 v2ray 按钮停留在禁用态。
type platformState struct {
	tunDoneCh chan error
}

var (
	androidMu sync.Mutex
	androidFD int = -1
	activeVPN *VPNServiceManager
	fdReadyCh chan int

	// lastAdoptSession 记录最近一次成功建立隧道的 manager（仅 android 构建使用，
	// 由 androidMu 保护）。updateAndroidFD 收到 fd 时若无进行中会话（activeVPN==nil）
	// 但此引用存在，判定为系统杀死 Service 后 START_STICKY 重投重建了隧道：自动接管
	// 新 fd 并重拉核心，避免"图标在、代理死"的僵尸态。仅 StopVPN 主动停止时清除，
	// notifyServiceDestroyed 不清除（重建接管依赖它）。非 Android 构建无此语义。
	lastAdoptSession *VPNServiceManager
)

func resetFDReadyChannel() {
	androidMu.Lock()
	fdReadyCh = make(chan int, 1)
	androidFD = -1
	androidMu.Unlock()
}

// emitLog 经 Go 标准 log 输出消息，进入与 (*VPNServiceManager).emitLog 相同的
// 统一日志管线（goout.log 落盘 + 内存环形缓冲 + UI 回调），不再经 activeVPN 的
// onLog 回调另行推送，避免重复投递。
func emitLog(format string, args ...any) {
	// 静默运行：惰性求值——先判断开关，关闭时不格式化、不输出日志，从源头切断日志产生。
	if !isServiceLogEnabled() {
		return
	}
	log.Printf(format, args...)
}

// WaitForAndroidFD 等待系统授权并建立 TUN 接口后传回真实 FD（超时返回 false）。
func WaitForAndroidFD(timeout time.Duration) (int, bool) {
	androidMu.Lock()
	ch := fdReadyCh
	existingFD := androidFD
	androidMu.Unlock()

	if existingFD >= 0 {
		return existingFD, true
	}
	if ch == nil {
		return -1, false
	}

	select {
	case fd := <-ch:
		return fd, fd >= 0
	case <-time.After(timeout):
		return -1, false
	}
}

// SetProxyApps 通过 JNI 让 Android 宿主设置进入代理（VPN）的 APP 包名列表。
// 只有列表中的应用流量才会经过 TUN（tun2socks/v2ray），其余应用绕过 VPN 直连。
// packageNames 为空时表示代理全部应用（不限制）。
func SetProxyApps(packageNames []string) error {
	if len(packageNames) == 0 {
		packageNames = []string{}
	}
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("not a driver.AndroidContext (got %T)", ctx)
		}
		if ac.Env == 0 || ac.Ctx == 0 {
			return fmt.Errorf("driver.AndroidContext has zero Env or Ctx")
		}
		// 构建 C 字符串数组
		cStrings := make([]*C.char, len(packageNames))
		defer func() {
			for _, s := range cStrings {
				if s != nil {
					C.free(unsafe.Pointer(s))
				}
			}
		}()
		for i, name := range packageNames {
			cStrings[i] = C.CString(name)
		}
		var cArrayPtr **C.char
		if len(cStrings) > 0 {
			cArrayPtr = (**C.char)(unsafe.Pointer(&cStrings[0]))
		}
		C.androidSetProxyApps(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx), cArrayPtr, C.int(len(packageNames)))
		return nil
	})
	if err != nil {
		emitLog("[Android-VPN] SetProxyApps failed: %v", err)
	}
	return err
}

// GetProxyAppsJson 通过 JNI 读取 Java 侧持久化的代理白名单（JSON 数组字符串）。
// 白名单语义：AppClassificationStore 中三个分类栏（MAYBE_PROXY / NEVER_PROXY / SYSTEM）
// 里所有 checked=true 的应用包名并集。返回 "[]" 表示无白名单（代理全部应用）。
func GetProxyAppsJson() (string, error) {
	var result string
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("not a driver.AndroidContext (got %T)", ctx)
		}
		if ac.Env == 0 || ac.Ctx == 0 {
			return fmt.Errorf("driver.AndroidContext has zero Env or Ctx")
		}
		cResult := C.androidGetProxyAppsJson(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx))
		if cResult == nil {
			result = "[]"
			return nil
		}
		defer C.free(unsafe.Pointer(cResult))
		result = C.GoString(cResult)
		if result == "" {
			result = "[]"
		}
		return nil
	})
	if err != nil {
		emitLog("[Android-VPN] GetProxyAppsJson failed: %v", err)
		return "[]", err
	}
	return result, nil
}

// OpenAppClassification 通过 JNI 打开「按应用包名配置代理」的四栏设置界面。
func OpenAppClassification() error {
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("not a driver.AndroidContext (got %T)", ctx)
		}
		if ac.Env == 0 || ac.Ctx == 0 {
			return fmt.Errorf("driver.AndroidContext has zero Env or Ctx")
		}
		C.androidOpenAppClassification(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx))
		return nil
	})
	if err != nil {
		emitLog("[Android-VPN] OpenAppClassification failed: %v", err)
	}
	return err
}

// GetInstalledApps 通过 JNI 获取已安装应用列表（名称+包名）。
// 返回所有已安装的应用（含系统应用），仅排除本应用（GoOut 自身，避免 VPN 流量循环）。
func GetInstalledApps() ([]InstalledApp, error) {
	var result []InstalledApp
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("not a driver.AndroidContext (got %T)", ctx)
		}
		if ac.Env == 0 || ac.Ctx == 0 {
			return fmt.Errorf("driver.AndroidContext has zero Env or Ctx")
		}
		cResult := C.androidGetInstalledApps(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx))
		if cResult == nil {
			return fmt.Errorf("androidGetInstalledApps returned NULL")
		}
		defer C.free(unsafe.Pointer(cResult))
		jsonStr := C.GoString(cResult)
		if jsonStr == "" {
			return nil
		}
		if err := json.Unmarshal([]byte(jsonStr), &result); err != nil {
			return fmt.Errorf("failed to parse installed apps JSON: %w", err)
		}
		return nil
	})
	if err != nil {
		emitLog("[Android-VPN] GetInstalledApps failed: %v", err)
		return nil, err
	}
	return result, nil
}

// triggerAndroidVpnService 通过 JNI 让 Android 宿主启动 GoOutVpnService。
func triggerAndroidVpnService(socksAddr string) error {
	emitLog("[Android-VPN] Calling driver.RunNative to trigger GoOutVpnService, socks=%s", socksAddr)
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("not a driver.AndroidContext (got %T)", ctx)
		}
		if ac.Env == 0 || ac.Ctx == 0 {
			return fmt.Errorf("driver.AndroidContext has zero Env or Ctx")
		}
		cAddr := C.CString(socksAddr)
		defer C.free(unsafe.Pointer(cAddr))
		C.androidStartVpnService(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx), cAddr)
		return nil
	})
	if err != nil {
		emitLog("[Android-VPN] driver.RunNative failed: %v", err)
	}
	return err
}

// CheckVPNPermission 查询系统 VPN 授权状态。
// 返回 true 表示已授权（可直接启动 VPN）；false 表示未授权或查询失败。
func CheckVPNPermission() bool {
	var granted bool
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok || ac.Env == 0 || ac.Ctx == 0 {
			return fmt.Errorf("invalid android context")
		}
		res := C.androidCheckPermission(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx))
		granted = res != 0
		return nil
	})
	if err != nil {
		emitLog("[Android-VPN] CheckVPNPermission failed: %v", err)
		return false
	}
	return granted
}

// triggerAndroidStopVpnService 通过 JNI 让 Android 宿主停止 GoOutVpnService。
func triggerAndroidStopVpnService() {
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return nil
		}
		if ac.Env == 0 || ac.Ctx == 0 {
			return nil
		}
		C.androidStopVpnService(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx))
		return nil
	})
	if err != nil {
		emitLog("[Android-VPN] triggerAndroidStopVpnService error: %v", err)
	}
}

// StartVPN 触发 Android VpnService 建立 TUN 接口，并等待真实 TUN FD。
//
// check-and-set（检查 active/starting → 设置 starting=true）在同一把锁下完成，
// 但锁随后立即释放，避免与 updateAndroidFD 的 v.mu.Lock() 死锁。
//
// tunDoneCh 在 check-and-set 之后、triggerAndroidVpnService 之前创建，
// 确保 updateAndroidFD 的 goroutine 在 reportTunDone 时读到非 nil channel。
//
// 防重入：启动过程中（含等待系统授权弹窗）设置 v.starting=true，期间任何
// 并发调用都会直接返回 ErrVPNStarting，避免重复弹框 / 重置 fdReadyCh 导致
// FD 永远收不到。无论成功还是失败，最终都会复位 v.starting=false。
func (v *VPNServiceManager) StartVPN(socksAddr string) error {
	v.emitLog("[Android-VPN] StartVPN ENTER socks=%s active=%v starting=%v", socksAddr, v.active, v.starting)

	// check-and-set：在同一把锁下完成，避免两个并发调用都通过初检。
	v.mu.Lock()
	if v.active {
		v.mu.Unlock()
		v.emitLog("[Android-VPN] StartVPN already active, returning nil")
		return nil
	}
	if v.starting {
		v.mu.Unlock()
		v.emitLog("[Android-VPN] StartVPN already starting, returning ErrVPNStarting")
		return ErrVPNStarting
	}

	// 将 socks 地址绑定到 manager 实例（受 v.mu 保护），避免全局字符串在多次
	// start/stop 之间被后续会话覆盖，导致 updateAndroidFD 的 goroutine 用错地址。
	v.socksAddr = socksAddr
	v.starting = true
	// 创建完成通道，供 tun2socks 启动 goroutine 回传结果。必须在 triggerAndroidVpnService
	// 之前创建，确保 updateAndroidFD 的 goroutine 在 reportTunDone 时读到非 nil channel。
	v.tunDoneCh = make(chan error, 1)
	v.mu.Unlock()

	resetFDReadyChannel()
	v.emitLog("[Android-VPN] StartFDReadyChannel done, waiting for TUN FD")

	// 锁顺序约定：先 androidMu 后 v.mu。此处仅设置 activeVPN，
	// 不需要嵌套 v.mu（v.mu 已在上面释放）。
	androidMu.Lock()
	activeVPN = v
	androidMu.Unlock()

	v.emitLog("[Android-VPN] Requesting Android VPN permission/service, socks=%s", socksAddr)

	// 所有失败路径都必须复位 starting / active，并清理全局状态，
	// 保证下次点击能重新进入启动流程。
	// 锁顺序约定：先 androidMu 后 v.mu（与 notifyServiceDestroyed / StopVPN 一致），
	// 避免死锁。在 androidMu 持有期间嵌套获取 v.mu 完成状态重置。
	fail := func(err error) error {
		androidMu.Lock()
		if activeVPN == v {
			activeVPN = nil
		}
		androidMu.Unlock()

		v.mu.Lock()
		v.starting = false
		v.active = false
		v.tunDoneCh = nil
		v.notifyStateChange()
		v.mu.Unlock()

		return err
	}

	if err := triggerAndroidVpnService(socksAddr); err != nil {
		v.emitLog("[Android-VPN] triggerAndroidVpnService returned error: %v", err)
		return fail(err)
	}
	v.emitLog("[Android-VPN] triggerAndroidVpnService OK, waiting for TUN FD (up to 25s)...")

	fd, ok := WaitForAndroidFD(25 * time.Second)
	if !ok || fd < 0 {
		// 超时（授权弹窗未确认 / 被系统关闭 / 其他 VPN 占用）时复位状态，
		// 让下次点击能重新弹框并启动。
		errMsg := fmt.Errorf("未收到系统 VPN TUN FD（可能授权弹窗未确认/被系统关闭，或已有其他 VPN 占用）")
		v.emitLog("[Android-VPN] WaitForAndroidFD TIMEOUT: ok=%v fd=%d", ok, fd)
		return fail(errMsg)
	}
	v.emitLog("[Android-VPN] WaitForAndroidFD OK: fd=%d", fd)

	// 等待 tun2socks 引擎真正启动（或失败）。只有当 goroutine 报告成功时
	// 才把 active 置为 true，从而保证返回后 UI 的 updateStatus() 读到真实状态，
	// 避免在"启动中"中间态刷新导致 Android 上 v2ray 按钮停留在禁用态。
	v.mu.Lock()
	tunDoneCh := v.tunDoneCh
	v.mu.Unlock()
	if tunDoneCh == nil {
		return fail(fmt.Errorf("tunDoneCh was cleared during startup"))
	}
	tunErr := <-tunDoneCh
	if tunErr != nil {
		v.emitLog("[Android-VPN] tun2socks reported error: %v", tunErr)
		return fail(tunErr)
	}

	v.mu.Lock()
	v.active = true
	v.starting = false
	v.tunDoneCh = nil
	v.notifyStateChange()
	v.mu.Unlock()
	v.emitLog("[Android-VPN] StartVPN SUCCESS: active=true, returning nil")
	return nil
}

// updateAndroidFD 由 JNI 桥接调用，接收 Android VpnService 提供的真实 TUN fd，
// 用该 fd 启动(或重启)tun2socks 引擎，从而接管全部流量。
func updateAndroidFD(fd int) {
	emitLog("[Android-VPN] updateAndroidFD ENTER: fd=%d", fd)
	if fd < 0 {
		emitLog("[Android-VPN] updateAndroidFD received invalid fd=%d", fd)
		return
	}

	androidMu.Lock()
	androidFD = fd
	v := activeVPN
	ch := fdReadyCh
	adoptTarget := lastAdoptSession
	androidMu.Unlock()

	if ch != nil {
		select {
		case ch <- fd:
		default:
		}
	}

	if v == nil {
		if adoptTarget != nil {
			// 无进行中会话但存在上次成功会话：系统重建了隧道（START_STICKY 重投），
			// 自动接管新 fd 并重拉核心，避免"图标在、代理死"的僵尸态。
			emitLog("[Android-VPN] updateAndroidFD(fd=%d): no pending session, re-adopting resurrected tunnel", fd)
			readoptTunnel(adoptTarget, fd)
			return
		}
		emitLog("[Android-VPN] updateAndroidFD(fd=%d): no active VPN manager, ignoring", fd)
		return
	}

	// 在持有 v.mu 的情况下同时读取 v 与其 socksAddr/tunIP/gateway，确保二者属于同一个会话。
	// 这样即使后续 StopVPN→StartVPN 替换了全局 activeVPN，
	// 本 goroutine 仍使用启动时绑定的地址，不会被后续会话污染。
	// tunIP/gateway 一并在此临界区读取，消除 updateAndroidFD goroutine 无锁读的数据竞争
	//（与 readoptTunnel 的捕获模式一致）。
	v.mu.Lock()
	socksToUse := v.socksAddr
	tunIP, gateway := v.tunIP, v.gateway
	v.mu.Unlock()
	if socksToUse == "" {
		socksToUse = "127.0.0.1:10909"
	}

	emitLog("[Android-VPN] Real TUN FD=%d received, starting tun2socks (socks=%s)", fd, socksToUse)

	startGen := v.bumpGeneration()

	go func() {
		emitLog("[Android-VPN] tun2socks goroutine START: stopping old, starting new on fd=%d socks=%s", fd, socksToUse)
		jni.StopTun2Socks()
		// 验证旧引擎已停止后再启动新引擎，避免在同一 fd 上重复启动导致未定义行为。
		if jni.IsEngineRunning() {
			emitLog("[Android-VPN] WARNING: tun2socks engine still running after StopTun2Socks; attempting force stop")
			jni.StopTun2Socks()
			if jni.IsEngineRunning() {
				err := fmt.Errorf("tun2socks engine failed to stop; aborting restart on fd=%d", fd)
				emitLog("[Android-VPN] %v", err)
				if v.isActiveForGeneration(startGen) {
					v.mu.Lock()
					v.active = false
					v.notifyStateChange()
					v.mu.Unlock()
				}
				v.reportTunDone(err)
				return
			}
		}
		if err := jni.StartTun2Socks(fd, tunIP, gateway, socksToUse); err != nil {
			emitLog("[Android-VPN] Failed to start tun2socks with real FD=%d: %v", fd, err)
			if v.isActiveForGeneration(startGen) {
				v.mu.Lock()
				v.active = false
				v.notifyStateChange()
				v.mu.Unlock()
			}
			v.reportTunDone(fmt.Errorf("tun2socks start failed: %w", err))
			return
		}
		if v.isActiveForGeneration(startGen) {
			v.mu.Lock()
			v.active = true
			v.notifyStateChange()
			v.mu.Unlock()
			// 记录为可接管会话：后续系统重建隧道时可凭此自动恢复（readoptTunnel）。
			androidMu.Lock()
			lastAdoptSession = v
			androidMu.Unlock()
		}
		emitLog("[Android-VPN] tun2socks running on real FD=%d", fd)
		v.reportTunDone(nil)
	}()
}

// reportTunDone 通知 StartVPN 的等待者 tun2socks 启动 goroutine 已完成，
// 并回传其结果（nil=成功，非 nil=错误）。多次调用安全：仅首次有效。
func (v *VPNServiceManager) reportTunDone(err error) {
	v.mu.Lock()
	ch := v.tunDoneCh
	v.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- err:
	default:
	}
}

// readoptTunnel 自动接管系统重建（START_STICKY 重投）产生的新 TUN fd：
// 先经宿主回调（onReadoptCore）重拉 v2ray 核心——tun2socks 拨号的 SOCKS 端口必须有
// 存活监听，否则隧道恢复后代理仍是死的；再串行停止旧引擎并启动新引擎。
// 任一步失败都放弃接管并复位 starting/active，保持"已停止"一致终态；成功后记录会话
// （lastAdoptSession）供后续重建复用。
//
// 接管窗口内占用 v.starting：并发 StartVPN 会拿到 ErrVPNStarting（UI 仅记日志），
// 避免用户手动重启与自动恢复交叠出双会话/双引擎。回调运行于后台 goroutine，
// 耗时的配置解析与核心启动不阻塞 JNI 线程。
func readoptTunnel(v *VPNServiceManager, fd int) {
	emitLog("[Android-VPN] readopt: restarting V2Ray core then tun2socks engine on fd=%d", fd)

	gen := v.bumpGeneration()

	v.mu.Lock()
	if v.active || v.starting {
		v.mu.Unlock()
		emitLog("[Android-VPN] readopt skipped: session already active/starting")
		return
	}
	v.starting = true
	readopt := v.onReadoptCore
	socksToUse := v.socksAddr
	tunIP, gateway := v.tunIP, v.gateway
	v.mu.Unlock()
	if socksToUse == "" {
		socksToUse = "127.0.0.1:10909"
	}

	// 放弃接管：复位 starting（会话从未提交运行态），通知 UI 保持/回到"已停止"。
	failAdopt := func(err error) {
		emitLog("[Android-VPN] readopt failed: %v", err)
		v.mu.Lock()
		if v.starting && v.generation == gen {
			v.starting = false
			v.notifyStateChange()
		}
		v.mu.Unlock()
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				failAdopt(fmt.Errorf("readopt panicked: %v", r))
			}
		}()

		if readopt != nil {
			if err := readopt(); err != nil {
				failAdopt(err)
				return
			}
		} else {
			emitLog("[Android-VPN] readopt: no core-restart hook registered; engine may lack a live SOCKS listener")
		}

		jni.StopTun2Socks()
		if jni.IsEngineRunning() {
			emitLog("[Android-VPN] WARNING: tun2socks engine still running after StopTun2Socks; attempting force stop")
			jni.StopTun2Socks()
			if jni.IsEngineRunning() {
				failAdopt(fmt.Errorf("tun2socks engine failed to stop; aborting readopt on fd=%d", fd))
				return
			}
		}

		if err := jni.StartTun2Socks(fd, tunIP, gateway, socksToUse); err != nil {
			failAdopt(fmt.Errorf("tun2socks start failed during readopt: %w", err))
			return
		}

		v.mu.Lock()
		if v.starting && v.generation == gen {
			v.active = true
			v.starting = false
			v.notifyStateChange()
		}
		v.mu.Unlock()
		emitLog("[Android-VPN] readopt SUCCESS: fd=%d active=true, core restarted", fd)
	}()
}

// notifyServiceDestroyed 由 Java GoOutVpnService 在 onDestroy / onTaskRemoved
// （系统回收或任务清除）时通过 JNI 调用。env 为当前 JNI 线程的 JNIEnv（uintptr_t），
// 用于释放缓存的 Activity GlobalRef（引用生命周期与服务会话对齐）。
//
// 背景：Java 侧 sInstance 在 Service 重建后会指向新实例，而 Go 侧 activeVPN
// 仍指向旧会话的 manager，导致 tun2socks 在过期 fd 上
// 继续运行。此函数检测并纠正该不同步：若 Go 侧仍在运行但 Java 侧已销毁，
// 则清除 activeVPN、重置 fd 通道并停止 tun2socks。
//
// 锁顺序约定：始终先 androidMu 后 v.mu（与 StartVPN/StopVPN 保持一致），
// 避免死锁。在 androidMu 持有期间完成对 activeVPN/androidFD/fdReadyCh 的
// 原子读取与清除，然后在同一临界区内嵌套获取 v.mu 完成 manager 状态重置，
// 消除两次加锁之间的 TOCTOU 窗口。
func notifyServiceDestroyed(env uintptr) {
	androidMu.Lock()
	v := activeVPN
	activeVPN = nil
	androidFD = -1
	ch := fdReadyCh

	// 在持有 androidMu 的情况下立即处理 v 的状态，消除 TOCTOU 窗口。
	// 注意：notifyStateChange 内部通过 fyne.Do 异步调度，不会死锁。
	if v != nil {
		v.mu.Lock()
		v.active = false
		v.starting = false
		v.tunDoneCh = nil
		v.generation++
		v.notifyStateChange()
		v.mu.Unlock()
	}
	androidMu.Unlock()

	// 通知等待 FD 的 goroutine（fdReadyCh 已在上面捕获）。
	if ch != nil {
		select {
		case ch <- -1:
		default:
		}
	}

	// 释放缓存的 Activity GlobalRef：引用生命周期与服务会话对齐，避免旧实例被
	// 永久钉住；后续 JNI 入口会按 refresh-on-call 语义重新缓存最新 Activity。
	// 注意放在 v == nil 早退之前，保证无论是否有活跃 manager 都执行清理。
	C.goout_release_activity(C.uintptr_t(env))

	if v == nil {
		emitLog("[Android-VPN] notifyServiceDestroyed: no active VPN manager, nothing to clean up")
		return
	}

	emitLog("[Android-VPN] Java VpnService destroyed, syncing Go side (clearing activeVPN + stopping tun2socks)")

	// 停止 tun2socks 引擎，释放过期 TUN fd。
	// 本函数由 Java onDestroy/onTaskRemoved 经 JNI 调入，engine.Stop() 可能耗时
	// （gVisor netstack 关闭），同步执行会阻塞 Java 主线程并有 ANR 风险，
	// 故移入 goroutine（与 updateAndroidFD/readopt 的做法一致）。
	// 竞态说明：若新 Service 实例随后经 updateAndroidFD 启动新引擎，其内部
	// 会先 StopTun2Socks 再启动，天然覆盖此处异步停止的时序。
	go jni.StopTun2Socks()
}

// StopVPN 停止 tun2socks，并让 Android 宿主回收 TUN 接口。
//
// 锁顺序约定：先 androidMu 后 v.mu（与 notifyServiceDestroyed / fail() 一致），
// 避免死锁。在 androidMu 持有期间嵌套获取 v.mu 完成状态重置与 generation bump。
func (v *VPNServiceManager) StopVPN() error {
	// 第一步：在 androidMu 下检查是否仍需停止，并 bump generation。
	// generation bump 确保在途的 updateAndroidFD goroutine 判定为过期而跳过状态写。
	androidMu.Lock()
	needStop := v.active || activeVPN == v
	if needStop {
		// 在持有 androidMu 的情况下嵌套获取 v.mu，完成 generation bump 和状态重置。
		// generation bump 确保在途的 updateAndroidFD goroutine 判定为过期而跳过状态写。
		v.mu.Lock()
		v.generation++
		v.active = false
		v.starting = false
		v.tunDoneCh = nil
		v.notifyStateChange()
		v.mu.Unlock()

		androidFD = -1
		if activeVPN == v {
			activeVPN = nil
		}
		// 用户主动停止：清除可接管会话，防止后续杂散 fd 被误判为系统重建而自动恢复。
		lastAdoptSession = nil
	}
	androidMu.Unlock()

	if !needStop {
		return nil
	}

	v.emitLog("[Android-VPN] Stopping Android VpnService TUN tunnel")

	jni.StopTun2Socks()
	// 秒停接线：取消 StartTun2Socks 建立的代理 Context，使在途转发任务立即中止。
	jni.CancelProxyContext()
	triggerAndroidStopVpnService()

	return nil
}

// JNI 桥接: GoOutVpnService.java 的 nativeStartVPNWithFD -> updateAndroidFD
// socks 地址由 Go 侧单一持有(StartVPN 时绑定到 v.socksAddr,见 updateAndroidFD),
// 不接受 Java 回传:消除双源不一致与 jstring 解析面。
// ABI 约定:仅 android/arm64(release.yml 唯一目标),env/thiz 以 uintptr 承接指针参数。
//
//export Java_com_gzjjjfree_goout_GoOutVpnService_nativeStartVPNWithFD
func Java_com_gzjjjfree_goout_GoOutVpnService_nativeStartVPNWithFD(env uintptr, thiz uintptr, fd int) {
	emitLog("[Android-JNI] nativeStartVPNWithFD called from Android VpnService with FD=%d", fd)
	updateAndroidFD(fd)
}

// JNI 桥接: Java VpnService 销毁（onDestroy / onTaskRemoved）时通知 Go 侧同步清理
//
//export Java_com_gzjjjfree_goout_GoOutVpnService_nativeNotifyServiceDestroyed
func Java_com_gzjjjfree_goout_GoOutVpnService_nativeNotifyServiceDestroyed(env uintptr, thiz uintptr) {
	emitLog("[Android-JNI] nativeNotifyServiceDestroyed called")
	notifyServiceDestroyed(env)
}

// JNI 桥接: 用户拒绝或取消 VPN 授权，或建立接口失败
//
//export Java_com_gzjjjfree_goout_GoOutVpnService_nativeOnVpnPermissionDenied
func Java_com_gzjjjfree_goout_GoOutVpnService_nativeOnVpnPermissionDenied(env uintptr, thiz uintptr) {
	emitLog("[Android-JNI] nativeOnVpnPermissionDenied called")
	// 锁顺序约定：先 androidMu 后 v.mu（与 notifyServiceDestroyed / StartVPN / StopVPN 一致）。
	// 在 androidMu 持有期间嵌套获取 v.mu，消除两次加锁之间的 TOCTOU 窗口。
	androidMu.Lock()
	v := activeVPN
	activeVPN = nil
	androidFD = -1
	ch := fdReadyCh

	if v != nil {
		v.mu.Lock()
		v.active = false
		v.starting = false
		v.tunDoneCh = nil
		v.notifyStateChange()
		v.mu.Unlock()
	}
	androidMu.Unlock()

	// 通知等待 FD 的 goroutine。
	if ch != nil {
		select {
		case ch <- -1:
		default:
		}
	}
}

// JNI 桥接: Java VpnService 前台提升失败（不再静默降级）时通知 Go 侧记录 UI 可见告警。
// 前台身份缺失意味着息屏后服务可能因电池优化/ROM 限制被杀，需引导用户加白名单与自启动。
//
//export Java_com_gzjjjfree_goout_GoOutVpnService_nativeOnForegroundPromoteFailed
func Java_com_gzjjjfree_goout_GoOutVpnService_nativeOnForegroundPromoteFailed(env uintptr, thiz uintptr) {
	emitLog("[Android-VPN] WARNING: foreground promotion failed; service runs non-foreground and may be killed after screen off (battery optimization / ROM restriction). Request battery exemption and OEM autostart.")
}

// JNI 桥接: Java NetworkCallback 感知默认网络变化（Wi-Fi↔蜂窝切换），写入 UI 可见日志。
// 隧道死亡由 Java 看门狗主动 notifyServiceDestroyed 收敛；此处仅做状态可观测性，
// 不强制重拉核心（v2ray 内部对上游连接自带重连，盲目重启反而中断正常会话）。
//
//export Java_com_gzjjjfree_goout_GoOutVpnService_nativeOnNetworkChanged
func Java_com_gzjjjfree_goout_GoOutVpnService_nativeOnNetworkChanged(env uintptr, thiz uintptr, available int) {
	if available != 0 {
		emitLog("[Android-Net] default network available (uplink restored)")
	} else {
		emitLog("[Android-Net] default network lost; if tunnel dies, watchdog will sync cleanup")
	}
}
