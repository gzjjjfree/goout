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

// g_jvm / g_activity 是 C 全局变量，可能被多个 Go goroutine 通过 JNI 并发访问。
// 使用 C11 原子类型（_Atomic）保证指针读写的原子性，避免 nil 检查与赋值之间的
// data race（TSan 可检测）。注意：原子性只保证指针本身不撕裂，不保证"检查后使用"
// 的复合操作原子性——但这里的模式是"缓存一次、只写不读改写"，原子读写已足够。
static _Atomic(JavaVM *) g_jvm = NULL;
static _Atomic(jobject) g_activity = NULL;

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
    if (activity && !atomic_load_explicit(&g_activity, memory_order_acquire)) {
        jobject globalRef = (*env)->NewGlobalRef(env, activity);
        if (globalRef) {
            jobject expected_null = NULL;
            if (!atomic_compare_exchange_strong_explicit(&g_activity, &expected_null,
                    globalRef, memory_order_release, memory_order_acquire)) {
                // 其他线程已缓存，释放本次创建的 GlobalRef 防止泄漏。
                (*env)->DeleteGlobalRef(env, globalRef);
            }
        }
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
    jmethodID addMethod = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, list), "add", "(Ljava/lang/Object;)Z");
    if (!addMethod || !stringClass) {
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidSetProxyApps: GetMethodID add failed");
        (*env)->DeleteLocalRef(env, list);
        (*env)->DeleteLocalRef(env, cls);
        return;
    }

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
        __android_log_print(ANDROID_LOG_ERROR, GOOUT_LOG_TAG, "androidOpenAppClassification: invalid env=%p or activity=%p", envPtr, activityPtr);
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

var (
	androidMu sync.Mutex
	androidFD int = -1
	activeVPN *VPNServiceManager
	fdReadyCh chan int
)

func resetFDReadyChannel() {
	androidMu.Lock()
	fdReadyCh = make(chan int, 1)
	androidFD = -1
	androidMu.Unlock()
}

// emitLog 通过 activeVPN 的 onLog 回调把消息推入 UI 日志栏（若回调存在）。
// 同时保留 Go 标准 log 输出，确保 goout.log 文件仍记录完整日志。
func emitLog(format string, args ...any) {
	// 静默运行：惰性求值——先判断开关，关闭时不做 fmt.Sprintf 格式化、
	// 不写 goout.log、不触发回调，从源头切断日志产生。
	if !isServiceLogEnabled() {
		return
	}
	msg := fmt.Sprintf(format, args...)
	log.Printf("%s", msg)
	androidMu.Lock()
	v := activeVPN
	androidMu.Unlock()
	if v != nil && v.onLog != nil {
		v.onLog(msg)
	}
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

// InstalledApp 表示一个已安装的应用。
type InstalledApp struct {
	Name    string `json:"name"`
	Package string `json:"package"`
	System  bool   `json:"system"`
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
	androidMu.Unlock()

	if ch != nil {
		select {
		case ch <- fd:
		default:
		}
	}

	if v == nil {
		emitLog("[Android-VPN] updateAndroidFD(fd=%d): no active VPN manager, ignoring", fd)
		return
	}

	// 在持有 v.mu 的情况下同时读取 v 与其 socksAddr，确保二者属于同一个会话。
	// 这样即使后续 StopVPN→StartVPN 覆盖了全局 activeVPN/currentSocksAddr，
	// 本 goroutine 仍使用启动时绑定的地址，不会被后续会话污染。
	v.mu.Lock()
	socksToUse := v.socksAddr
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
		if err := jni.StartTun2Socks(fd, v.tunIP, v.gateway, socksToUse); err != nil {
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

// notifyServiceDestroyed 由 Java GoOutVpnService 在 onDestroy / onTaskRemoved
// （系统回收或任务清除）时通过 JNI 调用。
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
func notifyServiceDestroyed() {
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

	if v == nil {
		emitLog("[Android-VPN] notifyServiceDestroyed: no active VPN manager, nothing to clean up")
		return
	}

	emitLog("[Android-VPN] Java VpnService destroyed, syncing Go side (clearing activeVPN + stopping tun2socks)")

	// 停止 tun2socks 引擎，释放过期 TUN fd。
	jni.StopTun2Socks()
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
	}
	androidMu.Unlock()

	if !needStop {
		return nil
	}

	v.emitLog("[Android-VPN] Stopping Android VpnService TUN tunnel")

	jni.StopTun2Socks()
	triggerAndroidStopVpnService()

	return nil
}

// StartVPNWithFD 保留历史导出名以保持 ABI 兼容。
//
//export StartVPNWithFD
func StartVPNWithFD(fd int, socksAddr string) {
	emitLog("[Android-VPN] Received VpnService FD=%d (socks: %s)", fd, socksAddr)
	if socksAddr != "" {
		// 锁顺序约定：先 androidMu 后 v.mu（与其他路径一致）。
		// 将 socks 地址绑定到当前 manager 实例，供 updateAndroidFD 的 goroutine 使用。
		androidMu.Lock()
		if activeVPN != nil {
			activeVPN.mu.Lock()
			activeVPN.socksAddr = socksAddr
			activeVPN.mu.Unlock()
		}
		androidMu.Unlock()
	}
	updateAndroidFD(fd)
}

// JNI 桥接: GoOutVpnService.java 的 nativeStartVPNWithFD -> updateAndroidFD
//
//export Java_com_gzjjjfree_goout_GoOutVpnService_nativeStartVPNWithFD
func Java_com_gzjjjfree_goout_GoOutVpnService_nativeStartVPNWithFD(env uintptr, thiz uintptr, fd int, socksAddrPtr uintptr) {
	emitLog("[Android-JNI] nativeStartVPNWithFD called from Android VpnService with FD=%d", fd)
	updateAndroidFD(fd)
}

// JNI 桥接: Java VpnService 销毁（onDestroy / onTaskRemoved）时通知 Go 侧同步清理
//
//export Java_com_gzjjjfree_goout_GoOutVpnService_nativeNotifyServiceDestroyed
func Java_com_gzjjjfree_goout_GoOutVpnService_nativeNotifyServiceDestroyed(env uintptr, thiz uintptr) {
	emitLog("[Android-JNI] nativeNotifyServiceDestroyed called")
	notifyServiceDestroyed()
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
