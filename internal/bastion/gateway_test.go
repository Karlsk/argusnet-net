package bastion

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

type stubParser struct {
	complete bool
	data     map[string]any
}

func (p *stubParser) Parse(_ string, _ string) (map[string]any, bool) {
	return p.data, p.complete
}

func TestGraphDeviceLocator(t *testing.T) {
	ctx := context.Background()
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 0)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	if err := gdb.BulkCreate(ctx, "default", []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:NJ-R01", Props: map[string]any{"hostname": "NJ-CORE-01", "management_ip": "10.1.1.1"}},
		{Labels: []string{"Device"}, URI: "device:NJ-R02", Props: map[string]any{"name": "NJ-EDGE-02", "mgmt_ip": "10.1.1.2"}},
	}, nil); err != nil {
		t.Fatalf("BulkCreate() error = %v", err)
	}

	loc := NewGraphDeviceLocator(gdb)
	h1, ip1, err := loc.ResolveDevice(ctx, "device:NJ-R01")
	if err != nil || h1 != "NJ-CORE-01" || ip1 != "10.1.1.1" {
		t.Fatalf("ResolveDevice(NJ-R01) = (%q, %q, %v)", h1, ip1, err)
	}
	h2, ip2, err := loc.ResolveDevice(ctx, "NJ-R02")
	if err != nil || h2 != "NJ-EDGE-02" || ip2 != "10.1.1.2" {
		t.Fatalf("ResolveDevice(NJ-R02) = (%q, %q, %v)", h2, ip2, err)
	}
	if _, _, err := loc.ResolveDevice(ctx, "MISSING"); !errors.Is(err, ErrDeviceOrIPNotFound) {
		t.Errorf("ResolveDevice(MISSING) error = %v, want ErrDeviceOrIPNotFound", err)
	}
}

