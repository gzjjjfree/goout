package core

import (
	"bufio"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"sync"
)

// stdioInitMu 保护 InstallStdioCapture / rebuildStdioPipe 的管道初始化过程
// （os.Pipe 创建 + os.Stdout/os.Stderr 重定向），防止并发调用时重复重定向或交错赋值。
// 注意：它不保护日志 I/O 写入本身——日志写入由 logWriter 内部的 logFileMu
// 以及 log.Print 自身的锁保护。
var stdioInitMu sync.Mutex

// maxStdioLineBytes 限制单行转发的最大字节数。超过该长度的行会被截断后转发，
// 但仍会继续读取并消费掉整行的剩余内容：既保证超长行不会中断管道读取，
// 也避免内存无限增长、并防止把残留的半个超长行误当成后续日志的开头。
// 声明为 var 便于测试缩小上限（生产保持 4 MB）。
var maxStdioLineBytes = 4 * 1024 * 1024 // 4 MB

// InstallStdioCapture 重定向进程的标准输出/标准错误，逐行注入到共享日志管道。
//
// v2ray-core 在启动阶段会把诊断日志（例如 "V2Ray X started"）通过它内部独立的
// 日志写入器直接写到终端。这条路径既不走 Go 标准 log 的 log.SetOutput，也不走
// 已注册的 v2log handler，因此只会显示在终端、进不了 UI 日志栏。
// 本函数把 stdout/stderr 切到管道后喂给同样的日志管道，补齐这部分输出。
//
// 请尽早调用（必须在启动 V2Ray / tun2socks 之前，推荐放在 main 函数最前面），
// 并且应在 SetupLogCapture 之后调用——否则 log 的默认输出仍指向 os.Stderr，
// drainPipe 内的错误日志会经由被捕获的 stderr 管道回流造成自激循环。
func InstallStdioCapture() {
	stdioInitMu.Lock()
	defer stdioInitMu.Unlock()

	redirect := func(target **os.File, name string) {
		r, w, err := os.Pipe()
		if err != nil {
			log.Printf("[StdioCapture] failed to redirect %s: %v", name, err)
			return
		}
		go drainPipe(r, target, name)
		*target = w
	}

	redirect(&os.Stdout, "stdout")
	redirect(&os.Stderr, "stderr")
}

// pipeReader 是 drainPipe 的输入抽象（*os.File 满足它），便于测试注入读错误。
type pipeReader interface {
	io.Reader
	Close() error
}

// drainPipe 持续读取管道 r，把每一行转发进日志链路，直到所有写端关闭（EOF）。
//
// target 指向本管道对应的重定向目标（&os.Stdout / &os.Stderr），name 用于日志。
// 关键约定：读取循环绝不静默退出——
//   - 单行再长也不会失败（手动按 '\n' 切行，超长行截断转发但继续消费整行）；
//   - 非 EOF 的读取错误会记录日志，并重建捕获管道恢复后续转发。
func drainPipe(r pipeReader, target **os.File, name string) {
	// 无论正常结束（EOF）、错误重建还是提前返回，都关闭读端避免 fd 泄漏。
	defer func() { _ = r.Close() }()

	reader := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := readStdioLine(reader)
		if line != "" {
			handleStdioLine(line)
		}
		switch {
		case err == nil:
			continue // 正常读完一行，继续。
		case errors.Is(err, io.EOF):
			// 所有写端都已关闭：正常结束（line 可能是不带换行的尾部片段，已转发）。
			return
		default:
			// 真实读取错误（fd 失效、EIO 等）：绝不静默停止。先尽力转发已缓冲的
			// 部分数据，再记录错误并重建管道，使后续写入重新进入捕获链路。
			log.Printf("[StdioCapture] %s 管道读取失败: %v；正在重建转发管道以恢复捕获", name, err)
			rebuildStdioPipe(target, name)
			return
		}
	}
}

// handleStdioLine 保持既有转发行为：静默模式下短路，空行丢弃，其余走 logWriter。
func handleStdioLine(line string) {
	if !IsLogEnabled() {
		return
	}
	if strings.TrimSpace(line) == "" {
		return
	}
	forwardToLog(line)
}

// readStdioLine 从 reader 读取一行（到 '\n' 为止，或遇到 EOF）。
//
// 与 bufio.Scanner 的本质区别：Scanner 对超过缓冲区上限（旧实现为 1MB）的行报
// ErrTooLong 并直接终止循环，导致管道无人消费、写端在填满 ~64KB OS 缓冲后永久
// 阻塞；本函数用 bufio.Reader.ReadSlice 手动累积切行——缓冲满且未见换行时只是
// 继续读下一块，超长行永远不会造成读取失败。超过 maxStdioLineBytes 的部分被
// 截断（只转发前缀），但剩余内容仍会被持续消费直到该行结束，避免污染后续行。
func readStdioLine(r *bufio.Reader) (string, error) {
	var sb strings.Builder
	truncated := false
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 && !truncated {
			sb.Write(chunk)
		}
		switch {
		case err == nil:
			// ReadSlice 成功时返回值包含末尾的 '\n'，去掉它以对齐旧 Scanner.Text() 行为。
			return strings.TrimSuffix(sb.String(), "\n"), nil
		case errors.Is(err, io.EOF):
			return sb.String(), io.EOF // 可能带有未换行的尾部片段。
		case errors.Is(err, bufio.ErrBufferFull):
			if !truncated && sb.Len() >= maxStdioLineBytes {
				truncated = true
				log.Printf("[StdioCapture] 检测到超过 %d 字节的超长行，转发内容已截断（继续消费以保持后续行边界）", maxStdioLineBytes)
			}
			continue // 缓冲满但未见换行：继续累积或丢弃，直到该行结束。
		default:
			return sb.String(), err // 真实读取错误，携带部分数据交给调用方处理。
		}
	}
}

// rebuildStdioPipe 在旧管道读取失败后重建捕获链路：新建管道、挂新的 drain goroutine、
// 把 *target（os.Stdout / os.Stderr）指向新写端。此后进程内的直接写入与之后启动的
// 子进程输出都会重新被捕获。注意：已经启动并继承旧写端 fd 的子进程仍持有旧管道，
// 无法在不重启它们的情况下恢复——这类残留由上面的错误日志显式暴露，不再静默。
func rebuildStdioPipe(target **os.File, name string) {
	stdioInitMu.Lock()
	defer stdioInitMu.Unlock()

	r, w, err := os.Pipe()
	if err != nil {
		log.Printf("[StdioCapture] %s 管道重建失败: %v（日志捕获保持关闭）", name, err)
		return
	}
	go drainPipe(r, target, name)
	*target = w
	log.Printf("[StdioCapture] %s 转发管道已重建，后续输出恢复捕获", name)
}

func forwardToLog(line string) {
	// 统一走 log.SetOutput 的 logWriter 路径：它负责写入 goout.log 与 UI 分发，
	// 避免 drainPipe 与 logWriter 并行写同一文件造成重复/竞争。
	log.Print(line + "\n")
}
