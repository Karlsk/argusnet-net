package bastion

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
)

const testAESKey = "0123456789abcdef0123456789abcdef"

// ---------------------------------------------------------------------------
// Mock SSHShell / SSHDialer / DeviceLocator
// ---------------------------------------------------------------------------

type mockShell struct {
	id         int
	execFn     func(ctx context.Context, cmd string) (string, ShellReadState, error)
	closed     atomic.Bool
	closeCount atomic.Int32
}

func (s *mockShell) Exec(ctx context.Context, cmd string, _ int) (string, ShellReadState, error) {
	return s.execFn(ctx, cmd)
}

func (s *mockShell) Close() error {
	s.closed.Store(true)
	s.closeCount.Add(1)
	return nil
}

type mockDialer struct {
	mu       sync.Mutex
	shells   []*mockShell
	dialFn   func(ctx context.Context, target DialTarget, seq int) (*mockShell, error)
	dialHits atomic.Int32
}

func (d *mockDialer) Dial(ctx context.Context, target DialTarget) (SSHShell, error) {
	seq := int(d.dialHits.Add(1))
	sh, err := d.dialFn(ctx, target, seq)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.shells = append(d.shells, sh)
	d.mu.Unlock()
	return sh, nil
}

type staticLocator struct {
	devices map[string][2]string // uid -> {hostname, ip}
}

func (l *staticLocator) ResolveDevice(_ context.Context, uid string) (string, string, error) {
	if pair, ok := l.devices[uid]; ok {
		return pair[0], pair[1], nil
	}
	return "", "", ErrDeviceOrIPNotFound
}

func seedBastionRepo(ctx context.Context, t *testing.T, uid, hostIP, privLevel, authType, plainSecret string) repository.BastionRepository {
	t.Helper()
	repo := repository.NewMemBastionRepository()
	enc, err := crypto.EncryptAESGCM([]byte(testAESKey), plainSecret)
	if err != nil {
		t.Fatalf("EncryptAESGCM() error = %v", err)
	}
	cred := &repository.SSHCredential{
		CredName:        "cred-" + uid,
		SSHPort:         22,
		Username:        "netops",
		AuthType:        authType,
		EncryptedSecret: enc,
		PrivilegeLevel:  privLevel,
	}
	if err := repo.CreateCredential(ctx, cred); err != nil {
		t.Fatalf("CreateCredential() error = %v", err)
	}
	credID := cred.ID
	if err := repo.UpsertDeviceExtAttr(ctx, &repository.DeviceExtAttr{
		DeviceUID:       uid,
		SSHCredentialID: &credID,
		MgmtIPOverride:  hostIP,
	}); err != nil {
		t.Fatalf("UpsertDeviceExtAttr() error = %v", err)
	}
	return repo
}

// ---------------------------------------------------------------------------
// 1. 单设备 1+8 有界串行队列：6 并发全成功 + 12 并发第 10~12 条 Fast-Fail
// ---------------------------------------------------------------------------

