// jni/tun2socks.go
//
// 本文件封装 tun2socks v2 (xjasonlyu/tun2socks) 引擎的生命周期管理：
//   - InitProxyContext / CancelProxyContext：管理代理引擎的全局 Context，
//     用于点击"停止"时立即取消正在进行的转发任务（秒停）。
//   - StartTun2Socks / StopTun2Socks：通过 engineMu 串行化引擎的
//     Insert/Start/Stop 全局单例操作，防止并发交错破坏引擎状态。
//
// 注意：本文件不包含任何 JNI/CGO 绑定代码。Android 平台真正的 JNI 绑定
// （VpnService fd 获取、Java 侧回调等）位于 service/vpn_android.go 的
// cgo 块中；本文件仅负责纯 Go 侧的 tun2socks 引擎控制，供各平台
// （Android fd://、Windows tun://、Linux stub）复用。
package jni

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/xjasonlyu/tun2socks/v2/engine"
)

// 全局 Context 管理（用于点击停止时秒停）
var (
	proxyCtx    context.Context
	proxyCancel context.CancelFunc
	proxyMutex  sync.Mutex

	// logEnabled 是 jni 包内部的日志开关副本（atomic.Bool）。
	// 由 core 包在初始化/切换时通过 SetLogEnabled 同步，
	// 避免 jni → core 的循环导入。false 时日志调用在源头短路。
	logEnabled atomic.Bool
)

// SetLogEnabled 同步日志开关到 jni 包内部副本。
// 由 core 包在初始化/切换时调用，避免循环导入。
func SetLogEnabled(enabled bool) {
	logEnabled.Store(enabled)
}

// IsLogEnabled 原子读取 jni 包内部日志开关。
func IsLogEnabled() bool {
	return logEnabled.Load()
}

func InitProxyContext() {
	proxyMutex.Lock()
	defer proxyMutex.Unlock()
	if proxyCancel != nil {
		proxyCancel()
	}
	proxyCtx, proxyCancel = context.WithCancel(context.Background())
}

func CancelProxyContext() {
	proxyMutex.Lock()
	defer proxyMutex.Unlock()
	if proxyCancel != nil {
		proxyCancel()
		proxyCancel = nil
	}
}

// engineMu 串行化 tun2socks 引擎的全局操作（Insert/Start/Stop）。
//
// tun2socks 的 engine.Insert/Start/Stop 是全局单例操作，无内部同步。
// Android 路径下 updateAndroidFD 的 goroutine 会并发调用 StartTun2Socks，
// 而 StopVPN 会调用 StopTun2Socks；两者交错执行 Insert/Start/Stop 会破坏
// 引擎全局状态（例如 Stop 后另一个 goroutine 又 Insert/Start 导致重复启动）。
// engineRun 记录引擎当前是否处于运行态，供并发调用做幂等判断。
var (
	engineMu  sync.Mutex
	engineRun bool
)