func TestGateway_SecurityPrivilegeLocatorAndBinaryDegradation(t *testing.T) {
	ctx := context.Background()

	t.Run("WhitelistBlock_WritesAudit", func(t *testing.T) {
		repo := repository.NewMemBastionRepository()
		gw := NewGateway(repo, nil, config.BastionConfig{AESKey: testAESKey}, nil, nil)
		defer func() { _ = gw.Close() }()

		_, err := gw.ExecReadonlyCLI(ctx, ExecRequest{
			DeviceUID: "device:R1",
			Command:   "system-view",
			TraceID:   "tr-block",
			CallerID:  "p4-agent",
		})
		if !errors.Is(err, ErrCommandBlocked) {
			t.Fatalf("expected ErrCommandBlocked, got: %v", err)
		}
		audits, total, _ := repo.ListAudits(ctx, repository.BastionAuditFilter{TraceID: "tr-block"})
		if total != 1 || audits[0].ExecStatus != "BLOCKED_WHITELIST" || audits[0].ActorType != "AI_AGENT" {
			t.Fatalf("expected BLOCKED_WHITELIST audit, got: %+v", audits)
		}
	})

	t.Run("PrivilegeDenied_WhenEnforceReadonlyTrue", func(t *testing.T) {
		repo := seedBastionRepo(ctx, t, "R-RW", "10.0.0.9", "READ_WRITE", "PASSWORD", "pass")
		gw := NewGateway(repo, nil, config.BastionConfig{
			AESKey:              testAESKey,
			EnforceReadonlyCred: true,
		}, nil, nil)
		defer func() { _ = gw.Close() }()

		_, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-RW", Command: "display version"})
		if !errors.Is(err, ErrPrivilegeDenied) {
			t.Fatalf("expected ErrPrivilegeDenied, got: %v", err)
		}
	})

	t.Run("MissingCredential_And_MissingIP", func(t *testing.T) {
		repo := repository.NewMemBastionRepository()
		gw := NewGateway(repo, &staticLocator{devices: map[string][2]string{}}, config.BastionConfig{AESKey: testAESKey}, nil, nil)
		defer func() { _ = gw.Close() }()

		if _, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "NO-CRED", Command: "display version"}); !errors.Is(err, ErrCredentialNotFound) {
			t.Errorf("missing cred -> %v, want ErrCredentialNotFound", err)
		}

		// 有凭据但无 override IP 且图库无 IP -> ErrDeviceOrIPNotFound
		repoNoIP := seedBastionRepo(ctx, t, "NO-IP", "", "READ_ONLY", "PASSWORD", "pass")
		gwNoIP := NewGateway(repoNoIP, &staticLocator{devices: map[string][2]string{"NO-IP": {"NO-IP", ""}}}, config.BastionConfig{AESKey: testAESKey}, nil, nil)
		defer func() { _ = gwNoIP.Close() }()
		if _, err := gwNoIP.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "NO-IP", Command: "display version"}); !errors.Is(err, ErrDeviceOrIPNotFound) {
			t.Errorf("missing ip -> %v, want ErrDeviceOrIPNotFound", err)
		}
	})

	t.Run("MgmtIPOverridePriority_And_BinaryDegradation", func(t *testing.T) {
		repo := seedBastionRepo(ctx, t, "R-OVR", "192.168.99.99", "READ_ONLY", "PASSWORD", "pass")
		loc := &staticLocator{devices: map[string][2]string{"R-OVR": {"Core-Override", "10.0.0.1"}}}

		var dialedHost string
		dialer := &mockDialer{
			dialFn: func(_ context.Context, target DialTarget, seq int) (*mockShell, error) {
				dialedHost = target.Host
				return &mockShell{
					id: seq,
					execFn: func(_ context.Context, cmd string) (string, ShellReadState, error) {
						var b strings.Builder
						b.WriteString(cmd + "\r\n")
						for i := 1; i <= 200; i++ {
							b.WriteString(fmt.Sprintf("ROW-%03d data payload 0123456789012345678901234567890123456789\r\n", i))
						}
						b.WriteString("<Core-Override>\r\n")
						return b.String(), ShellReadState{}, nil
					},
				}, nil
			},
		}

		// 1) parser complete=true -> output_format="json"
		gwJSON := NewGateway(repo, loc, config.BastionConfig{AESKey: testAESKey, EnforceReadonlyCred: true}, dialer, &stubParser{
			complete: true,
			data:     map[string]any{"interfaces": 2},
		})
		defer func() { _ = gwJSON.Close() }()

		resJSON, err := gwJSON.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "device:R-OVR", Command: "display interface brief", TraceID: "tr-json"})
		if err != nil {
			t.Fatalf("ExecReadonlyCLI(json) error = %v", err)
		}
		if dialedHost != "192.168.99.99" {
			t.Errorf("mgmt_ip_override should take precedence over GraphDB IP, dialed = %q", dialedHost)
		}
		if resJSON.OutputFormat != "json" || resJSON.StructuredOutput["interfaces"] != 2 || resJSON.RawOutput != "" || resJSON.AuditID <= 0 {
			t.Errorf("unexpected json binary response: %+v", resJSON)
		}

		// 2) parser complete=false -> output_format="text" + truncated + ai_hint
		gwText := NewGateway(repo, loc, config.BastionConfig{AESKey: testAESKey, EnforceReadonlyCred: true}, dialer, &stubParser{complete: false})
		defer func() { _ = gwText.Close() }()

		resText, err := gwText.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-OVR", Command: "display bgp peer", TraceID: "tr-text"})
		if err != nil {
			t.Fatalf("ExecReadonlyCLI(text) error = %v", err)
		}
		if resText.OutputFormat != "text" || !resText.Truncated || resText.AIHint == "" || resText.StructuredOutput != nil {
			t.Errorf("unexpected text degraded response: %+v", resText)
		}
	})

	t.Run("QueueWaitTimeout_WritesQueueTimeoutAudit", func(t *testing.T) {
		repo := seedBastionRepo(ctx, t, "R-QT", "10.0.0.5", "READ_ONLY", "PASSWORD", "pass")
		release := make(chan struct{})
		entered := make(chan struct{})
		dialer := &mockDialer{
			dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
				return &mockShell{
					id: seq,
					execFn: func(_ context.Context, cmd string) (string, ShellReadState, error) {
						close(entered)
						<-release
						return cmd + "\r\nOK\r\n<R-QT>\r\n", ShellReadState{}, nil
					},
				}, nil
			},
		}

		gw := NewGateway(repo, nil, config.BastionConfig{AESKey: testAESKey, EnforceReadonlyCred: true}, dialer, nil)
		gw.queueWaitTimeout = 40 * time.Millisecond
		defer func() { _ = gw.Close() }()

		done1 := make(chan struct{})
		go func() {
			_, _ = gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-QT", Command: "display version"})
			close(done1)
		}()
		<-entered

		_, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-QT", Command: "display clock", TraceID: "tr-qt"})
		close(release)
		<-done1

		if !errors.Is(err, ErrQueueTimeout) {
			t.Fatalf("expected ErrQueueTimeout, got: %v", err)
		}
		audits, total, _ := repo.ListAudits(ctx, repository.BastionAuditFilter{TraceID: "tr-qt"})
		if total != 1 || audits[0].ExecStatus != "QUEUE_TIMEOUT" {
			t.Fatalf("expected QUEUE_TIMEOUT audit, got: %+v", audits)
		}
	})

	t.Run("ProbeCommand_EmptyUID_InvalidKey_And_DialValidation", func(t *testing.T) {
		repo := seedBastionRepo(ctx, t, "R-PROBE", "10.0.0.8", "READ_ONLY", "PASSWORD", "pass")
		dialer := &mockDialer{
			dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
				return &mockShell{
					id: seq,
					execFn: func(_ context.Context, cmd string) (string, ShellReadState, error) {
						return cmd + "\r\n5 packet(s) transmitted, 5 packet(s) received\r\n<R-PROBE>\r\n", ShellReadState{}, nil
					},
				}, nil
			},
		}
		gw := NewGateway(repo, nil, config.BastionConfig{AESKey: testAESKey, EnforceReadonlyCred: true}, dialer, nil)
		defer func() { _ = gw.Close() }()

		// 1. ping 探测命令走 probeTimeout 并正常返回
		res, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-PROBE", Command: "ping -c 3 10.0.0.1"})
		if err != nil || !strings.Contains(res.RawOutput, "5 packet(s) received") {
			t.Fatalf("ping exec = (%+v, %v)", res, err)
		}

		// 2. 空 UID 返回 ErrDeviceOrIPNotFound
		if _, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "device:", Command: "display version"}); !errors.Is(err, ErrDeviceOrIPNotFound) {
			t.Errorf("empty uid -> %v, want ErrDeviceOrIPNotFound", err)
		}

		// 3. 错误 AES 密钥导致凭据解密失败返回 ErrSSHExecutionFailed
		gwBadKey := NewGateway(repo, nil, config.BastionConfig{AESKey: "wrong-key-length"}, dialer, nil)
		defer func() { _ = gwBadKey.Close() }()
		if _, err := gwBadKey.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-PROBE", Command: "display version"}); !errors.Is(err, ErrSSHExecutionFailed) {
			t.Errorf("bad aes key -> %v, want ErrSSHExecutionFailed", err)
		}

		// 4. DefaultSSHDialer 参数与非法私钥/不可达端口错误处理
		realDialer := NewDefaultSSHDialer()
		if _, err := realDialer.Dial(ctx, DialTarget{Host: ""}); !errors.Is(err, ErrSSHExecutionFailed) {
			t.Errorf("empty host dial -> %v", err)
		}
		if _, err := realDialer.Dial(ctx, DialTarget{Host: "127.0.0.1", Port: 22, AuthType: "PRIVATE_KEY", Secret: "not-a-pem"}); !errors.Is(err, ErrSSHExecutionFailed) {
			t.Errorf("bad private key dial -> %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// S2 不完整输出语义：设备侧截断/分页退出的输出必须降级为 text、跳过解析并提示 AI
// ---------------------------------------------------------------------------

// newIncompleteDialer 返回一个所有 Exec 都返回“脏且不完整”输出的 mockDialer。
func newIncompleteDialer(output func() string) *mockDialer {
	return &mockDialer{
		dialFn: func(_ context.Context, _ DialTarget, seq int) (*mockShell, error) {
			return &mockShell{
				id: seq,
				execFn: func(_ context.Context, _ string) (string, ShellReadState, error) {
					// 模拟设备侧不完整输出（超 256KB 读流截断或 More 'q' 提前退出）
					return output(), ShellReadState{Dirty: true, Incomplete: true}, nil
				},
			}, nil
		},
	}
}

func TestGateway_IncompleteShellOutput_DegradesToTextAndSkipsParser(t *testing.T) {
	ctx := context.Background()
	repo := seedBastionRepo(ctx, t, "R-INC", "10.0.0.6", "READ_ONLY", "PASSWORD", "pass")
	loc := &staticLocator{devices: map[string][2]string{"R-INC": {"R-INC", "10.0.0.6"}}}
	dialer := newIncompleteDialer(func() string {
		return "display interface brief\r\nTRUNCATED-AT-DEVICE\r\n<R-INC>\r\n"
	})

	// parser 本可 complete=true 命中，残缺输出必须跳过解析
	gw := NewGateway(repo, loc, config.BastionConfig{AESKey: testAESKey, EnforceReadonlyCred: true}, dialer, &stubParser{
		complete: true,
		data:     map[string]any{"interfaces": 2},
	})
	defer func() { _ = gw.Close() }()

	res, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-INC", Command: "display interface brief", TraceID: "tr-inc"})
	if err != nil {
		t.Fatalf("ExecReadonlyCLI() error = %v", err)
	}
	if !res.Truncated {
		t.Errorf("incomplete device output must set Truncated=true: %+v", res)
	}
	if res.OutputFormat != "text" || res.StructuredOutput != nil {
		t.Errorf("parser must be skipped for incomplete output, got format=%q structured=%v", res.OutputFormat, res.StructuredOutput)
	}
	if !strings.Contains(res.AIHint, "设备侧输出不完整") {
		t.Errorf("AIHint must mention device-side incompleteness: %q", res.AIHint)
	}
	if strings.Contains(res.AIHint, "8KB") {
		t.Errorf("small output must not claim 8KB truncation: %q", res.AIHint)
	}
	if !strings.Contains(res.RawOutput, "TRUNCATED-AT-DEVICE") {
		t.Errorf("partial raw output must be preserved: %q", res.RawOutput)
	}

	// 不完整结果仍写缓存：同命令二次请求命中缓存且保留降级标记
	res2, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-INC", Command: "display interface brief", TraceID: "tr-inc-2"})
	if err != nil {
		t.Fatalf("cached ExecReadonlyCLI() error = %v", err)
	}
	if !res2.Cached || !res2.Truncated || res2.OutputFormat != "text" {
		t.Errorf("cached incomplete response lost degradation flags: %+v", res2)
	}
}

func TestGateway_IncompleteAndTruncated_BothHintsJoined(t *testing.T) {
	ctx := context.Background()
	repo := seedBastionRepo(ctx, t, "R-INC2", "10.0.0.7", "READ_ONLY", "PASSWORD", "pass")
	loc := &staticLocator{devices: map[string][2]string{"R-INC2": {"R-INC2", "10.0.0.7"}}}
	dialer := newIncompleteDialer(func() string {
		// 输出超过 8KB 清洗上限：设备侧不完整 + 网关 8KB 截断同时成立，两条提示必须都在
		return "display arp all\r\n" + strings.Repeat("ROW-LONG-PADDING-FOR-8KB-CUT-", 300) + "\r\n<R-INC2>\r\n"
	})
	gw := NewGateway(repo, loc, config.BastionConfig{AESKey: testAESKey, EnforceReadonlyCred: true}, dialer, nil)
	defer func() { _ = gw.Close() }()

	res, err := gw.ExecReadonlyCLI(ctx, ExecRequest{DeviceUID: "R-INC2", Command: "display arp all", TraceID: "tr-inc2"})
	if err != nil {
		t.Fatalf("ExecReadonlyCLI() error = %v", err)
	}
	if !res.Truncated {
		t.Errorf("incomplete + 8KB truncated output must set Truncated=true: %+v", res)
	}
	if !strings.Contains(res.AIHint, "设备侧输出不完整") || !strings.Contains(res.AIHint, "8KB") {
		t.Errorf("AIHint must contain both device-incomplete and 8KB hints: %q", res.AIHint)
	}
}