func TestGateway_BoundedQueue_1Plus8_AndFastFail(t *testing.T) {
	repo := seedBastionRepo(context.Background(), t, "R1", "10.0.0.1", "READ_ONLY", "PASSWORD", "pass")
	var active atomic.Int32
	var maxActive atomic.Int32

	dialer := &mockDialer{
		dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
			return &mockShell{
				id: seq,
				execFn: func(_ context.Context, cmd string) (string, ShellReadState, error) {
					cur := active.Add(1)
					for {
						prev := maxActive.Load()
						if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
							break
						}
					}
					time.Sleep(15 * time.Millisecond)
					active.Add(-1)
					return cmd + "\r\nOK-" + cmd + "\r\n<R1>\r\n", ShellReadState{}, nil
				},
			}, nil
		},
	}

	gw := NewGateway(repo, nil, config.BastionConfig{
		AESKey:              testAESKey,
		EnforceReadonlyCred: true,
		PerDeviceQueueSize:  8,
		QueueWaitTimeoutSec: 5,
		IdleTTLSec:          60,
	}, dialer, nil)
	defer func() { _ = gw.Close() }()

	// A. 6 条不同命令并发 -> 全部串行依次成功且最大并行执行数 == 1
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := gw.ExecReadonlyCLI(context.Background(), ExecRequest{
				DeviceUID: "device:R1",
				Command:   fmt.Sprintf("display interface GE1/0/%d", idx),
				TraceID:   "tr-6",
				CallerID:  "agent-a",
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("6 concurrent distinct commands should all succeed, got error: %v", err)
		}
	}
	if maxActive.Load() != 1 {
		t.Errorf("max concurrent exec on same device = %d, want 1", maxActive.Load())
	}
	if dialer.dialHits.Load() != 1 {
		t.Errorf("AI pool should reuse 1 persistent VTY shell, dialHits = %d", dialer.dialHits.Load())
	}

	// B. 12 条不同命令并发（阻塞首个执行确保队列打满 1+8=9）-> 恰好 3 条立即 Fast-Fail ErrDeviceBusy
	releaseFirst := make(chan struct{})
	firstEntered := make(chan struct{})
	var firstOnce sync.Once
	dialer.shells[0].execFn = func(_ context.Context, cmd string) (string, ShellReadState, error) {
		firstOnce.Do(func() {
			close(firstEntered)
			<-releaseFirst
		})
		return cmd + "\r\nOK\r\n<R1>\r\n", ShellReadState{}, nil
	}

	var busyCount atomic.Int32
	var okCount atomic.Int32
	var wg12 sync.WaitGroup

	// 先发第 1 条占住执行位
	wg12.Add(1)
	go func() {
		defer wg12.Done()
		if _, err := gw.ExecReadonlyCLI(context.Background(), ExecRequest{
			DeviceUID: "R1",
			Command:   "display version",
			CallerID:  "agent-0",
		}); err == nil {
			okCount.Add(1)
		}
	}()
	<-firstEntered

	// 再发 11 条不同命令（共 12 条：1 执行 + 8 排队 = 9 放行，3 条立即被拒绝）
	for i := 1; i <= 11; i++ {
		wg12.Add(1)
		go func(idx int) {
			defer wg12.Done()
			_, err := gw.ExecReadonlyCLI(context.Background(), ExecRequest{
				DeviceUID: "R1",
				Command:   fmt.Sprintf("display clock %d", idx),
				CallerID:  "agent-storm",
			})
			if errors.Is(err, ErrDeviceBusy) {
				busyCount.Add(1)
			} else if err == nil {
				okCount.Add(1)
			} else {
				t.Errorf("unexpected error on cmd %d: %v", idx, err)
			}
		}(i)
	}

	// 等待 3 条快速拒绝完成再放行队列
	deadline := time.After(2 * time.Second)
	for busyCount.Load() < 3 {
		select {
		case <-deadline:
			close(releaseFirst)
			wg12.Wait()
			t.Fatalf("expected 3 fast-fail ErrDeviceBusy, got %d", busyCount.Load())
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	close(releaseFirst)
	wg12.Wait()

	if busyCount.Load() != 3 || okCount.Load() != 9 {
		t.Errorf("12 concurrent cmds: ok=%d busy=%d, want ok=9 busy=3", okCount.Load(), busyCount.Load())
	}
}

// ---------------------------------------------------------------------------
// 2. singleflight.DoChan 合并 + Caller A 取消不连坐 Caller B + 15s 缓存
// ---------------------------------------------------------------------------

func TestGateway_Singleflight_CoalesceCancelIsolation_AndCache(t *testing.T) {
	repo := seedBastionRepo(context.Background(), t, "R2", "10.0.0.2", "READ_ONLY", "PASSWORD", "pass")
	var execHits atomic.Int32
	releaseExec := make(chan struct{})
	execStarted := make(chan struct{})
	var startOnce sync.Once

	dialer := &mockDialer{
		dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
			return &mockShell{
				id: seq,
				execFn: func(_ context.Context, cmd string) (string, ShellReadState, error) {
					execHits.Add(1)
					startOnce.Do(func() { close(execStarted) })
					<-releaseExec
					return cmd + "\r\nShared-Output\r\n<R2>\r\n", ShellReadState{}, nil
				},
			}, nil
		},
	}

	now := time.Now()
	var nowMu sync.Mutex
	gw := NewGateway(repo, nil, config.BastionConfig{
		AESKey:              testAESKey,
		EnforceReadonlyCred: true,
	}, dialer, nil)
	gw.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	defer func() { _ = gw.Close() }()

	// Caller A（带短取消） + 4 个正常 Caller 同时查询同一命令
	ctxA, cancelA := context.WithCancel(context.Background())
	errA := make(chan error, 1)
	go func() {
		_, err := gw.ExecReadonlyCLI(ctxA, ExecRequest{DeviceUID: "R2", Command: "display isis peer", CallerID: "caller-A"})
		errA <- err
	}()
	<-execStarted

	var wg sync.WaitGroup
	peerRes := make([]*ExecResponse, 4)
	peerErr := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			peerRes[idx], peerErr[idx] = gw.ExecReadonlyCLI(context.Background(), ExecRequest{
				DeviceUID: "R2",
				Command:   "display isis peer",
				CallerID:  fmt.Sprintf("caller-%d", idx),
			})
		}(i)
	}

	time.Sleep(20 * time.Millisecond)
	// Caller A 提前取消，绝不能连坐其他 4 个 Caller
	cancelA()
	if err := <-errA; !errors.Is(err, context.Canceled) {
		t.Errorf("Caller A expected context.Canceled, got: %v", err)
	}

	close(releaseExec)
	wg.Wait()

	for i := 0; i < 4; i++ {
		if peerErr[i] != nil || peerRes[i] == nil || !strings.Contains(peerRes[i].RawOutput, "Shared-Output") {
			t.Fatalf("peer %d failed or wrong output: res=%+v err=%v", i, peerRes[i], peerErr[i])
		}
	}
	if execHits.Load() != 1 {
		t.Errorf("singleflight must coalesce 5 concurrent same cmds into 1 SSH exec, got %d", execHits.Load())
	}

	// 15s 内再次请求命中缓存（cached=true，不触发 SSH）
	cachedResp, err := gw.ExecReadonlyCLI(context.Background(), ExecRequest{
		DeviceUID: "R2",
		Command:   "display isis peer",
		CallerID:  "caller-cache",
	})
	if err != nil {
		t.Fatalf("cached call error = %v", err)
	}
	if !cachedResp.Cached || execHits.Load() != 1 {
		t.Errorf("expected cached=true and execHits=1, got cached=%v execHits=%d", cachedResp.Cached, execHits.Load())
	}
	cachedAudit, err := repo.GetAuditByID(context.Background(), cachedResp.AuditID)
	if err != nil {
		t.Fatalf("GetAuditByID(cached) error = %v", err)
	}
	if cachedAudit.ExecStatus != "CACHE_HIT" || cachedAudit.Hostname != "R2" || cachedAudit.MgmtIP != "10.0.0.2" {
		t.Errorf("CACHE_HIT audit missing host/ip: %+v", cachedAudit)
	}

	// 推进时钟 > 15s，缓存失效后应重新执行 SSH
	nowMu.Lock()
	now = now.Add(16 * time.Second)
	nowMu.Unlock()
	freshResp, err := gw.ExecReadonlyCLI(context.Background(), ExecRequest{
		DeviceUID: "R2",
		Command:   "display isis peer",
		CallerID:  "caller-fresh",
	})
	if err != nil || freshResp.Cached || execHits.Load() != 2 {
		t.Errorf("after 16s expected cache miss (cached=%v, execHits=%d, err=%v)", freshResp.Cached, execHits.Load(), err)
	}
}

