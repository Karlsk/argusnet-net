package bastion

import (
	"context"
	"crypto/md5" //nolint:gosec // 仅用于进程内 15s 幂等缓存键摘要，非安全哈希
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

const (
	defaultCacheTTL         = 15 * time.Second
	defaultDisplayTimeout   = 10 * time.Second
	defaultProbeTimeout     = 15 * time.Second
	defaultPerDeviceQueue   = 8
	defaultQueueWaitTimeout = 15 * time.Second
	truncatedAIHint         = "输出超过 8KB 已按前 80 行 + 后 40 行智能截断；建议在命令末尾追加 '| include <关键字>' 精准过滤，或通过 audit_id 检索完整原文。"
	incompleteAIHint        = "设备侧输出不完整：已超 256KB 读流上限截断或分页输出被 'q' 提前退出，仅返回已获取的部分内容；请勿把该结果当作全量数据，建议在命令末尾追加 '| include <关键字>' 缩小输出范围后重试。"
)

// DeviceLocator 薄接口，用于按规范化 deviceUID 解析设备主机名与图库管理 IP，
// 避免 bastion 包与图数据库驱动产生紧耦合。
type DeviceLocator interface {
	ResolveDevice(ctx context.Context, deviceUID string) (hostname, mgmtIP string, err error)
}

// OutputParser 为 spec_03 预留的华为回显结构化解析钩子；返回 complete=false 时自动降级纯文本。
type OutputParser interface {
	Parse(command string, cleanedOutput string) (structured map[string]any, complete bool)
}

// graphDeviceLocator 基于 GraphDB.GetNodeByURI 的默认设备定位器。
type graphDeviceLocator struct {
	gdb graph.GraphDB
}

// NewGraphDeviceLocator 创建基于强类型 GraphDB.GetNodeByURI 的 DeviceLocator。
func NewGraphDeviceLocator(gdb graph.GraphDB) DeviceLocator {
	return &graphDeviceLocator{gdb: gdb}
}

func (l *graphDeviceLocator) ResolveDevice(ctx context.Context, deviceUID string) (string, string, error) {
	if l == nil || l.gdb == nil {
		return "", "", ErrDeviceOrIPNotFound
	}
	uid := utils.NormalizeDeviceUID(deviceUID)
	if uid == "" {
		return "", "", ErrDeviceOrIPNotFound
	}
	node, err := l.gdb.GetNodeByURI(ctx, "default", "device:"+uid)
	if err != nil {
		return "", "", fmt.Errorf("resolve device %q: %w", uid, err)
	}
	if node == nil {
		return "", "", fmt.Errorf("%w: %q", ErrDeviceOrIPNotFound, uid)
	}

	hostname := firstNonEmptyProp(node.Props, "hostname", "name")
	if hostname == "" {
		hostname = uid
	}
	mgmtIP := firstNonEmptyProp(node.Props, "management_ip", "mgmt_ip", "ip")
	return hostname, mgmtIP, nil
}

func firstNonEmptyProp(props map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := props[k].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// ExecRequest 定义受控只读 CLI 执行请求。
type ExecRequest struct {
	DeviceUID string `json:"device_uid"`
	Command   string `json:"command"`
	TraceID   string `json:"trace_id"`
	CallerID  string `json:"caller_id"`
	ActorType string `json:"actor_type,omitempty"` // 默认 AI_AGENT
}

// ExecResponse 定义二元清晰降级的只读 CLI 执行响应。
type ExecResponse struct {
	AuditID          int64          `json:"audit_id"`
	DeviceUID        string         `json:"device_uid"`
	Command          string         `json:"command"`
	Cached           bool           `json:"cached"`
	CostMs           int            `json:"cost_ms"`
	OutputFormat     string         `json:"output_format"` // "json" | "text"
	StructuredOutput map[string]any `json:"structured_output,omitempty"`
	RawOutput        string         `json:"raw_output,omitempty"`
	Truncated        bool           `json:"truncated"`
	TotalLines       int            `json:"total_lines"`
	AIHint           string         `json:"ai_hint,omitempty"`
}

type cacheEntry struct {
	resp      ExecResponse
	rawFull   string
	hostname  string
	mgmtIP    string
	expiresAt time.Time
}

type deviceQueue struct {
	queueGate chan struct{} // 容量 = 1 + per_device_queue_size (默认 9)，满队立即 Fast-Fail
	execLock  chan struct{} // 容量 = 1，单设备严格串行执行
}

type queuedExecResult struct {
	resp    ExecResponse
	rawFull string
}

// Gateway 是面向 AI/MCP 的华为设备受控只读 SSH 执行网关。
type Gateway struct {
	repo             repository.BastionRepository
	locator          DeviceLocator
	parser           OutputParser
	pool             *sshPool
	cfg              config.BastionConfig
	aesKey           []byte
	perDeviceQueue   int
	queueWaitTimeout time.Duration
	displayTimeout   time.Duration
	probeTimeout     time.Duration
	cacheTTL         time.Duration
	maxStreamBytes   int
	maxCleanBytes    int

	sfGroup singleflight.Group

	cacheMu sync.RWMutex
	cache   map[string]cacheEntry

	queueMu sync.Mutex
	queues  map[string]*deviceQueue

	nowFn func() time.Time
}

// NewGateway 创建受控只读 SSH 执行网关。
func NewGateway(
	repo repository.BastionRepository,
	locator DeviceLocator,
	cfg config.BastionConfig,
	dialer SSHDialer,
	parser OutputParser,
) *Gateway {
	queueSize := cfg.PerDeviceQueueSize
	if queueSize <= 0 {
		queueSize = defaultPerDeviceQueue
	}
	queueWait := time.Duration(cfg.QueueWaitTimeoutSec) * time.Second
	if queueWait <= 0 {
		queueWait = defaultQueueWaitTimeout
	}
	idleTTL := time.Duration(cfg.IdleTTLSec) * time.Second
	if idleTTL <= 0 {
		idleTTL = defaultIdleTTL
	}

	return &Gateway{
		repo:             repo,
		locator:          locator,
		parser:           parser,
		pool:             newSSHPool(dialer, idleTTL),
		cfg:              cfg,
		aesKey:           []byte(cfg.AESKey),
		perDeviceQueue:   queueSize,
		queueWaitTimeout: queueWait,
		displayTimeout:   defaultDisplayTimeout,
		probeTimeout:     defaultProbeTimeout,
		cacheTTL:         defaultCacheTTL,
		maxStreamBytes:   maxStreamReadBytes,
		maxCleanBytes:    DefaultMaxCleanOutputBytes,
		cache:            make(map[string]cacheEntry),
		queues:           make(map[string]*deviceQueue),
		nowFn:            time.Now,
	}
}

// Close 优雅关闭 AI SSH 连接池与后台回收协程。
func (g *Gateway) Close() error {
	if g.pool != nil {
		return g.pool.Close()
	}
	return nil
}

// ExecReadonlyCLI 按安全与稳定性流水线执行单条华为只读 CLI 命令，并确保全路径审计落库。
func (g *Gateway) ExecReadonlyCLI(ctx context.Context, req ExecRequest) (*ExecResponse, error) {
	start := g.nowFn()
	uid := utils.NormalizeDeviceUID(req.DeviceUID)
	actorType := strings.TrimSpace(req.ActorType)
	if actorType == "" {
		actorType = "AI_AGENT"
	}
	actorID := strings.TrimSpace(req.CallerID)
	if actorID == "" {
		actorID = "system"
	}

	if uid == "" {
		return nil, fmt.Errorf("%w: empty device_uid", ErrDeviceOrIPNotFound)
	}

	// 1. 华为 VRPv8 只读白名单硬拦截（建连前同步拦截并记录 BLOCKED_WHITELIST 审计）
	cleanCmd, isProbeCmd, err := ValidateHuaweiReadonlyCommand(req.Command)
	if err != nil {
		g.writeAudit(ctx, &repository.SSHExecAudit{
			TraceID:     req.TraceID,
			ActorType:   actorType,
			ActorID:     actorID,
			DeviceUID:   uid,
			CommandText: req.Command,
			ExecStatus:  "BLOCKED_WHITELIST",
			CostMs:      int(g.nowFn().Sub(start).Milliseconds()),
			RawOutput:   err.Error(),
		})
		return nil, err
	}

	// 2. 15s 进程内 TTL 缓存命中（不进队列、不碰 SSH）
	cacheKey := buildCacheKey(uid, cleanCmd)
	if hit, ok := g.getCache(cacheKey); ok {
		resp := cloneExecResponse(hit.resp)
		resp.Cached = true
		resp.CostMs = int(g.nowFn().Sub(start).Milliseconds())
		resp.AuditID = g.writeAudit(ctx, &repository.SSHExecAudit{
			TraceID:     req.TraceID,
			ActorType:   actorType,
			ActorID:     actorID,
			DeviceUID:   uid,
			Hostname:    hit.hostname,
			MgmtIP:      hit.mgmtIP,
			CommandText: cleanCmd,
			ExecStatus:  "CACHE_HIT",
			CostMs:      resp.CostMs,
			RawOutput:   hit.rawFull,
			ParsedJSON:  resp.StructuredOutput,
		})
		return &resp, nil
	}

	// 3. 设备定位与凭据/权限校验（前置快速失败，不占用设备队列）
	target, hostname, err := g.resolveTargetAndCred(ctx, uid)
	if err != nil {
		g.writeAudit(ctx, &repository.SSHExecAudit{
			TraceID:     req.TraceID,
			ActorType:   actorType,
			ActorID:     actorID,
			DeviceUID:   uid,
			Hostname:    hostname,
			MgmtIP:      target.Host,
			CommandText: cleanCmd,
			ExecStatus:  "ERROR",
			CostMs:      int(g.nowFn().Sub(start).Milliseconds()),
			RawOutput:   err.Error(),
		})
		return nil, err
	}

	// 4. singleflight.DoChan 合并同设备同命令并发，使用独立超时的 execCtx 防止 Caller A 取消连坐 Caller B
	cmdTimeout := g.displayTimeout
	if isProbeCmd {
		cmdTimeout = g.probeTimeout
	}
	ch := g.sfGroup.DoChan(cacheKey, func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), g.queueWaitTimeout+cmdTimeout)
		defer cancel()
		return g.runQueuedSSH(sfCtx, uid, hostname, target, cleanCmd, cmdTimeout, cacheKey)
	})

	select {
	case <-ctx.Done():
		g.writeAudit(ctx, &repository.SSHExecAudit{
			TraceID:     req.TraceID,
			ActorType:   actorType,
			ActorID:     actorID,
			DeviceUID:   uid,
			Hostname:    hostname,
			MgmtIP:      target.Host,
			CommandText: cleanCmd,
			ExecStatus:  "TIMEOUT",
			CostMs:      int(g.nowFn().Sub(start).Milliseconds()),
			RawOutput:   ctx.Err().Error(),
		})
		return nil, fmt.Errorf("%w: %w", ErrSSHExecutionFailed, ctx.Err())

	case res := <-ch:
		costMs := int(g.nowFn().Sub(start).Milliseconds())
		if res.Err != nil {
			status := classifyExecErrorStatus(res.Err)
			g.writeAudit(ctx, &repository.SSHExecAudit{
				TraceID:     req.TraceID,
				ActorType:   actorType,
				ActorID:     actorID,
				DeviceUID:   uid,
				Hostname:    hostname,
				MgmtIP:      target.Host,
				CommandText: cleanCmd,
				ExecStatus:  status,
				CostMs:      costMs,
				RawOutput:   res.Err.Error(),
			})
			return nil, res.Err
		}

		qRes := res.Val.(*queuedExecResult)
		resp := cloneExecResponse(qRes.resp)
		resp.CostMs = costMs
		resp.AuditID = g.writeAudit(ctx, &repository.SSHExecAudit{
			TraceID:     req.TraceID,
			ActorType:   actorType,
			ActorID:     actorID,
			DeviceUID:   uid,
			Hostname:    hostname,
			MgmtIP:      target.Host,
			CommandText: cleanCmd,
			ExecStatus:  "SUCCESS",
			CostMs:      costMs,
			RawOutput:   qRes.rawFull,
			ParsedJSON:  resp.StructuredOutput,
		})
		return &resp, nil
	}
}

