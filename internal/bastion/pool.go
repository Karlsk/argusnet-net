package bastion

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	defaultDialTimeout = 10 * time.Second
	defaultIdleTTL     = 180 * time.Second
	maxStreamReadBytes = 256 * 1024 // 256KB 单次读流上限
)

var (
	dirtySystemPromptRe = regexp.MustCompile(`(?m)^\s*\[[^\[\]\r\n]+\]\s*$`)
	confirmPromptRe     = regexp.MustCompile(`(?i)\[y/n\]\s*:?\s*$`)
)

// DialTarget 封装建连目标设备与解密后的认证信息（仅驻留内存，严禁打印日志）。
type DialTarget struct {
	Host     string
	Port     int
	Username string
	AuthType string // PASSWORD | PRIVATE_KEY
	Secret   string
	CredSig  string
}

// ComputeCredSignature 计算目标连接指纹（用于凭据/目标变更时失效旧长连接，不暴露明文）。
func ComputeCredSignature(host string, port int, username, authType, encryptedSecret string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s:%s:%s", host, port, username, authType, encryptedSecret)))
	return hex.EncodeToString(sum[:])
}

// ShellReadState 描述一次 Shell 命令读取结束后的流状态，供连接池与网关区分
// “脏 Shell 必须销毁”与“输出不完整但仍返回给调用方”两种脏情形。
type ShellReadState struct {
	// Dirty 表示 Shell 已不可信（超时、断流、脏提示符、读流截断或分页退出），
	// 必须立即 Close() 销毁，绝不放回复用池。
	Dirty bool
	// Incomplete 表示返回的输出不完整：超过读流上限被截断，或分页提示被 'q'
	// 提前退出丢弃了后续页。Incomplete 为 true 时 Dirty 必为 true；
	// 上层仅在 err == nil 时关注 Incomplete，错误路径一律以错误为准。
	Incomplete bool
}

// SSHShell 抽象单条 AI 专属只读交互式 Shell，便于连接池与单元测试解耦。
type SSHShell interface {
	Exec(ctx context.Context, cmd string, maxBytes int) (rawOutput string, state ShellReadState, err error)
	Close() error
}

// SSHDialer 抽象 SSH 建连工厂。
type SSHDialer interface {
	Dial(ctx context.Context, target DialTarget) (SSHShell, error)
}

// ---------------------------------------------------------------------------
// 真实 golang.org/x/crypto/ssh 拨号与 VRPv8 Shell 实现（100% BSD-3 净室自研）
// ---------------------------------------------------------------------------

type defaultSSHDialer struct{}

// NewDefaultSSHDialer 返回基于 golang.org/x/crypto/ssh 的生产级只读 SSH 拨号器。
func NewDefaultSSHDialer() SSHDialer {
	return &defaultSSHDialer{}
}

func (d *defaultSSHDialer) Dial(ctx context.Context, target DialTarget) (SSHShell, error) {
	setup, err := dialSSHSession(ctx, target, sshTerminal{name: "vt100", rows: 50, cols: 200, echo: 0})
	if err != nil {
		return nil, err
	}
	sh := &vrpSSHShell{
		client:  setup.client,
		session: setup.session,
		stdin:   setup.stdin,
		stdout:  setup.stdout,
	}

	// 读取初始欢迎语与用户视图提示符 <sysname>，并下发 screen-length 0 temporary 关闭分页
	if _, st, err := sh.readUntilPrompt(ctx, maxStreamReadBytes); err != nil || st.Dirty {
		_ = sh.Close()
		return nil, fmt.Errorf("%w: wait initial prompt: %w", ErrSSHExecutionFailed, err)
	}
	if _, st, err := sh.Exec(ctx, "screen-length 0 temporary", maxStreamReadBytes); err != nil || st.Dirty {
		_ = sh.Close()
		return nil, fmt.Errorf("%w: disable paging failed: %w", ErrSSHExecutionFailed, err)
	}

	return sh, nil
}

// huaweiCompatibleSSHConfig 在保留现代默认算法优先的前提下，追加华为 VRPv8/VRPv5 常见兼容算法
// （如 NE8000 默认仅开启的 diffie-hellman-group-exchange-sha256，以及老设备 CBC/SHA1 套件）。
func huaweiCompatibleSSHConfig() ssh.Config {
	var cfg ssh.Config
	cfg.SetDefaults()
	cfg.KeyExchanges = appendUniqueAlgorithms(cfg.KeyExchanges,
		"diffie-hellman-group-exchange-sha256",
		"diffie-hellman-group-exchange-sha1",
		"diffie-hellman-group14-sha256",
		"diffie-hellman-group14-sha1",
		"diffie-hellman-group1-sha1",
	)
	cfg.Ciphers = appendUniqueAlgorithms(cfg.Ciphers,
		"aes128-ctr",
		"aes192-ctr",
		"aes256-ctr",
		"aes128-cbc",
		"aes256-cbc",
	)
	cfg.MACs = appendUniqueAlgorithms(cfg.MACs,
		"hmac-sha2-256",
		"hmac-sha2-512",
		"hmac-sha1",
	)
	return cfg
}