// ---------------------------------------------------------------------------
// 3. 命令超时 / 脏状态触发脏 Shell 强制销毁不串话
// ---------------------------------------------------------------------------

func TestGateway_DirtyShellDestroyedOnTimeoutAndRebuild(t *testing.T) {
	repo := seedBastionRepo(context.Background(), t, "R3", "10.0.0.3", "READ_ONLY", "PASSWORD", "pass")

	dialer := &mockDialer{
		dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
			return &mockShell{
				id: seq,
				execFn: func(ctx context.Context, cmd string) (string, ShellReadState, error) {
					if seq == 1 {
						// 第 1 个 Shell 模拟卡死超时
						<-ctx.Done()
						return "PARTIAL-DIRTY-BYTES", ShellReadState{Dirty: true}, fmt.Errorf("%w: %w", ErrSSHExecutionFailed, ctx.Err())
					}
					return cmd + "\r\nCLEAN-FROM-SHELL-2\r\n<R3>\r\n", ShellReadState{}, nil
				},
			}, nil
		},
	}

	gw := NewGateway(repo, nil, config.BastionConfig{
		AESKey:              testAESKey,
		EnforceReadonlyCred: true,
	}, dialer, nil)
	gw.displayTimeout = 50 * time.Millisecond
	defer func() { _ = gw.Close() }()

	// 第 1 次命令超时
	_, err := gw.ExecReadonlyCLI(context.Background(), ExecRequest{DeviceUID: "R3", Command: "display version"})
	if !errors.Is(err, ErrSSHExecutionFailed) {
		t.Fatalf("first command expected timeout ErrSSHExecutionFailed, got: %v", err)
	}
	if !dialer.shells[0].closed.Load() {
		t.Fatal("timed-out dirty shell MUST be closed immediately")
	}

	// 第 2 次命令应自动新建第 2 条 Shell，输出完全干净无脏字符
	res2, err := gw.ExecReadonlyCLI(context.Background(), ExecRequest{DeviceUID: "R3", Command: "display clock"})
	if err != nil {
		t.Fatalf("second command after rebuild failed: %v", err)
	}
	if dialer.dialHits.Load() != 2 {
		t.Errorf("expected 2 dials (rebuild after dirty close), got %d", dialer.dialHits.Load())
	}
	if strings.Contains(res2.RawOutput, "PARTIAL-DIRTY-BYTES") || !strings.Contains(res2.RawOutput, "CLEAN-FROM-SHELL-2") {
		t.Errorf("rebuilt shell output contaminated: %q", res2.RawOutput)
	}
}

