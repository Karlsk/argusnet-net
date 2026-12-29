package bastion

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// S2 不完整输出语义：readUntilPrompt 状态机（管道驱动，测试进程扮演设备端）
// ---------------------------------------------------------------------------

// newPipedShell 构造仅由内存管道驱动的 vrpSSHShell：测试进程向 stdout 管道写
// 设备输出、从 stdin 管道读 Shell 下发的命令（如分页 'q'），client/session 留空。
func newPipedShell(t *testing.T) (*vrpSSHShell, io.Reader, io.Writer) {
	t.Helper()
	stdinR, stdinW, err := os.Pipe() // Shell 侧把命令写入 stdinW，测试从 stdinR 读取
	if err != nil {
		t.Fatalf("os.Pipe() stdin error = %v", err)
	}
	stdoutR, stdoutW, pipeErr := os.Pipe() // 测试把设备输出写入 stdoutW，Shell 从 stdoutR 读取
	if pipeErr != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		t.Fatalf("os.Pipe() stdout error = %v", pipeErr)
	}
	t.Cleanup(func() {
		// Shell 可能已自行 Close 其中一端，兜底关闭全部管道，重复关闭错误可安全忽略
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
	})
	return &vrpSSHShell{stdin: stdinW, stdout: stdoutR}, stdinR, stdoutW
}

func TestReadUntilPrompt_StreamCapMarksDirtyAndIncomplete(t *testing.T) {
	sh, _, stdoutW := newPipedShell(t)

	// 后台持续吐 320KB 设备输出；Shell 读满 256KB 上限即返回，读端随后被 Cleanup
	// 关闭，写入方以管道错误退出
	go func() {
		chunk := strings.Repeat("A", 4096)
		for i := 0; i < 80; i++ {
			if _, err := io.WriteString(stdoutW, chunk); err != nil {
				return // 读端已在上限截断后关闭，写入方自然退出
			}
		}
	}()

	raw, state, err := sh.readUntilPrompt(context.Background(), maxStreamReadBytes)
	if err != nil {
		t.Fatalf("readUntilPrompt() error = %v", err)
	}
	if !state.Dirty {
		t.Errorf("stream cap must mark Dirty (shell destroyed), got %+v", state)
	}
	if !state.Incomplete {
		t.Errorf("stream cap must mark Incomplete (output cut at 256KB), got %+v", state)
	}
	if len(raw) != maxStreamReadBytes {
		t.Errorf("raw length = %d, want capped %d", len(raw), maxStreamReadBytes)
	}
}

func TestReadUntilPrompt_MoreQuitMarksDirtyAndIncomplete(t *testing.T) {
	sh, stdinR, stdoutW := newPipedShell(t)

	// 模拟设备：吐第一页与 ---- More ----，等 Shell 下发 'q' 后直接给提示符收尾
	go func() {
		if _, err := io.WriteString(stdoutW, "display arp\r\nPage1-Line1\r\n  ---- More ----"); err != nil {
			return // Shell 已退出，终止模拟
		}
		q := make([]byte, 1)
		if _, err := io.ReadFull(stdinR, q); err != nil {
			return // Shell 提前关闭，终止模拟
		}
		// 收尾提示符写失败无碍（Shell 可能已销毁管道）
		_, _ = io.WriteString(stdoutW, "\r\n<NE8000-Mock>\r\n")
	}()

	raw, state, err := sh.readUntilPrompt(context.Background(), maxStreamReadBytes)
	if err != nil {
		t.Fatalf("readUntilPrompt() error = %v", err)
	}
	if !state.Dirty {
		t.Errorf("More 'q' quit must mark Dirty (shell destroyed), got %+v", state)
	}
	if !state.Incomplete {
		t.Errorf("More 'q' quit must mark Incomplete (later pages discarded), got %+v", state)
	}
	if !strings.Contains(raw, "Page1-Line1") {
		t.Errorf("raw output missing first page: %q", raw)
	}
}

func TestReadUntilPrompt_CleanPromptStaysClean(t *testing.T) {
	sh, _, stdoutW := newPipedShell(t)

	go func() {
		// 收尾写失败无碍（Shell 可能在读满后提前返回）
		_, _ = io.WriteString(stdoutW, "display clock\r\n2026-12-29 10:00:00\r\n<NE8000-Mock>\r\n")
	}()

	raw, state, err := sh.readUntilPrompt(context.Background(), maxStreamReadBytes)
	if err != nil {
		t.Fatalf("readUntilPrompt() error = %v", err)
	}
	if state != (ShellReadState{}) {
		t.Errorf("clean full output must stay Dirty=false Incomplete=false, got %+v", state)
	}
	if !strings.Contains(raw, "2026-12-29") {
		t.Errorf("raw output missing body: %q", raw)
	}
}

// ---------------------------------------------------------------------------
// S2 不完整输出语义：sshPool.Exec 向上层透出 incomplete 标记
// ---------------------------------------------------------------------------

func TestSSHPool_ExecReportsIncompleteAndDestroysShell(t *testing.T) {
	dialer := &mockDialer{
		dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
			return &mockShell{
				id: seq,
				execFn: func(_ context.Context, _ string) (string, ShellReadState, error) {
					// 模拟超 256KB 截断或 More 'q'：文本已返回但 Shell 脏且输出不完整
					return "PARTIAL-PAGE\r\n<NE-I>\r\n", ShellReadState{Dirty: true, Incomplete: true}, nil
				},
			}, nil
		},
	}
	p := newSSHPool(dialer, 30*time.Second)
	defer func() { _ = p.Close() }()

	target := DialTarget{Host: "10.0.0.20", Port: 22, Username: "u", CredSig: "sig-inc"}
	raw, incomplete, err := p.Exec(context.Background(), "NE-I", target, "display arp", maxStreamReadBytes)
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if !incomplete {
		t.Errorf("Exec() incomplete = false, want true for capped/More output")
	}
	if !strings.Contains(raw, "PARTIAL-PAGE") {
		t.Errorf("raw output lost: %q", raw)
	}
	p.mu.Lock()
	_, pooled := p.conns["NE-I"]
	p.mu.Unlock()
	if pooled {
		t.Error("incomplete shell must be destroyed, not returned to pool")
	}
	if !dialer.shells[0].closed.Load() {
		t.Error("incomplete shell must be closed")
	}
}

func TestSSHPool_ExecCleanShellNotIncomplete(t *testing.T) {
	dialer := &mockDialer{
		dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
			return &mockShell{
				id: seq,
				execFn: func(_ context.Context, _ string) (string, ShellReadState, error) {
					return "display arp\r\nFULL-OUTPUT\r\n<NE-C>\r\n", ShellReadState{}, nil
				},
			}, nil
		},
	}
	p := newSSHPool(dialer, 30*time.Second)
	defer func() { _ = p.Close() }()

	target := DialTarget{Host: "10.0.0.21", Port: 22, Username: "u", CredSig: "sig-clean"}
	raw, incomplete, err := p.Exec(context.Background(), "NE-C", target, "display arp", maxStreamReadBytes)
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if incomplete {
		t.Errorf("Exec() incomplete = true, want false for clean output")
	}
	if !strings.Contains(raw, "FULL-OUTPUT") {
		t.Errorf("raw output lost: %q", raw)
	}
	p.mu.Lock()
	_, pooled := p.conns["NE-C"]
	p.mu.Unlock()
	if !pooled {
		t.Error("clean shell must be released back to pool")
	}
	if dialer.shells[0].closed.Load() {
		t.Error("clean shell must NOT be closed")
	}
}
