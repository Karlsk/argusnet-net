package handlers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
)

const testWebSSHAESKey = "0123456789abcdef0123456789abcdef"

type staticDeviceLocator struct {
	devices map[string][2]string // uid -> [hostname, mgmtIP]
}

func (l *staticDeviceLocator) ResolveDevice(_ context.Context, deviceUID string) (string, string, error) {
	if pair, ok := l.devices[deviceUID]; ok {
		return pair[0], pair[1], nil
	}
	return "", "", bastion.ErrDeviceOrIPNotFound
}

type fakeInteractiveShell struct {
	outR      *io.PipeReader
	outW      *io.PipeWriter
	mu        sync.Mutex
	writes    bytes.Buffer
	resizes   [][2]int
	closed    atomic.Bool
	onWrite   func(p []byte, out io.Writer)
	closeOnce sync.Once
}

func newFakeInteractiveShell(banner string, onWrite func(p []byte, out io.Writer)) *fakeInteractiveShell {
	r, w := io.Pipe()
	sh := &fakeInteractiveShell{
		outR:    r,
		outW:    w,
		onWrite: onWrite,
	}
	if banner != "" {
		go func() {
			_, _ = w.Write([]byte(banner))
		}()
	}
	return sh
}

func (s *fakeInteractiveShell) Read(p []byte) (int, error) {
	return s.outR.Read(p)
}

func (s *fakeInteractiveShell) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.writes.Write(p)
	s.mu.Unlock()
	if s.onWrite != nil {
		s.onWrite(p, s.outW)
	}
	return len(p), nil
}

func (s *fakeInteractiveShell) WindowChange(rows, cols int) error {
	s.mu.Lock()
	s.resizes = append(s.resizes, [2]int{rows, cols})
	s.mu.Unlock()
	return nil
}

func (s *fakeInteractiveShell) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		_ = s.outW.Close()
		_ = s.outR.Close()
	})
	return nil
}

type fakeInteractiveDialer struct {
	dialFn func(ctx context.Context, target bastion.DialTarget, cols, rows int) (bastion.InteractiveShell, error)
}

func (d *fakeInteractiveDialer) DialInteractive(ctx context.Context, target bastion.DialTarget, cols, rows int) (bastion.InteractiveShell, error) {
	return d.dialFn(ctx, target, cols, rows)
}

type fakeAISSHShell struct {
	execFn func(ctx context.Context, cmd string) (string, error)
}

func (s *fakeAISSHShell) Exec(ctx context.Context, cmd string, _ int) (string, bastion.ShellReadState, error) {
	out, err := s.execFn(ctx, cmd)
	return out, bastion.ShellReadState{}, err
}

func (s *fakeAISSHShell) Close() error { return nil }

type fakeAISSHDialer struct {
	execFn func(ctx context.Context, cmd string) (string, error)
}

func (d *fakeAISSHDialer) Dial(_ context.Context, _ bastion.DialTarget) (bastion.SSHShell, error) {
	return &fakeAISSHShell{execFn: d.execFn}, nil
}

func setupWebSSHTestFixture(t *testing.T) (repository.BastionRepository, bastion.DeviceLocator, config.BastionConfig) {
	t.Helper()
	repo := repository.NewMemBastionRepository()
	encSecret, err := crypto.EncryptAESGCM([]byte(testWebSSHAESKey), "huawei-pass-123")
	require.NoError(t, err)

	cred := &repository.SSHCredential{
		CredName:        "ro-huawei",
		SSHPort:         22,
		Username:        "netops",
		AuthType:        "PASSWORD",
		EncryptedSecret: encSecret,
		PrivilegeLevel:  "READ_ONLY",
		CreatedBy:       "admin",
	}
	require.NoError(t, repo.CreateCredential(context.Background(), cred))
	require.NoError(t, repo.UpsertDeviceExtAttr(context.Background(), &repository.DeviceExtAttr{
		DeviceUID:       "NJ-PE-01",
		SSHCredentialID: &cred.ID,
		UpdatedBy:       "admin",
	}))

	locator := &staticDeviceLocator{
		devices: map[string][2]string{
			"NJ-PE-01": {"NJ-PE-01", "10.10.1.1"},
		},
	}
	cfg := config.BastionConfig{
		AESKey:              testWebSSHAESKey,
		CastDir:             t.TempDir(),
		CastRetentionDays:   90,
		WebSSHMaxPerDevice:  3,
		EnforceReadonlyCred: true,
	}
	return repo, locator, cfg
}