func (g *Gateway) resolveTargetAndCred(ctx context.Context, uid string) (DialTarget, string, error) {
	if g.repo == nil {
		return DialTarget{}, "", fmt.Errorf("%w: bastion repository not configured", ErrCredentialNotFound)
	}

	ext, err := g.repo.GetDeviceExtAttr(ctx, uid)
	if err != nil {
		if errors.Is(err, repository.ErrDeviceExtAttrNotFound) {
			return DialTarget{}, "", fmt.Errorf("%w: device %q has no ssh credential bound", ErrCredentialNotFound, uid)
		}
		return DialTarget{}, "", fmt.Errorf("%w: load device ext attr: %w", ErrSSHExecutionFailed, err)
	}
	if ext.SSHCredentialID == nil || *ext.SSHCredentialID <= 0 {
		return DialTarget{}, "", fmt.Errorf("%w: device %q has no ssh credential bound", ErrCredentialNotFound, uid)
	}

	cred, err := g.repo.GetCredential(ctx, *ext.SSHCredentialID)
	if err != nil {
		if errors.Is(err, repository.ErrBastionCredentialNotFound) {
			return DialTarget{}, "", fmt.Errorf("%w: credential id=%d", ErrCredentialNotFound, *ext.SSHCredentialID)
		}
		return DialTarget{}, "", fmt.Errorf("%w: load credential: %w", ErrSSHExecutionFailed, err)
	}

	if g.cfg.EnforceReadonlyCred && cred.PrivilegeLevel != "READ_ONLY" {
		return DialTarget{}, "", fmt.Errorf("%w: credential %q privilege=%q is not READ_ONLY", ErrPrivilegeDenied, cred.CredName, cred.PrivilegeLevel)
	}

	hostname := uid
	var mgmtIP string
	if g.locator != nil {
		if h, ip, locErr := g.locator.ResolveDevice(ctx, uid); locErr == nil {
			if h != "" {
				hostname = h
			}
			mgmtIP = ip
		}
	}
	// mgmt_ip_override 优先级高于图库 Device.management_ip
	if override := strings.TrimSpace(ext.MgmtIPOverride); override != "" {
		mgmtIP = override
	}
	if mgmtIP == "" {
		return DialTarget{}, hostname, fmt.Errorf("%w: device %q has no management_ip", ErrDeviceOrIPNotFound, uid)
	}

	plainSecret, err := crypto.DecryptAESGCM(g.aesKey, cred.EncryptedSecret)
	if err != nil {
		return DialTarget{Host: mgmtIP}, hostname, fmt.Errorf("%w: decrypt credential: %w", ErrSSHExecutionFailed, err)
	}

	target := DialTarget{
		Host:     mgmtIP,
		Port:     cred.SSHPort,
		Username: cred.Username,
		AuthType: cred.AuthType,
		Secret:   plainSecret,
		CredSig:  ComputeCredSignature(mgmtIP, cred.SSHPort, cred.Username, cred.AuthType, cred.EncryptedSecret),
	}
	return target, hostname, nil
}

