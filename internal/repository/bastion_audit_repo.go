package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

// MaxAuditRawOutputBytes 审计原文落库截断上限（64KB，防止单行过大）。
const MaxAuditRawOutputBytes = 64 * 1024

// MaxAuditCmdTextBytes 审计命令摘要落库上限（16KB，按字节计且不切断 UTF-8 字符）。
// AI 单命令与 WebSSH 会话摘要共用该上限；列本身自迁移 000025 起为 TEXT，上限只在这里约束。
const MaxAuditCmdTextBytes = 16 * 1024

// SSHExecAudit 表示一条受控只读 CLI 或 WebSSH 会话审计记录。
type SSHExecAudit struct {
	ID           int64          `json:"id"`
	TraceID      string         `json:"trace_id"`
	ActorType    string         `json:"actor_type"` // AI_AGENT | HUMAN_WEBSSH
	ActorID      string         `json:"actor_id"`
	DeviceUID    string         `json:"device_uid"`
	Hostname     string         `json:"hostname"`
	MgmtIP       string         `json:"mgmt_ip"`
	CommandText  string         `json:"command_text"`
	ExecStatus   string         `json:"exec_status"` // RUNNING | SUCCESS | CACHE_HIT | BLOCKED_WHITELIST | DEVICE_BUSY | QUEUE_TIMEOUT | TIMEOUT | ERROR
	CostMs       int            `json:"cost_ms"`
	RawOutput    string         `json:"raw_output"`
	ParsedJSON   map[string]any `json:"parsed_json,omitempty"`
	CastFilePath string         `json:"cast_file_path,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
}

// BastionAuditFilter 定义 SSH 审计分页过滤查询条件。
type BastionAuditFilter struct {
	TraceID    string
	DeviceUID  string
	ActorType  string
	ExecStatus string
	Limit      int
	Offset     int
}

// truncateUTF8Bytes 按字节上限安全截断字符串，回退至完整 UTF-8 字符边界
// （同时避免孤立首字节 0xC0..0xF7 与半截续字节 0x80..0xBF 触发 PostgreSQL UTF8 编码错误）。
func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// truncateAuditRawOutput 将超长原文按 64KB 安全截断至完整 UTF-8 字符边界。
func truncateAuditRawOutput(raw string) string {
	return truncateUTF8Bytes(raw, MaxAuditRawOutputBytes)
}

// truncateAuditCmdText 将超长命令摘要按 16KB 安全截断至完整 UTF-8 字符边界。
func truncateAuditCmdText(cmd string) string {
	return truncateUTF8Bytes(cmd, MaxAuditCmdTextBytes)
}

// ---------------------------------------------------------------------------
// PostgreSQL 17 审计仓储实现
// ---------------------------------------------------------------------------

func (r *pgBastionRepo) CreateAudit(ctx context.Context, audit *SSHExecAudit) (int64, error) {
	if audit == nil {
		return 0, errors.New("pg bastion repo: audit must not be nil")
	}

	audit.DeviceUID = utils.NormalizeDeviceUID(audit.DeviceUID)
	audit.CommandText = truncateAuditCmdText(audit.CommandText)
	audit.RawOutput = truncateAuditRawOutput(audit.RawOutput)

	var parsedBytes []byte
	if audit.ParsedJSON != nil {
		var err error
		parsedBytes, err = json.Marshal(audit.ParsedJSON)
		if err != nil {
			return 0, fmt.Errorf("pg bastion repo: marshal parsed_jsonb: %w", err)
		}
	}

	err := r.db.QueryRow(ctx,
		`INSERT INTO ssh_exec_audits
		 (trace_id, actor_type, actor_id, device_uid, hostname, mgmt_ip, command_text,
		  exec_status, cost_ms, raw_output, parsed_jsonb, cast_file_path)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		 RETURNING id, created_at`,
		audit.TraceID, audit.ActorType, audit.ActorID, audit.DeviceUID, audit.Hostname, audit.MgmtIP,
		audit.CommandText, audit.ExecStatus, audit.CostMs, audit.RawOutput, parsedBytes, audit.CastFilePath,
	).Scan(&audit.ID, &audit.CreatedAt)
	if err != nil {
		return 0, fmt.Errorf("pg bastion repo: create audit: %w", err)
	}
	return audit.ID, nil
}

func (r *pgBastionRepo) UpdateAudit(ctx context.Context, id int64, status string, costMs int, cmdText, castPath string) error {
	cmdText = truncateAuditCmdText(cmdText)
	tag, err := r.db.Exec(ctx,
		`UPDATE ssh_exec_audits
		 SET exec_status = $1, cost_ms = $2,
		     command_text = CASE WHEN $3 <> '' THEN $3 ELSE command_text END,
		     cast_file_path = CASE WHEN $4 <> '' THEN $4 ELSE cast_file_path END
		 WHERE id = $5`,
		status, costMs, cmdText, castPath, id,
	)
	if err != nil {
		return fmt.Errorf("pg bastion repo: update audit %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: id=%d", ErrBastionAuditNotFound, id)
	}
	return nil
}

func (r *pgBastionRepo) GetAuditByID(ctx context.Context, id int64) (*SSHExecAudit, error) {
	a := &SSHExecAudit{}
	var parsedRaw []byte
	err := r.db.QueryRow(ctx,
		`SELECT id, trace_id, actor_type, actor_id, device_uid, hostname, mgmt_ip,
		        command_text, exec_status, cost_ms, raw_output, parsed_jsonb, cast_file_path, created_at
		 FROM ssh_exec_audits WHERE id = $1`, id,
	).Scan(
		&a.ID, &a.TraceID, &a.ActorType, &a.ActorID, &a.DeviceUID, &a.Hostname, &a.MgmtIP,
		&a.CommandText, &a.ExecStatus, &a.CostMs, &a.RawOutput, &parsedRaw, &a.CastFilePath, &a.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: id=%d", ErrBastionAuditNotFound, id)
		}
		return nil, fmt.Errorf("pg bastion repo: get audit %d: %w", id, err)
	}
	if len(parsedRaw) > 0 {
		var m map[string]any
		if json.Unmarshal(parsedRaw, &m) == nil {
			a.ParsedJSON = m
		}
	}
	return a, nil
}

func (r *pgBastionRepo) ListAudits(ctx context.Context, filter BastionAuditFilter) ([]SSHExecAudit, int, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var clauses []string
	var args []any
	addCond := func(col string, val string) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if filter.TraceID != "" {
		addCond("trace_id", filter.TraceID)
	}
	if uid := utils.NormalizeDeviceUID(filter.DeviceUID); uid != "" {
		addCond("device_uid", uid)
	}
	if filter.ActorType != "" {
		addCond("actor_type", filter.ActorType)
	}
	if filter.ExecStatus != "" {
		addCond("exec_status", filter.ExecStatus)
	}

	whereSQL := ""
	if len(clauses) > 0 {
		whereSQL = " WHERE " + strings.Join(clauses, " AND ")
	}

	var total int
	if err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM ssh_exec_audits`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("pg bastion repo: count audits: %w", err)
	}

	queryArgs := append(append([]any{}, args...), limit, offset)
	querySQL := fmt.Sprintf(
		`SELECT id, trace_id, actor_type, actor_id, device_uid, hostname, mgmt_ip,
		        command_text, exec_status, cost_ms, raw_output, parsed_jsonb, cast_file_path, created_at
		 FROM ssh_exec_audits%s
		 ORDER BY created_at DESC, id DESC
		 LIMIT $%d OFFSET $%d`,
		whereSQL, len(args)+1, len(args)+2,
	)

	rows, err := r.db.Query(ctx, querySQL, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("pg bastion repo: list audits: %w", err)
	}
	defer rows.Close()

	items := make([]SSHExecAudit, 0)
	for rows.Next() {
		var a SSHExecAudit
		var parsedRaw []byte
		if err := rows.Scan(
			&a.ID, &a.TraceID, &a.ActorType, &a.ActorID, &a.DeviceUID, &a.Hostname, &a.MgmtIP,
			&a.CommandText, &a.ExecStatus, &a.CostMs, &a.RawOutput, &parsedRaw, &a.CastFilePath, &a.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("pg bastion repo: scan audit: %w", err)
		}
		if len(parsedRaw) > 0 {
			var m map[string]any
			if json.Unmarshal(parsedRaw, &m) == nil {
				a.ParsedJSON = m
			}
		}
		items = append(items, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("pg bastion repo: iterate audits: %w", err)
	}
	return items, total, nil
}