func appendUniqueAlgorithms(base []string, extras ...string) []string {
	out := append([]string(nil), base...)
	for _, alg := range extras {
		exists := false
		for _, cur := range out {
			if cur == alg {
				exists = true
				break
			}
		}
		if !exists {
			out = append(out, alg)
		}
	}
	return out
}

func buildSSHAuthMethods(target DialTarget) ([]ssh.AuthMethod, error) {
	switch strings.ToUpper(target.AuthType) {
	case "PRIVATE_KEY":
		signer, err := ssh.ParsePrivateKey([]byte(target.Secret))
		if err != nil {
			return nil, fmt.Errorf("%w: parse private key: %w", ErrSSHExecutionFailed, err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	default:
		return []ssh.AuthMethod{
			ssh.Password(target.Secret),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = target.Secret
				}
				return answers, nil
			}),
		}, nil
	}
}

type vrpSSHShell struct {
	client    *ssh.Client
	session   *ssh.Session
	stdin     io.WriteCloser
	stdout    io.Reader
	closeOnce sync.Once
}

func (s *vrpSSHShell) Exec(ctx context.Context, cmd string, maxBytes int) (string, ShellReadState, error) {
	if maxBytes <= 0 {
		maxBytes = maxStreamReadBytes
	}
	if _, err := io.WriteString(s.stdin, cmd+"\n"); err != nil {
		return "", ShellReadState{Dirty: true}, fmt.Errorf("%w: write command: %w", ErrSSHExecutionFailed, err)
	}
	return s.readUntilPrompt(ctx, maxBytes)
}

func (s *vrpSSHShell) readUntilPrompt(ctx context.Context, maxBytes int) (string, ShellReadState, error) {
	done := make(chan struct{})
	defer close(done)

	// 超时或取消时主动关闭底层连接，确保阻塞 Read 立即退出不泄漏 goroutine
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-done:
		}
	}()

	var buf bytes.Buffer
	chunk := make([]byte, 4096)
	sawMore := false

	for {
		n, err := s.stdout.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			cur := buf.String()

			// 1. 256KB 读流上限防爆内存：标记 Dirty 销毁 Shell 杜绝残留串话，并标记 Incomplete 表示输出不完整
			if buf.Len() > maxBytes {
				return cur[:maxBytes], ShellReadState{Dirty: true, Incomplete: true}, nil
			}

			// 2. 残留分页提示 ---- More ----：立即发送 'q' 退出分页并标记 dirty
			if moreMarkerRe.MatchString(cur) && !sawMore {
				sawMore = true
				_, _ = io.WriteString(s.stdin, "q")
			}

			cleanTail := lastNonEmptyLine(ansiEscapeRe.ReplaceAllString(cur, ""))
			// 3. 检测非预期的系统视图 [sysname] 或交互确认 [Y/N] -> 脏 Shell 必须销毁
			if dirtySystemPromptRe.MatchString(cleanTail) || confirmPromptRe.MatchString(cleanTail) {
				return cur, ShellReadState{Dirty: true}, fmt.Errorf("%w: dirty shell prompt detected (%q)", ErrSSHExecutionFailed, cleanTail)
			}
			// 4. 完整读到用户视图提示符 <sysname>；sawMore 表示本轮曾用 'q' 退出分页：
			// Shell 同样不可复用（Dirty），且后续分页内容被丢弃（Incomplete）
			if userPromptLine.MatchString(cleanTail) {
				return cur, ShellReadState{Dirty: sawMore, Incomplete: sawMore}, nil
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return buf.String(), ShellReadState{Dirty: true}, fmt.Errorf("%w: %w", ErrSSHExecutionFailed, ctx.Err())
			}
			if errors.Is(err, io.EOF) {
				return buf.String(), ShellReadState{Dirty: true}, fmt.Errorf("%w: unexpected eof before prompt", ErrSSHExecutionFailed)
			}
			return buf.String(), ShellReadState{Dirty: true}, fmt.Errorf("%w: read shell: %w", ErrSSHExecutionFailed, err)
		}
	}
}

func lastNonEmptyLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}

func (s *vrpSSHShell) Close() error {
	var err error
	s.closeOnce.Do(func() {
		if s.stdin != nil {
			_ = s.stdin.Close()
		}
		if s.session != nil {
			_ = s.session.Close()
		}
		if s.client != nil {
			err = s.client.Close()
		}
	})
	return err
}

