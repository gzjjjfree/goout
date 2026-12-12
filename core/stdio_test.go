package core

import (
	"bufio"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// safeLogBuf 是并发安全的日志捕获缓冲：drainPipe 的 goroutine 写入，测试协程读取。
type safeLogBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *safeLogBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.WriteString(string(p))
}

func (s *safeLogBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// captureLog 将标准库 log 的输出重定向到并发安全缓冲并去掉时间戳前缀。
func captureLog(t *testing.T) *safeLogBuf {
	t.Helper()
	buf := &safeLogBuf{}
	oldOut := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	})
	return buf
}

// setLogEnabledForTest 打开日志开关并在测试结束后恢复原状。
func setLogEnabledForTest(t *testing.T) {
	t.Helper()
	prev := IsLogEnabled()
	SetLogEnabled(true)
	t.Cleanup(func() { SetLogEnabled(prev) })
}

// waitFor 轮询等待 cond 为真，超时即失败。
func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// TestReadStdioLineTruncatesOversizedLineKeepsBoundary 验证 readStdioLine：
// 超过上限的超长行被截断转发，但整行剩余内容仍被消费掉，后续行边界不被污染。
func TestReadStdioLineTruncatesOversizedLineKeepsBoundary(t *testing.T) {
	captureLog(t)

	oldMax := maxStdioLineBytes
	const readerSize = 16 // 小缓冲强制 ReadSlice 走 ErrBufferFull 分支
	maxStdioLineBytes = 8
	t.Cleanup(func() { maxStdioLineBytes = oldMax })

	payload := strings.Repeat("A", 500) // 远超 8 字节上限
	data := payload + "\nsecond\nthird"
	r := bufio.NewReaderSize(strings.NewReader(data), readerSize)

	line, err := readStdioLine(r)
	if err != nil {
		t.Fatalf("first line: unexpected error %v", err)
	}
	if !strings.HasPrefix(line, "AAAA") {
		t.Fatalf("first line lost its prefix: %q", truncateForTest(line))
	}
	if len(line) > maxStdioLineBytes+readerSize {
		t.Fatalf("oversized line not truncated: len=%d (cap=%d)", len(line), maxStdioLineBytes)
	}

	line2, err := readStdioLine(r)
	if err != nil || line2 != "second" {
		t.Fatalf("boundary corrupted after oversized line: got %q, err=%v", line2, err)
	}

	line3, err := readStdioLine(r)
	if !errors.Is(err, io.EOF) || line3 != "third" {
		t.Fatalf("tail fragment handling failed: got %q, err=%v", line3, err)
	}
}

// TestDrainPipeSurvivesMultiMBLine 是回归测试：旧实现用 bufio.Scanner（单行上限 1MB），
// 遇到超长行报 token-too-long 后静默退出、管道无人消费；新实现必须完整转发
// 超过 1MB 的行，并且继续转发其后的所有行。
func TestDrainPipeSurvivesMultiMBLine(t *testing.T) {
	buf := captureLog(t)
	setLogEnabledForTest(t)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	var target *os.File // 成功路径不使用，仅满足签名
	go drainPipe(r, &target, "stdout-test")

	const bigSize = 2 * 1024 * 1024 // 2MB > 旧 scanner 的 1MB 上限
	big := strings.Repeat("x", bigSize-8) + "END-MARK"
	if _, err := io.WriteString(w, big+"\nsecond line\n"); err != nil {
		t.Fatalf("write to pipe: %v", err)
	}
	_ = w.Close() // 关闭写端触发 EOF，drainPipe 应正常结束

	waitFor(t, func() bool {
		s := buf.String()
		return strings.Contains(s, "END-MARK") && strings.Contains(s, "second line")
	}, "multi-MB line and following line forwarded")
}

// failingReader 在若干次 Read 之后返回注入的错误，用于模拟管道读取失败。
type failingReader struct {
	chunks [][]byte
	idx    int
	err    error
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.idx >= len(f.chunks) {
		return 0, f.err
	}
	c := f.chunks[f.idx]
	f.idx++
	return copy(p, c), nil
}

func (f *failingReader) Close() error { return nil }

// TestDrainPipeRecoversOnReadError 验证：读取出现非 EOF 错误时绝不静默停止——
// 缓冲的部分数据尽力转发、错误被显式记录、捕获管道被重建（*target 换成新写端）。
func TestDrainPipeRecoversOnReadError(t *testing.T) {
	buf := captureLog(t)
	setLogEnabledForTest(t)

	fr := &failingReader{
		chunks: [][]byte{[]byte("line-one\n"), []byte("partial-no-newline")},
		err:    errors.New("boom-injected-read-error"),
	}
	var target *os.File
	go drainPipe(fr, &target, "stderr-test")

	waitFor(t, func() bool {
		s := buf.String()
		return strings.Contains(s, "line-one") &&
			strings.Contains(s, "管道读取失败") &&
			strings.Contains(s, "boom-injected-read-error") &&
			target != nil
	}, "error logged, partial line forwarded and pipe rebuilt")

	if !strings.Contains(buf.String(), "partial-no-newline") {
		t.Fatalf("partial buffered data was not forwarded: %q", buf.String())
	}
}

func truncateForTest(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}