func TestPool_IdleCleanupAndCredSignatureInvalidation(t *testing.T) {
	now := time.Now()
	var mu sync.Mutex
	dialer := &mockDialer{
		dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
			return &mockShell{
				id: seq,
				execFn: func(_ context.Context, cmd string) (string, ShellReadState, error) {
					return cmd + "\r\nOK\r\n<R1>\r\n", ShellReadState{}, nil
				},
			}, nil
		},
	}
	p := newSSHPool(dialer, 10*time.Second)
	p.nowFn = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	defer func() { _ = p.Close() }()

	t1 := DialTarget{Host: "10.0.0.1", Port: 22, Username: "u1", CredSig: "sig-v1"}
	if _, _, err := p.Exec(context.Background(), "R1", t1, "display version", maxStreamReadBytes); err != nil {
		t.Fatalf("Exec #1 error = %v", err)
	}
	// 凭据签名变化 -> 关闭旧连接并重拨
	t2 := DialTarget{Host: "10.0.0.1", Port: 22, Username: "u1", CredSig: "sig-v2"}
	if _, _, err := p.Exec(context.Background(), "R1", t2, "display version", maxStreamReadBytes); err != nil {
		t.Fatalf("Exec #2 error = %v", err)
	}
	if !dialer.shells[0].closed.Load() || dialer.dialHits.Load() != 2 {
		t.Fatalf("cred change should close old shell and dial new one")
	}

	// 空闲超 TTL -> cleanupIdle 关闭释放 VTY
	mu.Lock()
	now = now.Add(15 * time.Second)
	mu.Unlock()
	p.cleanupIdle()
	if !dialer.shells[1].closed.Load() {
		t.Fatal("idle shell should be closed by cleanupIdle")
	}
}

// ---------------------------------------------------------------------------
// 4. 真实 loopback golang.org/x/crypto/ssh Mock SSH Server 端到端冒烟测试
// ---------------------------------------------------------------------------

func startMockHuaweiSSHServer(t *testing.T, expectedPass string, allowedPubKey ssh.PublicKey) (string, int, func()) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("new host signer: %v", err)
	}

	srvCfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == expectedPass {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if allowedPubKey != nil && string(key.Marshal()) == string(allowedPubKey.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("bad pubkey")
		},
	}
	srvCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}

	stopCh := make(chan struct{})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				select {
				case <-stopCh:
					return
				default:
					return
				}
			}
			go handleMockSSHConn(conn, srvCfg)
		}
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	cleanup := func() {
		close(stopCh)
		_ = ln.Close()
	}
	return host, port, cleanup
}

func handleMockSSHConn(raw net.Conn, cfg *ssh.ServerConfig) {
	defer func() { _ = raw.Close() }()
	sConn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	defer func() { _ = sConn.Close() }()
	go ssh.DiscardRequests(reqs)

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unknown")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer func() { _ = ch.Close() }()
			for req := range chReqs {
				switch req.Type {
				case "pty-req":
					_ = req.Reply(true, nil)
				case "shell":
					_ = req.Reply(true, nil)
					serveMockVRPShell(ch)
					return
				default:
					_ = req.Reply(false, nil)
				}
			}
		}()
	}
}