// ---------------------------------------------------------------------------
// AI 专属 SSH 长连接池（与人类 WebSSH 100% 物理隔离，每设备最多占 1 条 VTY）
// ---------------------------------------------------------------------------

type pooledShell struct {
	shell    SSHShell
	credSig  string
	lastUsed time.Time
}

type sshPool struct {
	mu      sync.Mutex
	dialer  SSHDialer
	idleTTL time.Duration
	conns   map[string]*pooledShell
	stopCh  chan struct{}
	stopped sync.Once
	nowFn   func() time.Time
}

func newSSHPool(dialer SSHDialer, idleTTL time.Duration) *sshPool {
	if dialer == nil {
		dialer = NewDefaultSSHDialer()
	}
	if idleTTL <= 0 {
		idleTTL = defaultIdleTTL
	}
	p := &sshPool{
		dialer:  dialer,
		idleTTL: idleTTL,
		conns:   make(map[string]*pooledShell),
		stopCh:  make(chan struct{}),
		nowFn:   time.Now,
	}
	go p.reapLoop()
	return p
}

func (p *sshPool) reapLoop() {
	interval := p.idleTTL / 3
	if interval < 50*time.Millisecond {
		interval = 50 * time.Millisecond
	}
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			p.cleanupIdle()
		case <-p.stopCh:
			return
		}
	}
}

func (p *sshPool) cleanupIdle() {
	now := p.nowFn()
	var expired []SSHShell

	p.mu.Lock()
	for uid, entry := range p.conns {
		if now.Sub(entry.lastUsed) >= p.idleTTL {
			expired = append(expired, entry.shell)
			delete(p.conns, uid)
		}
	}
	p.mu.Unlock()

	for _, sh := range expired {
		_ = sh.Close()
	}
}

// Exec 在单设备串行保护下复用或新建 AI 专属 Shell 执行命令；
// 凡超时、取消、断流或脏状态（state.Dirty）一律立即 Close() 销毁，绝不放回复用。
// 返回的 incomplete 仅在 err 为 nil 时有意义：true 表示输出在设备侧已不完整
// （超 256KB 读流上限截断或分页提示被 'q' 提前退出），上层不得把内容当作全量结果。
func (p *sshPool) Exec(ctx context.Context, deviceUID string, target DialTarget, cmd string, maxBytes int) (string, bool, error) {
	sh, err := p.acquire(ctx, deviceUID, target)
	if err != nil {
		return "", false, err
	}

	raw, state, execErr := sh.Exec(ctx, cmd, maxBytes)
	if execErr != nil || state.Dirty || ctx.Err() != nil {
		// 脏 Shell 强销毁铁律：立即 Close，绝不归还池中
		if closeErr := sh.Close(); closeErr != nil {
			slog.Warn("bastion pool: close dirty shell failed", "device_uid", deviceUID, "error", closeErr)
		}
		if execErr != nil {
			return raw, false, execErr
		}
		if ctx.Err() != nil {
			return raw, false, fmt.Errorf("%w: %w", ErrSSHExecutionFailed, ctx.Err())
		}
		// Dirty 但读到了截断后的合法文本（如超 256KB 或触发 More 'q'）仍返回文本，旧 Shell 已销毁；
		// Incomplete 透传给上层用于降级提示
		return raw, state.Incomplete, nil
	}

	p.release(deviceUID, sh, target.CredSig)
	return raw, false, nil
}

func (p *sshPool) acquire(ctx context.Context, deviceUID string, target DialTarget) (SSHShell, error) {
	var stale SSHShell

	p.mu.Lock()
	if entry, ok := p.conns[deviceUID]; ok {
		delete(p.conns, deviceUID)
		if entry.credSig == target.CredSig && p.nowFn().Sub(entry.lastUsed) < p.idleTTL {
			p.mu.Unlock()
			return entry.shell, nil
		}
		stale = entry.shell
	}
	p.mu.Unlock()

	if stale != nil {
		_ = stale.Close()
	}
	return p.dialer.Dial(ctx, target)
}

func (p *sshPool) release(deviceUID string, sh SSHShell, credSig string) {
	var replaced SSHShell
	p.mu.Lock()
	if old, ok := p.conns[deviceUID]; ok {
		replaced = old.shell
	}
	p.conns[deviceUID] = &pooledShell{
		shell:    sh,
		credSig:  credSig,
		lastUsed: p.nowFn(),
	}
	p.mu.Unlock()

	if replaced != nil {
		_ = replaced.Close()
	}
}

func (p *sshPool) Close() error {
	p.stopped.Do(func() {
		close(p.stopCh)
	})
	var toClose []SSHShell
	p.mu.Lock()
	for uid, entry := range p.conns {
		toClose = append(toClose, entry.shell)
		delete(p.conns, uid)
	}
	p.mu.Unlock()

	for _, sh := range toClose {
		_ = sh.Close()
	}
	return nil
}