// ---------------------------------------------------------------------------
// 内存审计仓储实现
// ---------------------------------------------------------------------------

func (r *memBastionRepo) CreateAudit(_ context.Context, audit *SSHExecAudit) (int64, error) {
	if audit == nil {
		return 0, errors.New("mem bastion repo: audit must not be nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	audit.ID = r.nextAuditID
	r.nextAuditID++
	audit.DeviceUID = utils.NormalizeDeviceUID(audit.DeviceUID)
	audit.CommandText = truncateAuditCmdText(audit.CommandText)
	audit.RawOutput = truncateAuditRawOutput(audit.RawOutput)
	if audit.CreatedAt.IsZero() {
		audit.CreatedAt = time.Now().UTC()
	}

	r.audits[audit.ID] = cloneSSHExecAudit(audit)
	return audit.ID, nil
}

func (r *memBastionRepo) UpdateAudit(_ context.Context, id int64, status string, costMs int, cmdText, castPath string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	a, ok := r.audits[id]
	if !ok {
		return fmt.Errorf("%w: id=%d", ErrBastionAuditNotFound, id)
	}
	a.ExecStatus = status
	a.CostMs = costMs
	if cmdText != "" {
		a.CommandText = truncateAuditCmdText(cmdText)
	}
	if castPath != "" {
		a.CastFilePath = castPath
	}
	return nil
}

func (r *memBastionRepo) GetAuditByID(_ context.Context, id int64) (*SSHExecAudit, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	a, ok := r.audits[id]
	if !ok {
		return nil, fmt.Errorf("%w: id=%d", ErrBastionAuditNotFound, id)
	}
	return cloneSSHExecAudit(a), nil
}

func (r *memBastionRepo) ListAudits(_ context.Context, filter BastionAuditFilter) ([]SSHExecAudit, int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	normUID := utils.NormalizeDeviceUID(filter.DeviceUID)
	matched := make([]*SSHExecAudit, 0, len(r.audits))
	for _, a := range r.audits {
		if filter.TraceID != "" && a.TraceID != filter.TraceID {
			continue
		}
		if normUID != "" && a.DeviceUID != normUID {
			continue
		}
		if filter.ActorType != "" && a.ActorType != filter.ActorType {
			continue
		}
		if filter.ExecStatus != "" && a.ExecStatus != filter.ExecStatus {
			continue
		}
		matched = append(matched, a)
	}

	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID > matched[j].ID
	})

	total := len(matched)
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []SSHExecAudit{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}

	out := make([]SSHExecAudit, 0, end-offset)
	for _, a := range matched[offset:end] {
		out = append(out, *cloneSSHExecAudit(a))
	}
	return out, total, nil
}

func cloneSSHExecAudit(a *SSHExecAudit) *SSHExecAudit {
	if a == nil {
		return nil
	}
	cp := *a
	if a.ParsedJSON != nil {
		cp.ParsedJSON = maps.Clone(a.ParsedJSON)
	}
	return &cp
}
