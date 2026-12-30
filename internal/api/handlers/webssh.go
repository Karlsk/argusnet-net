package handlers

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

const (
	defaultWebSSHMaxPerDevice = 3
	defaultWebSSHIdleTimeout  = 15 * time.Minute
	defaultWebSSHDialTimeout  = 10 * time.Second
)

var (
	errCastPathForbidden = errors.New("cast path traversal forbidden")
	errCastFileNotFound  = errors.New("cast file not found")
)

// WebSSHHandler 提供 WebSSH 一次性票据签发、独立直连双工终端代理与 .cast 录像流式下载。
// 物理架构铁律：与 AI 专属连接池 100% 隔离，每个 WebSSH 会话按需直连新建独立 *ssh.Client。
type WebSSHHandler struct {
	repo              repository.BastionRepository
	locator           bastion.DeviceLocator
	tickets           *bastion.TicketStore
	dialer            bastion.InteractiveDialer
	aesKey            []byte
	castStore         *bastion.CastStore
	castCompressGzip  bool
	castMaxTotalBytes int64
	maxPerDevice      int
	idleTimeout       time.Duration
	maxCastBytes      int64
	upgrader          websocket.Upgrader

	activeMu       sync.Mutex
	activeByDevice map[string]int
	quotaMu        sync.Mutex
	quotaChecking  bool
	quotaPending   bool
}

// WebSSHOption 注入 WebSSH 可选依赖。
type WebSSHOption func(*WebSSHHandler)

// WithCastStore 让录像和异步配额检查共用定时清理任务的登记表。
func WithCastStore(store *bastion.CastStore) WebSSHOption {
	return func(h *WebSSHHandler) { h.castStore = store }
}

// NewWebSSHHandler 创建 WebSSHHandler 实例。
func NewWebSSHHandler(
	repo repository.BastionRepository,
	locator bastion.DeviceLocator,
	tickets *bastion.TicketStore,
	cfg config.BastionConfig,
	dialer bastion.InteractiveDialer,
	opts ...WebSSHOption,
) *WebSSHHandler {
	if dialer == nil {
		dialer = bastion.NewDefaultInteractiveDialer()
	}
	maxPerDevice := cfg.WebSSHMaxPerDevice
	if maxPerDevice <= 0 {
		maxPerDevice = defaultWebSSHMaxPerDevice
	}
	var maxTotalBytes int64
	if cfg.CastMaxTotalMB > 0 {
		maxTotalBytes = int64(cfg.CastMaxTotalMB) * 1024 * 1024
	}

	h := &WebSSHHandler{
		repo:              repo,
		locator:           locator,
		tickets:           tickets,
		dialer:            dialer,
		aesKey:            []byte(cfg.AESKey),
		castCompressGzip:  cfg.CastCompressGzip,
		castMaxTotalBytes: maxTotalBytes,
		maxPerDevice:      maxPerDevice,
		idleTimeout:       defaultWebSSHIdleTimeout,
		maxCastBytes:      bastion.DefaultCastMaxBytes,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin:     checkWebSSHOrigin,
		},
		activeByDevice: make(map[string]int),
	}
	for _, opt := range opts {
		opt(h)
	}
	if h.castStore == nil {
		h.castStore = bastion.NewCastStore(cfg.CastDir)
	}
	return h
}

type issueWebSSHTicketRequest struct {
	DeviceUID string `json:"device_uid"`
	TraceID   string `json:"trace_id"`
}

type issueWebSSHTicketResponse struct {
	Ticket       string `json:"ticket"`
	ExpiresInSec int    `json:"expires_in_sec"`
}