func (g *Gateway) runQueuedSSH(
	sfCtx context.Context,
	uid string,
	hostname string,
	target DialTarget,
	cleanCmd string,
	cmdTimeout time.Duration,
	cacheKey string,
) (*queuedExecResult, error) {
	dq := g.getOrCreateDeviceQueue(uid)

	// 1. 外层非阻塞入队闸门（1 执行 + N 排队），满队立即 Fast-Fail
	select {
	case dq.queueGate <- struct{}{}:
		defer func() { <-dq.queueGate }()
	default:
		return nil, fmt.Errorf("%w: device %q queue capacity (%d) exceeded", ErrDeviceBusy, uid, cap(dq.queueGate))
	}

	// 2. 内层单设备串行执行锁，支持 queue_wait_timeout 超时退队
	waitTimer := time.NewTimer(g.queueWaitTimeout)
	select {
	case dq.execLock <- struct{}{}:
		waitTimer.Stop()
		defer func() { <-dq.execLock }()
	case <-waitTimer.C:
		return nil, fmt.Errorf("%w: device %q waited over %s", ErrQueueTimeout, uid, g.queueWaitTimeout)
	case <-sfCtx.Done():
		waitTimer.Stop()
		return nil, fmt.Errorf("%w: %w", ErrQueueTimeout, sfCtx.Err())
	}

	// 3. 拿到串行锁后以命令独立超时执行池内 SSH
	cmdCtx, cancel := context.WithTimeout(sfCtx, cmdTimeout)
	defer cancel()

	rawOut, incomplete, err := g.pool.Exec(cmdCtx, uid, target, cleanCmd, g.maxStreamBytes)
	if err != nil {
		return nil, err
	}

	// 4. 清洗并按二元降级契约构造响应；设备侧输出不完整时跳过结构化解析，避免残缺数据误导诊断
	cleaned, totalLines, truncated := CleanAndTruncateOutput(rawOut, cleanCmd, g.maxCleanBytes)
	resp := ExecResponse{
		DeviceUID:  uid,
		Command:    cleanCmd,
		Cached:     false,
		TotalLines: totalLines,
		Truncated:  truncated || incomplete,
	}

	if incomplete {
		resp.OutputFormat = "text"
		resp.RawOutput = cleaned
		resp.AIHint = incompleteAIHint
		if truncated {
			resp.AIHint += truncatedAIHint
		}
	} else {
		if g.parser != nil {
			if structured, complete := g.parser.Parse(cleanCmd, cleaned); complete {
				resp.OutputFormat = "json"
				resp.StructuredOutput = structured
			}
		}
		if resp.OutputFormat == "" {
			resp.OutputFormat = "text"
			resp.RawOutput = cleaned
			if truncated {
				resp.AIHint = truncatedAIHint
			}
		}
	}

	g.setCache(cacheKey, resp, rawOut, hostname, target.Host)
	return &queuedExecResult{resp: resp, rawFull: rawOut}, nil
}