func serveMockVRPShell(rw io.ReadWriter) {
	_, _ = io.WriteString(rw, "Huawei Versatile Routing Platform Software\r\n<NE8000-Mock>\r\n")
	scanner := bufio.NewScanner(rw)
	for scanner.Scan() {
		cmd := strings.TrimSpace(scanner.Text())
		switch {
		case cmd == "screen-length 0 temporary":
			_, _ = io.WriteString(rw, "Info: The configuration takes effect on the current user terminal interface only.\r\n<NE8000-Mock>\r\n")
		case cmd == "display version":
			_, _ = io.WriteString(rw, cmd+"\r\nVRP (R) software, Version 8.230 (NE8000 V800R023C00)\r\n<NE8000-Mock>\r\n")
		case cmd == "display more-test":
			_, _ = io.WriteString(rw, cmd+"\r\nPage1-Line1\r\n  ---- More ----")
			// 读取客户端发来的 'q'
			buf := make([]byte, 1)
			_, _ = rw.Read(buf)
			_, _ = io.WriteString(rw, "\r\n<NE8000-Mock>\r\n")
		case cmd == "display dirty-prompt":
			_, _ = io.WriteString(rw, cmd+"\r\n[NE8000-Mock]\r\n")
		default:
			_, _ = io.WriteString(rw, cmd+"\r\nECHO:"+cmd+"\r\n<NE8000-Mock>\r\n")
		}
	}
}

func TestDefaultSSHDialer_MockSSHServer_EndToEnd(t *testing.T) {
	// 先验证华为兼容 SSH 算法列表：现代算法优先且包含 VRPv8 默认的 diffie-hellman-group-exchange-sha256
	sshCfg := huaweiCompatibleSSHConfig()
	foundGex256 := false
	for _, kex := range sshCfg.KeyExchanges {
		if kex == "diffie-hellman-group-exchange-sha256" {
			foundGex256 = true
			break
		}
	}
	if !foundGex256 {
		t.Fatalf("huaweiCompatibleSSHConfig() missing diffie-hellman-group-exchange-sha256: %v", sshCfg.KeyExchanges)
	}
	// 生成客户端 Ed25519 私钥用于验证 PRIVATE_KEY 模式
	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pubKey)
	if err != nil {
		t.Fatalf("new ssh pubkey: %v", err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(privKey, "")
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	privPEM := string(pem.EncodeToMemory(pemBlock))

	host, port, cleanup := startMockHuaweiSSHServer(t, "huawei-pass", sshPub)
	defer cleanup()

	dialer := NewDefaultSSHDialer()
	pool := newSSHPool(dialer, 30*time.Second)
	defer func() { _ = pool.Close() }()

	// 1. PASSWORD 模式正常执行并复用长连接
	passTarget := DialTarget{
		Host: host, Port: port, Username: "netops", AuthType: "PASSWORD", Secret: "huawei-pass",
		CredSig: ComputeCredSignature(host, port, "netops", "PASSWORD", "enc-pass"),
	}
	out1, _, err := pool.Exec(context.Background(), "NE1", passTarget, "display version", maxStreamReadBytes)
	if err != nil {
		t.Fatalf("PASSWORD Exec #1 error = %v", err)
	}
	if !strings.Contains(out1, "Version 8.230") {
		t.Errorf("unexpected output #1: %q", out1)
	}

	// 2. 命中 ---- More ---- 自动发 'q' 退出并销毁脏 Shell，输出在设备侧不完整
	outMore, incomplete, err := pool.Exec(context.Background(), "NE1", passTarget, "display more-test", maxStreamReadBytes)
	if err != nil || !strings.Contains(outMore, "Page1-Line1") {
		t.Fatalf("More test = (%q, %v)", outMore, err)
	}
	if !incomplete {
		t.Error("More 'q' quit must report incomplete=true at pool level")
	}
	pool.mu.Lock()
	_, stillPooled := pool.conns["NE1"]
	pool.mu.Unlock()
	if stillPooled {
		t.Error("shell that encountered ---- More ---- must be destroyed and not returned to pool")
	}

	// 3. 命中系统视图提示符 [NE8000-Mock] 返回错误并销毁脏 Shell
	if _, _, err := pool.Exec(context.Background(), "NE1", passTarget, "display dirty-prompt", maxStreamReadBytes); !errors.Is(err, ErrSSHExecutionFailed) {
		t.Errorf("dirty prompt expected ErrSSHExecutionFailed, got: %v", err)
	}

	// 4. PRIVATE_KEY 模式连接成功
	keyTarget := DialTarget{
		Host: host, Port: port, Username: "netops", AuthType: "PRIVATE_KEY", Secret: privPEM,
		CredSig: ComputeCredSignature(host, port, "netops", "PRIVATE_KEY", "enc-key"),
	}
	outKey, _, err := pool.Exec(context.Background(), "NE2", keyTarget, "display interface brief", maxStreamReadBytes)
	if err != nil || !strings.Contains(outKey, "ECHO:display interface brief") {
		t.Fatalf("PRIVATE_KEY Exec = (%q, %v)", outKey, err)
	}
}