// StartTun2Socks starts the embedded tun2socks engine (gVisor netstack) with xjasonlyu/tun2socks v2.
//
// 所有引擎调用通过 engineMu 串行化，避免 Android 路径下 updateAndroidFD 的
// goroutine 与 StopVPN 的 StopTun2Socks 交错执行 Insert/Start/Stop 而破坏引擎全局状态。
func StartTun2Socks(fd int, tunAddr, gateway, socksServer string) error {
	// 静默运行：惰性求值——先判断开关，关闭时不做 fmt.Sprintf 格式化。
	enabled := logEnabled.Load()
	if enabled {
		log.Printf("[Tun2Socks] StartTun2Socks called: fd=%d, tun=%s, gateway=%s, socks=%s", fd, tunAddr, gateway, socksServer)
	}

	engineMu.Lock()
	defer engineMu.Unlock()

	if engineRun {
		if enabled {
			log.Printf("[Tun2Socks] StartTun2Socks called but engine already running; ignoring")
		}
		return nil
	}

	var deviceStr string
	if fd >= 0 {
		// 真实 fd（Android VpnService 提供）：直接用 fd:// 启动引擎。
		deviceStr = fmt.Sprintf("fd://%d", fd)
	} else if runtime.GOOS == "windows" {
		deviceStr = "tun://GoOutTUN"
	} else if runtime.GOOS == "linux" {
		// Linux 分支：当前没有真实 TUN fd 来源（无 VpnService/TUN 接口），
		// 明确 stub 语义——不伪装成真实 TUN，直接返回错误，避免引擎在错误设备上 panic。
		return fmt.Errorf("linux tun2socks stub: no real TUN fd available (fd=%d); requires a real TUN fd source (e.g. VpnService/TUN interface)", fd)
	} else {
		deviceStr = "tun://tun0"
	}

	proxyURL := socksServer
	if !strings.Contains(proxyURL, "://") {
		proxyURL = "socks5://" + proxyURL
	}

	// 设备校验通过后、引擎插入前建立可取消 Context（顶替上一次会话残留）：
	// 启动必然失败的分支（如 Linux stub）不会留下无人取消的 Context；
	// StopVPN 路径经 CancelProxyContext 取消它，实现"秒停"语义的接线闭环。
	InitProxyContext()

	if enabled {
		log.Printf("[Tun2Socks] Inserting engine config: Device=%s, Proxy=%s", deviceStr, proxyURL)
	}

	// engine.Insert / engine.Start 在错误设备（如 Android 上 fd=-1 时构造出的
	// tun://tun0）上可能 panic。用 recover 将 panic 转为 error 返回，避免冒泡到
	// 上层 goroutine 导致整个进程闪退。
	var insertErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				insertErr = fmt.Errorf("tun2socks engine.Insert panic: %v", r)
			}
		}()
		// LogLevel 随日志开关切换：静默时传 "silent"（tun2socks ParseLevel 合法值），
		// 引擎日志源头静默，消除格式化与 stdout 管道输出开销；开启日志时保持 "info"。
		logLevel := "info"
		if !enabled {
			logLevel = "silent"
		}
		engine.Insert(&engine.Key{
			Device:   deviceStr,
			Proxy:    proxyURL,
			LogLevel: logLevel,
		})
	}()
	if insertErr != nil {
		return insertErr
	}

	var startErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				startErr = fmt.Errorf("tun2socks engine.Start panic: %v", r)
			}
		}()
		engine.Start()
	}()
	if startErr != nil {
		return startErr
	}

	engineRun = true
	if enabled {
		log.Println("[Tun2Socks] tun2socks engine started successfully.")
	}
	return nil
}

// StopTun2Socks stops the tun2socks engine.
//
// 同样通过 engineMu 串行化，避免与并发 StartTun2Socks 交错执行而破坏引擎全局状态。
// 返回 true 表示引擎确实被停止（或本来就没运行），false 表示 Stop 过程中发生 panic
// 且引擎状态不确定。调用方可据此决定是否继续启动新引擎。
func StopTun2Socks() bool {
	enabled := logEnabled.Load()
	if enabled {
		log.Println("[Tun2Socks] Stopping tun2socks engine...")
	}

	engineMu.Lock()
	defer engineMu.Unlock()

	if !engineRun {
		if enabled {
			log.Println("[Tun2Socks] StopTun2Socks called but engine not running; ignoring")
		}
		return true
	}

	var stopErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				stopErr = fmt.Errorf("tun2socks engine.Stop panic: %v", r)
				if enabled {
					log.Printf("[Tun2Socks] Stop panic recovered: %v", r)
				}
			}
		}()
		engine.Stop()
	}()

	// 无论 Stop 是否 panic，都标记引擎为未运行（保守策略：
	// 若 Stop panic，引擎可能处于半停止状态，标记为未运行让下次 Start 重新初始化）。
	engineRun = false
	if stopErr != nil {
		if enabled {
			log.Printf("[Tun2Socks] Stop completed with error: %v", stopErr)
		}
		return false
	}
	if enabled {
		log.Println("[Tun2Socks] tun2socks engine stopped.")
	}
	return true
}

// IsEngineRunning 返回 tun2socks 引擎当前是否处于运行状态。
// 供调用方在重启引擎前验证旧引擎已停止。
func IsEngineRunning() bool {
	engineMu.Lock()
	defer engineMu.Unlock()
	return engineRun
}