func (g *Gateway) getOrCreateDeviceQueue(uid string) *deviceQueue {
	g.queueMu.Lock()
	defer g.queueMu.Unlock()
	if dq, ok := g.queues[uid]; ok {
		return dq
	}
	dq := &deviceQueue{
		queueGate: make(chan struct{}, 1+g.perDeviceQueue),
		execLock:  make(chan struct{}, 1),
	}
	g.queues[uid] = dq
	return dq
}

func (g *Gateway) getCache(key string) (cacheEntry, bool) {
	now := g.nowFn()
	g.cacheMu.RLock()
	entry, ok := g.cache[key]
	g.cacheMu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		return cacheEntry{}, false
	}
	return entry, true
}

func (g *Gateway) setCache(key string, resp ExecResponse, rawFull, hostname, mgmtIP string) {
	g.cacheMu.Lock()
	g.cache[key] = cacheEntry{
		resp:      cloneExecResponse(resp),
		rawFull:   rawFull,
		hostname:  hostname,
		mgmtIP:    mgmtIP,
		expiresAt: g.nowFn().Add(g.cacheTTL),
	}
	g.cacheMu.Unlock()
}

func (g *Gateway) writeAudit(ctx context.Context, audit *repository.SSHExecAudit) int64 {
	if g.repo == nil {
		return 0
	}
	// 使用独立超时上下文落审计，避免因原请求 ctx 取消导致审计丢失
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	id, err := g.repo.CreateAudit(auditCtx, audit)
	if err != nil {
		slog.Warn("bastion gateway: write ssh exec audit failed", "device_uid", audit.DeviceUID, "status", audit.ExecStatus, "error", err)
		return 0
	}
	return id
}

func buildCacheKey(uid, cleanCmd string) string {
	sum := md5.Sum([]byte(cleanCmd)) //nolint:gosec // 非安全场景，仅作缓存键
	return uid + ":" + hex.EncodeToString(sum[:])
}

func classifyExecErrorStatus(err error) string {
	switch {
	case errors.Is(err, ErrDeviceBusy):
		return "DEVICE_BUSY"
	case errors.Is(err, ErrQueueTimeout):
		return "QUEUE_TIMEOUT"
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	default:
		return "ERROR"
	}
}

func cloneExecResponse(r ExecResponse) ExecResponse {
	cp := r
	if r.StructuredOutput != nil {
		cp.StructuredOutput = maps.Clone(r.StructuredOutput)
	}
	return cp
}