type webSSHControlFrame struct {
	Type string `json:"type"`
	Data string `json:"data"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// IssueTicket 签发 30 秒有效的一次性 WebSSH 建连票据（必须经过标准 JWT / API Key 鉴权）。
//
// @Summary 签发 WebSSH 一次性连接票据
// @Description 为已认证用户签发绑定目标设备的 30 秒一次性随机票据，用于 WebSocket 升级鉴权，避免长效 JWT 暴露在 URL Query 中
// @Tags bastion
// @Accept json
// @Produce json
// @Param body body issueWebSSHTicketRequest true "票据签发请求"
// @Success 200 {object} response.Response{data=issueWebSSHTicketResponse}
// @Failure 400 {object} response.Response
// @Failure 401 {object} response.Response
// @Router /api/v1/webssh/tickets [post]
func (h *WebSSHHandler) IssueTicket(c *gin.Context) {
	if h.tickets == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "webssh ticket store is not enabled")
		return
	}

	var req issueWebSSHTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid request body: "+err.Error())
		return
	}

	uid := utils.NormalizeDeviceUID(req.DeviceUID)
	if uid == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "device_uid is required")
		return
	}

	// 签发阶段校验目标设备存在性（同时兼容 device_ext_attrs.mgmt_ip_override 兜底）
	if h.locator != nil {
		_, _, locErr := h.locator.ResolveDevice(c.Request.Context(), uid)
		if locErr != nil {
			hasOverride := false
			if h.repo != nil {
				if ext, extErr := h.repo.GetDeviceExtAttr(c.Request.Context(), uid); extErr == nil && ext != nil && strings.TrimSpace(ext.MgmtIPOverride) != "" {
					hasOverride = true
				}
			}
			if !hasOverride {
				response.Fail(c, http.StatusNotFound, response.CodeBastionDeviceOrIPNotFound, "target device not found")
				return
			}
		}
	}

	var claims *auth.CustomClaims
	if raw, ok := c.Get("currentUser"); ok {
		if parsed, ok := raw.(*auth.CustomClaims); ok && parsed != nil {
			claims = parsed
		}
	}
	if claims == nil {
		claims = &auth.CustomClaims{Username: currentUsername(c)}
	}

	traceID := strings.TrimSpace(req.TraceID)
	if traceID == "" {
		traceID = strings.TrimSpace(c.GetHeader("X-Request-ID"))
	}

	ticket := h.tickets.IssueWithTrace(claims, uid, traceID)
	ttlSec := int(h.tickets.TTL().Seconds())
	if ttlSec <= 0 {
		ttlSec = int(bastion.DefaultTicketTTL.Seconds())
	}

	response.OK(c, issueWebSSHTicketResponse{
		Ticket:       ticket,
		ExpiresInSec: ttlSec,
	})
}

// ServeWebSSH 核销一次性 Ticket 后升级 WebSocket，按需独立直连目标设备并同步录制 Asciinema v2 .cast 文件。
func (h *WebSSHHandler) ServeWebSSH(c *gin.Context) {
	if h.tickets == nil || h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "webssh service is not enabled")
		return
	}

	uid := utils.NormalizeDeviceUID(c.Param("device_uid"))
	payload, ok := h.tickets.Consume(c.Query("ticket"), uid)
	if !ok || payload == nil {
		response.Fail(c, http.StatusUnauthorized, response.CodeBastionTicketInvalid, "invalid, expired, or mismatched webssh ticket")
		return
	}

	cols := parseTermDim(c.Query("cols"), 120, 20, 500)
	rows := parseTermDim(c.Query("rows"), 36, 10, 200)

	if !h.acquireDeviceSlot(uid) {
		response.Fail(c, http.StatusTooManyRequests, response.CodeBastionWebSSHLimitExceeded,
			fmt.Sprintf("device %s reached max concurrent webssh sessions (%d)", uid, h.maxPerDevice))
		return
	}
	defer h.releaseDeviceSlot(uid)

	target, hostname, err := bastion.ResolveWebSSHTarget(c.Request.Context(), h.repo, h.locator, h.aesKey, uid)
	if err != nil {
		switch {
		case errors.Is(err, bastion.ErrCredentialNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeBastionCredentialNotFound, err.Error())
		case errors.Is(err, bastion.ErrDeviceOrIPNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeBastionDeviceOrIPNotFound, err.Error())
		default:
			c.Set("skip_global_cb", true)
			response.Fail(c, http.StatusInternalServerError, response.CodeBastionSSHFailed, err.Error())
		}
		return
	}

	dialCtx, dialCancel := context.WithTimeout(c.Request.Context(), defaultWebSSHDialTimeout)
	shell, err := h.dialer.DialInteractive(dialCtx, target, cols, rows)
	dialCancel()
	if err != nil {
		// 外部路由器 SSH 建连失败绝不计入全局熔断器，防止单台设备不可达引发全站 503
		c.Set("skip_global_cb", true)
		response.Fail(c, http.StatusInternalServerError, response.CodeBastionSSHFailed, err.Error())
		return
	}
	defer func() { _ = shell.Close() }()

	sessionID := buildSessionID(uid)
	title := fmt.Sprintf("%s (%s)", hostname, target.Host)
	recorder, err := h.castStore.NewRecorder(sessionID, cols, rows, title, h.maxCastBytes)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "init cast recorder failed: "+err.Error())
		return
	}
	recorder.EnableGzipOnClose(h.castCompressGzip)
	defer func() { _ = recorder.Close() }()

	actorID := "system"
	if payload.Claims != nil && strings.TrimSpace(payload.Claims.Username) != "" {
		actorID = strings.TrimSpace(payload.Claims.Username)
	}

	startTime := time.Now()
	auditID, auditErr := h.repo.CreateAudit(c.Request.Context(), &repository.SSHExecAudit{
		TraceID:      payload.TraceID,
		ActorType:    "HUMAN_WEBSSH",
		ActorID:      actorID,
		DeviceUID:    uid,
		Hostname:     hostname,
		MgmtIP:       target.Host,
		CommandText:  "",
		ExecStatus:   "RUNNING",
		CastFilePath: recorder.RelPath(),
	})
	if auditErr != nil {
		slog.Warn("webssh: create running audit failed", "device_uid", uid, "error", auditErr)
	}

	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		_ = recorder.Close()
		if auditID > 0 {
			h.finalizeAudit(c.Request.Context(), auditID, "ERROR", int(time.Since(startTime).Milliseconds()), "", recorder.RelPath())
		}
		return
	}
	defer func() { _ = conn.Close() }()

	// 命令摘要上限与审计落库上限共用同一常量，摘要（含截断标识）不会在落库时被再次截断
	tracker := bastion.NewPTYCommandExtractor(repository.MaxAuditCmdTextBytes)
	h.runDuplexBridge(conn, shell, recorder, tracker)

	// 落库顺序红线：必须先 Close() 完成刷盘与 .cast.gz 原子压缩，再读取终态 RelPath() 写入审计表
	if closeErr := recorder.Close(); closeErr != nil {
		slog.Warn("webssh: close cast recorder failed", "device_uid", uid, "rel_path", recorder.RelPath(), "error", closeErr)
	}
	if auditID > 0 {
		h.finalizeAudit(c.Request.Context(), auditID, "SUCCESS", int(time.Since(startTime).Milliseconds()), tracker.Summary(), recorder.RelPath())
	}
	h.triggerAsyncQuotaCheck()
}

// DownloadAuditCast 流式下载指定审计记录关联的 Asciinema v2 .cast 录像文件（严格防路径穿越）。
//
// @Summary 下载 WebSSH 审计录像 (.cast)
// @Description 校验审计记录对应的 .cast 文件路径安全性后，以 text/plain 流式返回 Asciinema v2 录像
// @Tags bastion
// @Produce plain
// @Param id path int true "审计记录 ID"
// @Success 200 {string} string "Asciinema v2 JSONL cast content"
// @Failure 400 {object} response.Response
// @Failure 403 {object} response.Response
// @Failure 404 {object} response.Response
// @Router /api/v1/bastion/audits/{id}/cast [get]
func (h *WebSSHHandler) DownloadAuditCast(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}

	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid audit id")
		return
	}

	audit, err := h.repo.GetAuditByID(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, repository.ErrBastionAuditNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeBastionCastNotFound, "audit record not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	safePath, err := resolveSafeCastPath(h.castStore.BaseDir(), audit.CastFilePath)
	if err != nil {
		switch {
		case errors.Is(err, errCastPathForbidden):
			response.Fail(c, http.StatusForbidden, response.CodeBastionCastPathForbidden, "cast file path is forbidden")
		case errors.Is(err, errCastFileNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeBastionCastNotFound, "cast file not found")
		default:
			response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		}
		return
	}

	f, err := os.Open(safePath) //nolint:gosec // safePath 已通过 resolveSafeCastPath 严格路径穿越与符号链接边界校验
	if err != nil {
		if os.IsNotExist(err) {
			response.Fail(c, http.StatusNotFound, response.CodeBastionCastNotFound, "cast file not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "open cast file failed")
		return
	}
	defer func() { _ = f.Close() }()

	br := bufio.NewReader(f)
	isGzip := strings.HasSuffix(strings.ToLower(safePath), ".gz")
	if !isGzip {
		if magic, peekErr := br.Peek(2); peekErr == nil && len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
			isGzip = true
		}
	}

	var stream io.Reader = br
	if isGzip {
		gzReader, gzErr := gzip.NewReader(br)
		if gzErr != nil {
			slog.Warn("webssh: decompress cast file failed", "audit_id", id, "rel_path", audit.CastFilePath, "error", gzErr)
			response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "failed to decompress cast recording")
			return
		}
		defer func() { _ = gzReader.Close() }()
		stream = gzReader
	}

	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Cache-Control", "private, no-store")
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, stream)
}

func (h *WebSSHHandler) runDuplexBridge(
	conn *websocket.Conn,
	shell bastion.InteractiveShell,
	recorder *bastion.CastRecorder,
	tracker *bastion.PTYCommandExtractor,
) {
	done := make(chan struct{})
	closeDone := sync.OnceFunc(func() { close(done) })
	activityCh := make(chan struct{}, 1)

	var wsWriteMu sync.Mutex
	var wg sync.WaitGroup
	wg.Add(2)

	// 1. Device SSH stdout -> .cast 录像 + WebSocket 客户端
	go func() {
		defer wg.Done()
		defer closeDone()

		buf := make([]byte, 4096)
		for {
			n, err := shell.Read(buf)
			if n > 0 {
				chunk := string(buf[:n])
				tracker.ObserveOutput(chunk)
				recorder.WriteOutput(chunk)

				wsWriteMu.Lock()
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				writeErr := conn.WriteMessage(websocket.TextMessage, buf[:n])
				wsWriteMu.Unlock()
				if writeErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// 2. WebSocket 客户端 -> SSH stdin / WindowChange
	go func() {
		defer wg.Done()
		defer closeDone()

		for {
			msgType, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if msgType != websocket.TextMessage && msgType != websocket.BinaryMessage {
				continue
			}

			// 注意：resize 与空 input 等保活/噪声帧不算键盘活动，只有真实输入才刷新空闲计时，
			// 否则前端周期性保活帧会让 15 分钟空闲超时永不触发。
			var frame webSSHControlFrame
			if jsonErr := json.Unmarshal(payload, &frame); jsonErr == nil && frame.Type != "" {
				switch frame.Type {
				case "resize":
					cols := clampInt(frame.Cols, 20, 500)
					rows := clampInt(frame.Rows, 10, 200)
					if resizeErr := shell.WindowChange(rows, cols); resizeErr != nil {
						slog.Debug("webssh: window change failed", "error", resizeErr)
					}
					continue
				case "input":
					if frame.Data == "" {
						continue
					}
					select {
					case activityCh <- struct{}{}:
					default:
					}
					tracker.ObserveInput(frame.Data)
					if _, wErr := shell.Write([]byte(frame.Data)); wErr != nil {
						return
					}
					continue
				}
			}

			// 兼容直接发送纯文本输入帧（空载荷同样不算键盘活动）
			if len(payload) == 0 {
				continue
			}
			select {
			case activityCh <- struct{}{}:
			default:
			}
			tracker.ObserveInput(string(payload))
			if _, wErr := shell.Write(payload); wErr != nil {
				return
			}
		}
	}()

	// 3. 空闲超时保护（默认 15 分钟无键盘输入自动关闭会话）
	idleTimer := time.NewTimer(h.idleTimeout)
	defer idleTimer.Stop()

loop:
	for {
		select {
		case <-done:
			break loop
		case <-activityCh:
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(h.idleTimeout)
		case <-idleTimer.C:
			wsWriteMu.Lock()
			_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_ = conn.WriteMessage(websocket.TextMessage, []byte("\r\n[WebSSH session closed due to inactivity]\r\n"))
			wsWriteMu.Unlock()
			closeDone()
			break loop
		}
	}

	// 主动双向关闭解除阻塞读写，等待双协程退出后再安全收尾 .cast 文件
	_ = shell.Close()
	_ = conn.Close()
	wg.Wait()
}

func (h *WebSSHHandler) finalizeAudit(ctx context.Context, auditID int64, status string, costMs int, cmdText, castPath string) {
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := h.repo.UpdateAudit(updateCtx, auditID, status, costMs, cmdText, castPath); err != nil {
		slog.Warn("webssh: update audit status failed", "audit_id", auditID, "status", status, "error", err)
	}
}

func (h *WebSSHHandler) triggerAsyncQuotaCheck() {
	if h.castMaxTotalBytes <= 0 {
		return
	}
	h.scheduleQuotaCheck(func() {
		if _, _, err := h.castStore.EnforceCastDiskQuota(h.castMaxTotalBytes); err != nil {
			slog.Warn("webssh: async cast disk quota check failed", "error", err)
		}
	})
}

// 同一轮扫描可能已跳过刚结束的录像，合并期间的所有请求为一次补扫。
func (h *WebSSHHandler) scheduleQuotaCheck(check func()) {
	h.quotaMu.Lock()
	defer h.quotaMu.Unlock()
	if h.quotaChecking {
		h.quotaPending = true
		return
	}
	h.quotaChecking = true
	go func() {
		for {
			check()
			if !h.nextQuotaCheck() {
				return
			}
		}
	}()
}

// 领取待处理请求和转为空闲必须在同一把锁下完成。
func (h *WebSSHHandler) nextQuotaCheck() bool {
	h.quotaMu.Lock()
	defer h.quotaMu.Unlock()
	h.quotaChecking = h.quotaPending
	h.quotaPending = false
	return h.quotaChecking
}

func (h *WebSSHHandler) acquireDeviceSlot(deviceUID string) bool {
	h.activeMu.Lock()
	defer h.activeMu.Unlock()
	if h.activeByDevice[deviceUID] >= h.maxPerDevice {
		return false
	}
	h.activeByDevice[deviceUID]++
	return true
}

func (h *WebSSHHandler) releaseDeviceSlot(deviceUID string) {
	h.activeMu.Lock()
	defer h.activeMu.Unlock()
	if h.activeByDevice[deviceUID] <= 1 {
		delete(h.activeByDevice, deviceUID)
		return
	}
	h.activeByDevice[deviceUID]--
}

func checkWebSSHOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if fwdHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwdHost != "" && strings.EqualFold(u.Host, fwdHost) {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func resolveSafeCastPath(baseDir, rawRel string) (string, error) {
	rel := strings.TrimSpace(rawRel)
	if rel == "" {
		return "", errCastFileNotFound
	}
	if strings.ContainsRune(rel, '\x00') || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || filepath.IsAbs(rel) {
		return "", errCastPathForbidden
	}

	normalized := strings.ReplaceAll(rel, `\`, "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", errCastPathForbidden
		}
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve cast base dir: %w", err)
	}
	joined := filepath.Join(absBase, filepath.FromSlash(normalized))
	checkRel, err := filepath.Rel(absBase, joined)
	if err != nil || checkRel == ".." || strings.HasPrefix(checkRel, ".."+string(filepath.Separator)) {
		return "", errCastPathForbidden
	}

	if _, err := os.Lstat(joined); err != nil {
		if os.IsNotExist(err) {
			return "", errCastFileNotFound
		}
		return "", err
	}

	realBase, err := filepath.EvalSymlinks(absBase)
	if err != nil {
		realBase = absBase
	}
	realTarget, err := filepath.EvalSymlinks(joined)
	if err != nil {
		if os.IsNotExist(err) {
			return "", errCastFileNotFound
		}
		return "", errCastPathForbidden
	}
	realRel, err := filepath.Rel(realBase, realTarget)
	if err != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
		return "", errCastPathForbidden
	}

	info, err := os.Stat(realTarget)
	if err != nil {
		if os.IsNotExist(err) {
			return "", errCastFileNotFound
		}
		return "", err
	}
	if info.IsDir() {
		return "", errCastPathForbidden
	}
	return realTarget, nil
}

func parseTermDim(raw string, def, minVal, maxVal int) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v <= 0 {
		return def
	}
	return clampInt(v, minVal, maxVal)
}

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func buildSessionID(deviceUID string) string {
	var b strings.Builder
	for i := range len(deviceUID) {
		ch := deviceUID[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	prefix := b.String()
	if prefix == "" {
		prefix = "session"
	}
	if len(prefix) > 48 {
		prefix = prefix[:48]
	}
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixMilli(), hex.EncodeToString(suffix[:]))
}