func newWebSSHTestRouter(h *WebSSHHandler, user *auth.CustomClaims) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	v1 := r.Group("/api/v1")
	v1.POST("/webssh/tickets", func(c *gin.Context) {
		if user != nil {
			c.Set("currentUser", user)
		}
		h.IssueTicket(c)
	})
	v1.GET("/webssh/:device_uid", h.ServeWebSSH)
	v1.GET("/bastion/audits/:id/cast", h.DownloadAuditCast)
	return r
}

func TestWebSSH_TicketValidationAndReplayProtection(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, _ bastion.DialTarget, _, _ int) (bastion.InteractiveShell, error) {
			return newFakeInteractiveShell("<NJ-PE-01>", nil), nil
		},
	}
	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	router := newWebSSHTestRouter(h, &auth.CustomClaims{Username: "alice"})

	// 1. 签发一次性票据
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webssh/tickets", strings.NewReader(`{"device_uid":"NJ-PE-01","trace_id":"tr-001"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var issueResp struct {
		Code response.ErrorCode `json:"code"`
		Data struct {
			Ticket       string `json:"ticket"`
			ExpiresInSec int    `json:"expires_in_sec"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &issueResp))
	assert.Equal(t, response.CodeSuccess, issueResp.Code)
	assert.Len(t, issueResp.Data.Ticket, 64)
	assert.Equal(t, 30, issueResp.Data.ExpiresInSec)

	// 2. 缺失/伪造 Ticket 返回 401 + 401061
	wBad := httptest.NewRecorder()
	router.ServeHTTP(wBad, httptest.NewRequest(http.MethodGet, "/api/v1/webssh/NJ-PE-01?ticket=invalid-ticket", nil))
	assert.Equal(t, http.StatusUnauthorized, wBad.Code)
	var errBody response.Response
	require.NoError(t, json.Unmarshal(wBad.Body.Bytes(), &errBody))
	assert.Equal(t, response.CodeBastionTicketInvalid, errBody.Code)

	// 3. 跨设备使用有效票据返回 401 + 401061
	wWrongDev := httptest.NewRecorder()
	router.ServeHTTP(wWrongDev, httptest.NewRequest(http.MethodGet, "/api/v1/webssh/OTHER-DEV?ticket="+issueResp.Data.Ticket, nil))
	assert.Equal(t, http.StatusUnauthorized, wWrongDev.Code)
	require.NoError(t, json.Unmarshal(wWrongDev.Body.Bytes(), &errBody))
	assert.Equal(t, response.CodeBastionTicketInvalid, errBody.Code)
}

func TestWebSSH_DuplexProxyCastRecordingPasswordMaskAndRelease(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	var shellRef *fakeInteractiveShell
	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, target bastion.DialTarget, cols, rows int) (bastion.InteractiveShell, error) {
			assert.Equal(t, "10.10.1.1", target.Host)
			assert.Equal(t, 120, cols)
			assert.Equal(t, 36, rows)
			shellRef = newFakeInteractiveShell("<NJ-PE-01>", func(p []byte, out io.Writer) {
				s := string(p)
				if strings.Contains(s, "display version") {
					_, _ = out.Write([]byte("display version\r\nHuawei VRPv8\r\nPassword: "))
				} else if strings.Contains(s, "\r") {
					_, _ = out.Write([]byte("\r\n<NJ-PE-01>"))
				}
			})
			return shellRef, nil
		},
	}

	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	srv := httptest.NewServer(newWebSSHTestRouter(h, &auth.CustomClaims{Username: "alice"}))
	defer srv.Close()

	ticket := tickets.IssueWithTrace(&auth.CustomClaims{Username: "alice"}, "NJ-PE-01", "trace-duplex")
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/webssh/NJ-PE-01?ticket=" + ticket + "&cols=120&rows=36"

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	// 读取初始欢迎提示符
	_, firstMsg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.Contains(t, string(firstMsg), "<NJ-PE-01>")

	// 发送 resize 帧
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "resize", "cols": 140, "rows": 42}))

	// 发送普通命令
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": "display version\r"}))
	_, outMsg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.Contains(t, string(outMsg), "Password:")

	// 在 Password: 提示下输入敏感密码，审计摘要必须屏蔽该行
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": "SuperSecretPass!\r"}))
	_, afterPwdMsg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.Contains(t, string(afterPwdMsg), "<NJ-PE-01>")

	// 关闭 WS，触发独立 SSH 连接释放与审计终态更新
	require.NoError(t, conn.Close())

	require.Eventually(t, func() bool {
		return shellRef != nil && shellRef.closed.Load()
	}, 2*time.Second, 20*time.Millisecond, "independent SSH shell must close immediately on WS disconnect")

	// 二次重放同一个 ticket 必须被拒绝 401061
	replayResp, err := http.Get(srv.URL + "/api/v1/webssh/NJ-PE-01?ticket=" + ticket)
	require.NoError(t, err)
	defer func() { _ = replayResp.Body.Close() }()
	assert.Equal(t, http.StatusUnauthorized, replayResp.StatusCode)

	// 核验审计记录落库：HUMAN_WEBSSH, SUCCESS, cast_file_path 非空, 密码行已屏蔽
	var audits []repository.SSHExecAudit
	require.Eventually(t, func() bool {
		items, _, listErr := repo.ListAudits(context.Background(), repository.BastionAuditFilter{
			DeviceUID: "NJ-PE-01",
			ActorType: "HUMAN_WEBSSH",
		})
		if listErr != nil || len(items) == 0 {
			return false
		}
		audits = items
		return items[0].ExecStatus == "SUCCESS"
	}, 2*time.Second, 20*time.Millisecond)

	audit := audits[0]
	assert.Equal(t, "alice", audit.ActorID)
	assert.Equal(t, "trace-duplex", audit.TraceID)
	assert.Contains(t, audit.CommandText, "display version")
	assert.NotContains(t, audit.CommandText, "SuperSecretPass!")
	assert.NotEmpty(t, audit.CastFilePath)

	// 验证 resize 透传到 SSH WindowChange
	shellRef.mu.Lock()
	assert.Contains(t, shellRef.resizes, [2]int{42, 140})
	shellRef.mu.Unlock()

	// 验证 .cast 下载接口流式返回合法 Asciinema v2
	castResp, err := http.Get(srv.URL + "/api/v1/bastion/audits/1/cast")
	require.NoError(t, err)
	defer func() { _ = castResp.Body.Close() }()
	assert.Equal(t, http.StatusOK, castResp.StatusCode)
	assert.Contains(t, castResp.Header.Get("Content-Type"), "text/plain")
	castBody, err := io.ReadAll(castResp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(castBody), `"version":2`)
	assert.Contains(t, string(castBody), "Huawei VRPv8")
}

func TestWebSSH_MaxConcurrencyPerDeviceAndAIPoolIsolation(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, _ bastion.DialTarget, _, _ int) (bastion.InteractiveShell, error) {
			return newFakeInteractiveShell("<NJ-PE-01>", nil), nil
		},
	}

	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	srv := httptest.NewServer(newWebSSHTestRouter(h, &auth.CustomClaims{Username: "alice"}))
	defer srv.Close()

	// 打开 3 个并发 WebSSH 会话（占满每设备上限 3）
	conns := make([]*websocket.Conn, 0, 3)
	for range 3 {
		tk := tickets.Issue(&auth.CustomClaims{Username: "alice"}, "NJ-PE-01")
		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/webssh/NJ-PE-01?ticket=" + tk
		c, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
		require.NoError(t, err)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		conns = append(conns, c)
	}
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()

	// 第 4 个并发会话必须返回 HTTP 429 + 429062
	tk4 := tickets.Issue(&auth.CustomClaims{Username: "alice"}, "NJ-PE-01")
	resp4, err := http.Get(srv.URL + "/api/v1/webssh/NJ-PE-01?ticket=" + tk4)
	require.NoError(t, err)
	defer func() { _ = resp4.Body.Close() }()
	assert.Equal(t, http.StatusTooManyRequests, resp4.StatusCode)
	var errResp response.Response
	require.NoError(t, json.NewDecoder(resp4.Body).Decode(&errResp))
	assert.Equal(t, response.CodeBastionWebSSHLimitExceeded, errResp.Code)

	// 验证在 3 个 WebSSH 全满发呆期间，AI 只读执行网关 100% 物理隔离、零阻塞完成！
	gw := bastion.NewGateway(repo, locator, cfg, &fakeAISSHDialer{
		execFn: func(_ context.Context, cmd string) (string, error) {
			return "<NJ-PE-01>" + cmd + "\r\nInterface Brief OK\r\n<NJ-PE-01>", nil
		},
	}, nil)
	defer func() { _ = gw.Close() }()

	aiCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	aiResp, err := gw.ExecReadonlyCLI(aiCtx, bastion.ExecRequest{
		DeviceUID: "NJ-PE-01",
		Command:   "display ip interface brief",
		CallerID:  "ai-agent",
	})
	require.NoError(t, err)
	assert.Contains(t, aiResp.RawOutput, "Interface Brief OK")
}

func TestWebSSH_PreUpgradeSSHFailureSetsSkipGlobalCB(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, _ bastion.DialTarget, _, _ int) (bastion.InteractiveShell, error) {
			return nil, errors.New("connection refused")
		},
	}

	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var skipCB any
	r.GET("/api/v1/webssh/:device_uid", func(c *gin.Context) {
		h.ServeWebSSH(c)
		skipCB, _ = c.Get("skip_global_cb")
	})

	tk := tickets.Issue(&auth.CustomClaims{Username: "alice"}, "NJ-PE-01")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/webssh/NJ-PE-01?ticket="+tk, nil))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, true, skipCB, "pre-upgrade SSH failure must set skip_global_cb=true")
}

func TestWebSSH_DownloadCast_PathTraversalAndNotFound(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	// 写入恶意路径穿越审计记录
	badID, err := repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		ActorType:    "HUMAN_WEBSSH",
		ActorID:      "attacker",
		DeviceUID:    "NJ-PE-01",
		ExecStatus:   "SUCCESS",
		CastFilePath: "../../etc/passwd",
	})
	require.NoError(t, err)

	// 写入指向缺失文件的合法相对路径审计记录
	missingID, err := repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		ActorType:    "HUMAN_WEBSSH",
		ActorID:      "alice",
		DeviceUID:    "NJ-PE-01",
		ExecStatus:   "SUCCESS",
		CastFilePath: "2026/01/01/expired.cast",
	})
	require.NoError(t, err)

	// 写入外部符号链接越界测试
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("secret"), 0o600))
	symlinkRel := "2026/12/15/evil.cast"
	symlinkAbs := filepath.Join(cfg.CastDir, filepath.FromSlash(symlinkRel))
	require.NoError(t, os.MkdirAll(filepath.Dir(symlinkAbs), 0o750))
	require.NoError(t, os.Symlink(outsideFile, symlinkAbs))
	symlinkID, err := repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		ActorType:    "HUMAN_WEBSSH",
		ActorID:      "attacker",
		DeviceUID:    "NJ-PE-01",
		ExecStatus:   "SUCCESS",
		CastFilePath: symlinkRel,
	})
	require.NoError(t, err)

	h := NewWebSSHHandler(repo, locator, tickets, cfg, nil)
	router := newWebSSHTestRouter(h, &auth.CustomClaims{Username: "alice"})

	// 1. ../../etc/passwd -> 403 + 403063
	wBad := httptest.NewRecorder()
	router.ServeHTTP(wBad, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits/"+itoa64(badID)+"/cast", nil))
	assert.Equal(t, http.StatusForbidden, wBad.Code)
	var errResp response.Response
	require.NoError(t, json.Unmarshal(wBad.Body.Bytes(), &errResp))
	assert.Equal(t, response.CodeBastionCastPathForbidden, errResp.Code)

	// 2. 符号链接越界 -> 403 + 403063
	wSym := httptest.NewRecorder()
	router.ServeHTTP(wSym, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits/"+itoa64(symlinkID)+"/cast", nil))
	assert.Equal(t, http.StatusForbidden, wSym.Code)
	require.NoError(t, json.Unmarshal(wSym.Body.Bytes(), &errResp))
	assert.Equal(t, response.CodeBastionCastPathForbidden, errResp.Code)

	// 3. 文件已过期清理/不存在 -> 404 + 404063
	wMiss := httptest.NewRecorder()
	router.ServeHTTP(wMiss, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits/"+itoa64(missingID)+"/cast", nil))
	assert.Equal(t, http.StatusNotFound, wMiss.Code)
	require.NoError(t, json.Unmarshal(wMiss.Body.Bytes(), &errResp))
	assert.Equal(t, response.CodeBastionCastNotFound, errResp.Code)
}

func TestWebSSH_IdleTimeoutClosesSessionAndUpdatesAudit(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	var shellRef *fakeInteractiveShell
	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, _ bastion.DialTarget, _, _ int) (bastion.InteractiveShell, error) {
			shellRef = newFakeInteractiveShell("<NJ-PE-01>", nil)
			return shellRef, nil
		},
	}

	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	h.idleTimeout = 80 * time.Millisecond

	srv := httptest.NewServer(newWebSSHTestRouter(h, &auth.CustomClaims{Username: "idle-user"}))
	defer srv.Close()

	tk := tickets.Issue(&auth.CustomClaims{Username: "idle-user"}, "NJ-PE-01")
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/webssh/NJ-PE-01?ticket=" + tk
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer func() { _ = conn.Close() }()

	// 等待空闲超时自动关闭 SSH 连接与审计记录收尾
	require.Eventually(t, func() bool {
		return shellRef != nil && shellRef.closed.Load()
	}, 2*time.Second, 20*time.Millisecond, "idle timeout must close SSH shell")

	require.Eventually(t, func() bool {
		items, _, listErr := repo.ListAudits(context.Background(), repository.BastionAuditFilter{
			DeviceUID: "NJ-PE-01",
			ActorType: "HUMAN_WEBSSH",
		})
		return listErr == nil && len(items) == 1 && items[0].ExecStatus == "SUCCESS"
	}, 2*time.Second, 20*time.Millisecond)
}

func TestWebSSH_KeepaliveFramesDoNotRefreshIdleTimer(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	var shellRef *fakeInteractiveShell
	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, _ bastion.DialTarget, _, _ int) (bastion.InteractiveShell, error) {
			shellRef = newFakeInteractiveShell("<NJ-PE-01>", nil)
			return shellRef, nil
		},
	}

	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	h.idleTimeout = 150 * time.Millisecond

	srv := httptest.NewServer(newWebSSHTestRouter(h, &auth.CustomClaims{Username: "idle-user"}))
	defer srv.Close()

	dialWS := func() *websocket.Conn {
		tk := tickets.Issue(&auth.CustomClaims{Username: "idle-user"}, "NJ-PE-01")
		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/webssh/NJ-PE-01?ticket=" + tk
		conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
		require.NoError(t, err)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return conn
	}

	// 1. resize、空 input 与空纯文本帧属于保活/噪声帧：不算键盘活动，空闲超时后必须被关闭
	conn := dialWS()
	noise := []string{
		`{"type":"resize","cols":100,"rows":30}`,
		`{"type":"input","data":""}`,
		``,
	}
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		for _, frame := range noise {
			if werr := conn.WriteMessage(websocket.TextMessage, []byte(frame)); werr != nil {
				// 服务端已按空闲超时关闭连接，写入失败即超时已生效
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.True(t, shellRef != nil && shellRef.closed.Load(),
		"resize/empty-input frames must not refresh the idle timer: session should have timed out")
	_ = conn.Close()

	// 2a. JSON input 帧是真实键盘输入：必须刷新空闲计时
	conn2 := dialWS()
	for i := 0; i < 8; i++ {
		require.NoError(t, conn2.WriteMessage(websocket.TextMessage, []byte(`{"type":"input","data":" "}`)))
		time.Sleep(50 * time.Millisecond)
	}
	require.False(t, shellRef.closed.Load(), "real keyboard input via input frame must keep the session alive")

	// 2a 之后不再有键盘活动且连接保持打开：会话必须在最后一次真实输入的 idleTimeout 内
	// 被空闲超时关闭（防止只 Stop 不 Reset 导致计时器永久停摆、空闲超时永不触发）
	require.Eventually(t, func() bool { return shellRef.closed.Load() }, 2*time.Second, 20*time.Millisecond,
		"session must close within idleTimeout after the last real input")
	_ = conn2.Close()

	// 2b. 纯文本帧同样是真实键盘输入：必须刷新空闲计时
	conn3 := dialWS()
	for i := 0; i < 8; i++ {
		require.NoError(t, conn3.WriteMessage(websocket.TextMessage, []byte(" ")))
		time.Sleep(50 * time.Millisecond)
	}
	require.False(t, shellRef.closed.Load(), "real keyboard input via plain-text frame must keep the session alive")
	require.Eventually(t, func() bool { return shellRef.closed.Load() }, 2*time.Second, 20*time.Millisecond,
		"session must close within idleTimeout after the last plain-text input")
	_ = conn3.Close()
}

func TestCmdSummaryTracker_StripsANSIEscapeAndMasksPasswords(t *testing.T) {
	tr := bastion.NewPTYCommandExtractor(repository.MaxAuditCmdTextBytes)
	// 方向键 CSI (\x1b[A)、带参数 CSI (\x1b[1;5C)、SS3 (\x1bOH) 跨帧拆分不应污染命令摘要
	tr.ObserveInput("display ")
	tr.ObserveInput("\x1b")
	tr.ObserveInput("[A")
	tr.ObserveInput("\x1b[1;5C\x1bOHversion\r")
	// Ctrl+C 取消未提交命令
	tr.ObserveInput("reboot\x03display clock\n")
	// 密码提示行屏蔽
	tr.ObserveOutput("Enter Password:")
	tr.ObserveInput("SuperSecret123!\r")
	tr.ObserveInput("quit\r")

	require.Equal(t, "display version\ndisplay clock\nquit", tr.Summary())
}

func TestWebSSH_GzipCastAndHuaweiTabCommandExtractionEndToEnd(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	cfg.CastCompressGzip = true
	cfg.CastMaxTotalMB = 10
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	var step atomic.Int32
	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, _ bastion.DialTarget, _, _ int) (bastion.InteractiveShell, error) {
			return newFakeInteractiveShell("<NJ-PE-01>", func(p []byte, out io.Writer) {
				s := string(p)
				switch {
				case s == "dis\t":
					_, _ = out.Write([]byte("dis\t\r\n<NJ-PE-01>display current-configuration "))
				case s == "\r" && step.Load() == 0:
					step.Store(1)
					_, _ = out.Write([]byte("\r\nsysname NJ-PE-01\r\n  ---- More ----"))
				case s == "q" && step.Load() == 1:
					step.Store(2)
					_, _ = out.Write([]byte("\x1b[42D                                          \x1b[42D\r\n<NJ-PE-01>"))
				case s == "ipb\t":
					_, _ = out.Write([]byte("ipb\t\r\n<NJ-PE-01>display ip interface brief "))
				case s == "\r" && step.Load() == 2:
					step.Store(3)
					_, _ = out.Write([]byte("\r\nGE0/0/1 up up\r\n<NJ-PE-01>"))
				}
			}), nil
		},
	}

	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	srv := httptest.NewServer(newWebSSHTestRouter(h, &auth.CustomClaims{Username: "netops"}))
	defer srv.Close()

	tk := tickets.Issue(&auth.CustomClaims{Username: "netops"}, "NJ-PE-01")
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/webssh/NJ-PE-01?ticket=" + tk
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	readNext := func(substr string) {
		t.Helper()
		_, msg, rErr := conn.ReadMessage()
		require.NoError(t, rErr)
		assert.Contains(t, string(msg), substr)
	}

	readNext("<NJ-PE-01>")

	// 1. Tab 补全并回车
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": "dis\t"}))
	readNext("display current-configuration")
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": "\r"}))
	readNext("---- More ----")

	// 2. 翻页按 q 退出并执行下一条 Tab 补全命令
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": "q"}))
	readNext("<NJ-PE-01>")
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": "ipb\t"}))
	readNext("display ip interface brief")
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": "\r"}))
	readNext("GE0/0/1 up up")

	require.NoError(t, conn.Close())

	// 核验终态审计记录：精确完整命令 + .cast.gz 后缀
	var audit repository.SSHExecAudit
	require.Eventually(t, func() bool {
		items, _, listErr := repo.ListAudits(context.Background(), repository.BastionAuditFilter{
			DeviceUID: "NJ-PE-01",
			ActorType: "HUMAN_WEBSSH",
		})
		if listErr != nil || len(items) == 0 || items[0].ExecStatus != "SUCCESS" {
			return false
		}
		audit = items[0]
		return true
	}, 2*time.Second, 20*time.Millisecond)

	assert.Equal(t, "display current-configuration\ndisplay ip interface brief", audit.CommandText)
	assert.True(t, strings.HasSuffix(audit.CastFilePath, ".cast.gz"), "expected .cast.gz path, got %q", audit.CastFilePath)

	// 透明下载解压验证：HTTP 200 text/plain 标准 Asciinema v2 纯文本
	castResp, err := http.Get(srv.URL + "/api/v1/bastion/audits/" + itoa64(audit.ID) + "/cast")
	require.NoError(t, err)
	defer func() { _ = castResp.Body.Close() }()
	assert.Equal(t, http.StatusOK, castResp.StatusCode)
	assert.Contains(t, castResp.Header.Get("Content-Type"), "text/plain")

	castBody, err := io.ReadAll(castResp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(castBody), `"version":2`)
	assert.Contains(t, string(castBody), "display current-configuration")
	assert.Contains(t, string(castBody), "GE0/0/1 up up")
}

func TestWebSSH_DownloadCast_LegacyPlainGzipAndCorrupt(t *testing.T) {
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	sampleCast := "{\"version\":2,\"width\":120,\"height\":36,\"timestamp\":1710000000}\n[0.1,\"o\",\"<hw-64>\"]\n"
	dir := filepath.Join(cfg.CastDir, "2026", "12", "15")
	require.NoError(t, os.MkdirAll(dir, 0o750))

	// 1. 存量明文 .cast
	plainRel := "2026/12/15/legacy.cast"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "legacy.cast"), []byte(sampleCast), 0o600))
	plainID, err := repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		ActorType:    "HUMAN_WEBSSH",
		ActorID:      "alice",
		DeviceUID:    "NJ-PE-01",
		ExecStatus:   "SUCCESS",
		CastFilePath: plainRel,
	})
	require.NoError(t, err)

	// 2. 合法 .cast.gz
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, err = gzw.Write([]byte(sampleCast))
	require.NoError(t, err)
	require.NoError(t, gzw.Close())
	gzRel := "2026/12/15/compressed.cast.gz"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "compressed.cast.gz"), gzBuf.Bytes(), 0o600))
	gzID, err := repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		ActorType:    "HUMAN_WEBSSH",
		ActorID:      "alice",
		DeviceUID:    "NJ-PE-01",
		ExecStatus:   "SUCCESS",
		CastFilePath: gzRel,
	})
	require.NoError(t, err)

	// 3. 损坏 .cast.gz
	corruptRel := "2026/12/15/corrupt.cast.gz"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "corrupt.cast.gz"), []byte("not-a-valid-gzip-stream"), 0o600))
	corruptID, err := repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		ActorType:    "HUMAN_WEBSSH",
		ActorID:      "alice",
		DeviceUID:    "NJ-PE-01",
		ExecStatus:   "SUCCESS",
		CastFilePath: corruptRel,
	})
	require.NoError(t, err)

	h := NewWebSSHHandler(repo, locator, tickets, cfg, nil)
	router := newWebSSHTestRouter(h, &auth.CustomClaims{Username: "alice"})

	// 存量 .cast 透传
	wPlain := httptest.NewRecorder()
	router.ServeHTTP(wPlain, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits/"+itoa64(plainID)+"/cast", nil))
	assert.Equal(t, http.StatusOK, wPlain.Code)
	assert.Contains(t, wPlain.Header().Get("Content-Type"), "text/plain")
	assert.Equal(t, sampleCast, wPlain.Body.String())

	// .cast.gz 透明解压
	wGz := httptest.NewRecorder()
	router.ServeHTTP(wGz, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits/"+itoa64(gzID)+"/cast", nil))
	assert.Equal(t, http.StatusOK, wGz.Code)
	assert.Contains(t, wGz.Header().Get("Content-Type"), "text/plain")
	assert.Equal(t, sampleCast, wGz.Body.String())

	// 损坏 .cast.gz 返回 500 + 500001 且不泄露宿主机绝对路径
	wBad := httptest.NewRecorder()
	router.ServeHTTP(wBad, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits/"+itoa64(corruptID)+"/cast", nil))
	assert.Equal(t, http.StatusInternalServerError, wBad.Code)
	var errResp response.Response
	require.NoError(t, json.Unmarshal(wBad.Body.Bytes(), &errResp))
	assert.Equal(t, response.CodeInternalError, errResp.Code)
	assert.NotContains(t, errResp.Message, cfg.CastDir, "error message must never leak host absolute path")
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
