// Package repository 负责 PostgreSQL 元数据存储
package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrRCAReportNotFound = errors.New("rca report not found")
)

// RCAReportRecord RCA 诊断报告主表记录
type RCAReportRecord struct {
	ID               int64      `json:"id"`
	IncidentID       string     `json:"incident_id"`
	TaskID           string     `json:"task_id"`
	WorkflowID       string     `json:"workflow_id"`
	RootCauseURI     string     `json:"root_cause_uri"`
	RootCauseType    string     `json:"root_cause_type"`
	Title            string     `json:"title"`
	Conclusion       string     `json:"conclusion"`
	Confidence       int        `json:"confidence"`
	ImpactScope      []string   `json:"impact_scope"`
	MitigationAction string     `json:"mitigation_action"`
	Status           string     `json:"status"` // running / completed / failed
	DurationMs       int64      `json:"duration_ms"`
	UserRating       int        `json:"user_rating"`   // 1 ~ 5 星评价
	UserFeedback     string     `json:"user_feedback"` // 反馈原因与标签
	RatedAt          *time.Time `json:"rated_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

// RCAStepRecord 排障链路思考过程节点记录
type RCAStepRecord struct {
	ID         int64          `json:"id"`
	ReportID   int64          `json:"report_id"`
	IncidentID string         `json:"incident_id"`
	StepIndex  int            `json:"step_index"`
	NodeID     string         `json:"node_id"`
	NodeName   string         `json:"node_name"`
	NodeType   string         `json:"node_type"`
	ExecType   string         `json:"exec_type"`
	MCPTool    string         `json:"mcp_tool,omitempty"`
	LLMModel   string         `json:"llm_model,omitempty"`
	Status     string         `json:"status"`
	Summary    string         `json:"summary"`
	Details    map[string]any `json:"details,omitempty"`
	Logs       []string       `json:"logs"`
	ElapsedMs  int64          `json:"elapsed_ms"`
	CreatedAt  time.Time      `json:"created_at"`
}

// RCAStats RCA 宏观成效统计
type RCAStats struct {
	TotalReports          int                         `json:"total_reports"`
	AnalyzedIncidents     int                         `json:"analyzed_incidents"`
	TotalIncidents        int                         `json:"total_incidents"`
	CoverageRate          float64                     `json:"coverage_rate"` // 排障覆盖率 0 ~ 100%
	AvgDurationMs         int64                       `json:"avg_duration_ms"`
	AvgRating             float64                     `json:"avg_rating"`
	RootCauseDistribution []RootCauseDistributionItem `json:"root_cause_distribution"`
}

// RootCauseDistributionItem 根因类别分布项
type RootCauseDistributionItem struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// RCARepository RCA 报告与链路步骤持久化仓储接口
type RCARepository interface {
	CreateReport(ctx context.Context, report *RCAReportRecord) (*RCAReportRecord, error)
	UpdateReport(ctx context.Context, report *RCAReportRecord) error
	SaveReportFeedback(ctx context.Context, reportID int64, rating int, feedback string) error
	SaveStep(ctx context.Context, step *RCAStepRecord) error
	GetReportByID(ctx context.Context, reportID int64) (*RCAReportRecord, []*RCAStepRecord, error)
	GetLatestReport(ctx context.Context, incidentID string) (*RCAReportRecord, []*RCAStepRecord, error)
	GetLatestCompletedReport(ctx context.Context, incidentID string) (*RCAReportRecord, []*RCAStepRecord, error)
	ListReportsByIncident(ctx context.Context, incidentID string) ([]*RCAReportRecord, error)
	GetStats(ctx context.Context) (*RCAStats, error)
}

// PGRCARepository 基于 PostgreSQL 的 RCA 仓储实现
type PGRCARepository struct {
	pool *pgxpool.Pool
}

// NewPGRCARepository 创建 PGRCARepository
func NewPGRCARepository(pool *pgxpool.Pool) *PGRCARepository {
	return &PGRCARepository{pool: pool}
}

func (r *PGRCARepository) CreateReport(ctx context.Context, report *RCAReportRecord) (*RCAReportRecord, error) {
	if r.pool == nil {
		return nil, errors.New("pg pool is nil")
	}

	impactJSON, _ := json.Marshal(report.ImpactScope)
	if len(report.ImpactScope) == 0 {
		impactJSON = []byte("[]")
	}

	// 创建时不插入 user_rating / user_feedback / rated_at，
	// 由 DB DEFAULT 控制（避免触发 rca_reports_user_rating_check 等约束）
	query := `
		INSERT INTO rca_reports (
			incident_id, task_id, workflow_id, root_cause_uri, root_cause_type,
			title, conclusion, confidence, impact_scope, mitigation_action,
			status, duration_ms, created_at, completed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING id, created_at`

	now := time.Now()
	if report.CreatedAt.IsZero() {
		report.CreatedAt = now
	}

	err := r.pool.QueryRow(ctx, query,
		report.IncidentID,
		report.TaskID,
		report.WorkflowID,
		report.RootCauseURI,
		report.RootCauseType,
		report.Title,
		report.Conclusion,
		report.Confidence,
		impactJSON,
		report.MitigationAction,
		report.Status,
		report.DurationMs,
		report.CreatedAt,
		report.CompletedAt,
	).Scan(&report.ID, &report.CreatedAt)

	if err != nil {
		return nil, fmt.Errorf("insert rca_reports: %w", err)
	}

	return report, nil
}


func (r *PGRCARepository) UpdateReport(ctx context.Context, report *RCAReportRecord) error {
	if r.pool == nil {
		return errors.New("pg pool is nil")
	}

	impactJSON, _ := json.Marshal(report.ImpactScope)
	if len(report.ImpactScope) == 0 {
		impactJSON = []byte("[]")
	}

	query := `
		UPDATE rca_reports SET
			task_id = $1,
			root_cause_uri = $2,
			root_cause_type = $3,
			title = $4,
			conclusion = $5,
			confidence = $6,
			impact_scope = $7,
			mitigation_action = $8,
			status = $9,
			duration_ms = $10,
			completed_at = $11
		WHERE id = $12`

	cmdTag, err := r.pool.Exec(ctx, query,
		report.TaskID,
		report.RootCauseURI,
		report.RootCauseType,
		report.Title,
		report.Conclusion,
		report.Confidence,
		impactJSON,
		report.MitigationAction,
		report.Status,
		report.DurationMs,
		report.CompletedAt,
		report.ID,
	)
	if err != nil {
		return fmt.Errorf("update rca_reports: %w", err)
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrRCAReportNotFound
	}
	return nil
}

func (r *PGRCARepository) SaveReportFeedback(ctx context.Context, reportID int64, rating int, feedback string) error {
	if r.pool == nil {
		return errors.New("pg pool is nil")
	}

	query := `
		UPDATE rca_reports SET
			user_rating = $1,
			user_feedback = $2,
			rated_at = $3
		WHERE id = $4`

	now := time.Now()
	cmdTag, err := r.pool.Exec(ctx, query, rating, feedback, now, reportID)
	if err != nil {
		return fmt.Errorf("update rca_reports feedback: %w", err)
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrRCAReportNotFound
	}
	return nil
}

func (r *PGRCARepository) SaveStep(ctx context.Context, step *RCAStepRecord) error {
	if r.pool == nil {
		return errors.New("pg pool is nil")
	}

	detailsJSON, _ := json.Marshal(step.Details)
	if len(step.Details) == 0 {
		detailsJSON = []byte("{}")
	}
	logsJSON, _ := json.Marshal(step.Logs)
	if len(step.Logs) == 0 {
		logsJSON = []byte("[]")
	}

	query := `
		INSERT INTO rca_steps (
			report_id, incident_id, step_index, node_id, node_name,
			node_type, exec_type, mcp_tool, llm_model, status,
			summary, details, logs, elapsed_ms, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		RETURNING id, created_at`

	now := time.Now()
	if step.CreatedAt.IsZero() {
		step.CreatedAt = now
	}

	err := r.pool.QueryRow(ctx, query,
		step.ReportID,
		step.IncidentID,
		step.StepIndex,
		step.NodeID,
		step.NodeName,
		step.NodeType,
		step.ExecType,
		step.MCPTool,
		step.LLMModel,
		step.Status,
		step.Summary,
		detailsJSON,
		logsJSON,
		step.ElapsedMs,
		step.CreatedAt,
	).Scan(&step.ID, &step.CreatedAt)

	if err != nil {
		return fmt.Errorf("insert rca_steps: %w", err)
	}
	return nil
}

func (r *PGRCARepository) GetLatestReport(ctx context.Context, incidentID string) (*RCAReportRecord, []*RCAStepRecord, error) {
	if r.pool == nil {
		return nil, nil, errors.New("pg pool is nil")
	}

	reportQuery := `
		SELECT id, incident_id, 
		       COALESCE(task_id, ''), 
		       COALESCE(workflow_id, 'nightgate_analysis'), 
		       COALESCE(root_cause_uri, ''), 
		       COALESCE(root_cause_type, ''),
		       COALESCE(title, ''), 
		       COALESCE(conclusion, ''), 
		       COALESCE(confidence, 0), 
		       impact_scope, 
		       COALESCE(mitigation_action, ''),
		       COALESCE(status, 'running'), 
		       COALESCE(duration_ms, 0), 
		       COALESCE(user_rating, 0), 
		       COALESCE(user_feedback, ''), 
		       rated_at, created_at, completed_at
		FROM rca_reports
		WHERE incident_id = $1
		ORDER BY created_at DESC
		LIMIT 1`

	var rep RCAReportRecord
	var impactRaw []byte

	err := r.pool.QueryRow(ctx, reportQuery, incidentID).Scan(
		&rep.ID, &rep.IncidentID, &rep.TaskID, &rep.WorkflowID, &rep.RootCauseURI, &rep.RootCauseType,
		&rep.Title, &rep.Conclusion, &rep.Confidence, &impactRaw, &rep.MitigationAction,
		&rep.Status, &rep.DurationMs, &rep.UserRating, &rep.UserFeedback, &rep.RatedAt, &rep.CreatedAt, &rep.CompletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, nil // 无历史记录
		}
		return nil, nil, fmt.Errorf("query latest rca_reports: %w", err)
	}
	if len(impactRaw) > 0 {
		_ = json.Unmarshal(impactRaw, &rep.ImpactScope)
	}

	// 查询对应的 steps，过滤掉 running 态（服务中断导致的残留步骤）
	stepsQuery := `
		SELECT id, report_id, incident_id, step_index, node_id, node_name,
		       COALESCE(node_type, 'general'), 
		       COALESCE(exec_type, 'local'), 
		       COALESCE(mcp_tool, ''), 
		       COALESCE(llm_model, ''), 
		       COALESCE(status, 'success'),
		       COALESCE(summary, ''), 
		       details, logs, 
		       COALESCE(elapsed_ms, 0), created_at
		FROM rca_steps
		WHERE report_id = $1 AND status != 'running'
		ORDER BY step_index ASC, id ASC`

	rows, err := r.pool.Query(ctx, stepsQuery, rep.ID)
	if err != nil {
		return &rep, nil, fmt.Errorf("query rca_steps: %w", err)
	}
	defer rows.Close()

	var steps []*RCAStepRecord
	for rows.Next() {
		var s RCAStepRecord
		var detailsRaw []byte
		if err := rows.Scan(
			&s.ID, &s.ReportID, &s.IncidentID, &s.StepIndex, &s.NodeID, &s.NodeName,
			&s.NodeType, &s.ExecType, &s.MCPTool, &s.LLMModel, &s.Status,
			&s.Summary, &detailsRaw, &s.Logs, &s.ElapsedMs, &s.CreatedAt,
		); err != nil {
			slog.Warn("scan rca_step failed in GetLatestReport", "error", err)
			continue
		}
		if len(detailsRaw) > 0 {
			_ = json.Unmarshal(detailsRaw, &s.Details)
		}
		steps = append(steps, &s)
	}
	return &rep, steps, nil
}

func (r *PGRCARepository) GetLatestCompletedReport(ctx context.Context, incidentID string) (*RCAReportRecord, []*RCAStepRecord, error) {
	if r.pool == nil {
		return nil, nil, errors.New("pg pool is nil")
	}

	reportQuery := `
		SELECT id, incident_id, 
		       COALESCE(task_id, ''), 
		       COALESCE(workflow_id, 'nightgate_analysis'), 
		       COALESCE(root_cause_uri, ''), 
		       COALESCE(root_cause_type, ''),
		       COALESCE(title, ''), 
		       COALESCE(conclusion, ''), 
		       COALESCE(confidence, 0), 
		       impact_scope, 
		       COALESCE(mitigation_action, ''),
		       COALESCE(status, 'completed'), 
		       COALESCE(duration_ms, 0), 
		       COALESCE(user_rating, 0), 
		       COALESCE(user_feedback, ''), 
		       rated_at, created_at, completed_at
		FROM rca_reports
		WHERE incident_id = $1 AND status = 'completed'
		ORDER BY created_at DESC
		LIMIT 1`

	var rep RCAReportRecord
	var impactRaw []byte

	err := r.pool.QueryRow(ctx, reportQuery, incidentID).Scan(
		&rep.ID, &rep.IncidentID, &rep.TaskID, &rep.WorkflowID, &rep.RootCauseURI, &rep.RootCauseType,
		&rep.Title, &rep.Conclusion, &rep.Confidence, &impactRaw, &rep.MitigationAction,
		&rep.Status, &rep.DurationMs, &rep.UserRating, &rep.UserFeedback, &rep.RatedAt, &rep.CreatedAt, &rep.CompletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, nil // 无历史已完成记录
		}
		return nil, nil, fmt.Errorf("query latest rca_reports: %w", err)
	}
	if len(impactRaw) > 0 {
		_ = json.Unmarshal(impactRaw, &rep.ImpactScope)
	}

	// 查询对应的 steps，过滤掉 running 态（服务中断导致的残留步骤）
	stepsQuery := `
		SELECT id, report_id, incident_id, step_index, node_id, node_name,
		       COALESCE(node_type, 'general'), 
		       COALESCE(exec_type, 'local'), 
		       COALESCE(mcp_tool, ''), 
		       COALESCE(llm_model, ''), 
		       COALESCE(status, 'success'),
		       COALESCE(summary, ''), 
		       details, logs, 
		       COALESCE(elapsed_ms, 0), created_at
		FROM rca_steps
		WHERE report_id = $1 AND status != 'running'
		ORDER BY step_index ASC, id ASC`

	rows, err := r.pool.Query(ctx, stepsQuery, rep.ID)
	if err != nil {
		return &rep, nil, fmt.Errorf("query rca_steps: %w", err)
	}
	defer rows.Close()

	var steps []*RCAStepRecord
	for rows.Next() {
		var s RCAStepRecord
		var detRaw, logsRaw []byte
		if err := rows.Scan(
			&s.ID, &s.ReportID, &s.IncidentID, &s.StepIndex, &s.NodeID, &s.NodeName,
			&s.NodeType, &s.ExecType, &s.MCPTool, &s.LLMModel, &s.Status,
			&s.Summary, &detRaw, &logsRaw, &s.ElapsedMs, &s.CreatedAt,
		); err != nil {
			slog.Warn("scan rca_step failed", "error", err)
			continue
		}
		if len(detRaw) > 0 {
			_ = json.Unmarshal(detRaw, &s.Details)
		}
		if len(logsRaw) > 0 {
			_ = json.Unmarshal(logsRaw, &s.Logs)
		}
		steps = append(steps, &s)
	}

	return &rep, steps, nil
}

func (r *PGRCARepository) GetReportByID(ctx context.Context, reportID int64) (*RCAReportRecord, []*RCAStepRecord, error) {
	if r.pool == nil {
		return nil, nil, errors.New("pg pool is nil")
	}

	reportQuery := `
		SELECT id, incident_id, 
		       COALESCE(task_id, ''), 
		       COALESCE(workflow_id, 'nightgate_analysis'), 
		       COALESCE(root_cause_uri, ''), 
		       COALESCE(root_cause_type, ''),
		       COALESCE(title, ''), 
		       COALESCE(conclusion, ''), 
		       COALESCE(confidence, 0), 
		       impact_scope, 
		       COALESCE(mitigation_action, ''),
		       COALESCE(status, 'running'), 
		       COALESCE(duration_ms, 0), 
		       COALESCE(user_rating, 0), 
		       COALESCE(user_feedback, ''), 
		       rated_at, created_at, completed_at
		FROM rca_reports
		WHERE id = $1`

	var rep RCAReportRecord
	var impactRaw []byte

	err := r.pool.QueryRow(ctx, reportQuery, reportID).Scan(
		&rep.ID, &rep.IncidentID, &rep.TaskID, &rep.WorkflowID, &rep.RootCauseURI, &rep.RootCauseType,
		&rep.Title, &rep.Conclusion, &rep.Confidence, &impactRaw, &rep.MitigationAction,
		&rep.Status, &rep.DurationMs, &rep.UserRating, &rep.UserFeedback, &rep.RatedAt, &rep.CreatedAt, &rep.CompletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, ErrRCAReportNotFound
		}
		return nil, nil, fmt.Errorf("query rca_reports by id: %w", err)
	}
	if len(impactRaw) > 0 {
		_ = json.Unmarshal(impactRaw, &rep.ImpactScope)
	}

	// 过滤掉 running 态（服务中断导致的残留步骤）
	stepsQuery := `
		SELECT id, report_id, incident_id, step_index, node_id, node_name,
		       COALESCE(node_type, 'general'), 
		       COALESCE(exec_type, 'local'), 
		       COALESCE(mcp_tool, ''), 
		       COALESCE(llm_model, ''), 
		       COALESCE(status, 'success'),
		       COALESCE(summary, ''), 
		       details, logs, 
		       COALESCE(elapsed_ms, 0), created_at
		FROM rca_steps
		WHERE report_id = $1 AND status != 'running'
		ORDER BY step_index ASC, id ASC`

	rows, err := r.pool.Query(ctx, stepsQuery, rep.ID)
	if err != nil {
		return &rep, nil, fmt.Errorf("query rca_steps: %w", err)
	}
	defer rows.Close()

	var steps []*RCAStepRecord
	for rows.Next() {
		var s RCAStepRecord
		var detRaw, logsRaw []byte
		if err := rows.Scan(
			&s.ID, &s.ReportID, &s.IncidentID, &s.StepIndex, &s.NodeID, &s.NodeName,
			&s.NodeType, &s.ExecType, &s.MCPTool, &s.LLMModel, &s.Status,
			&s.Summary, &detRaw, &logsRaw, &s.ElapsedMs, &s.CreatedAt,
		); err != nil {
			slog.Warn("scan rca_step failed in GetReportByID", "error", err)
			continue
		}
		if len(detRaw) > 0 {
			_ = json.Unmarshal(detRaw, &s.Details)
		}
		if len(logsRaw) > 0 {
			_ = json.Unmarshal(logsRaw, &s.Logs)
		}
		steps = append(steps, &s)
	}
	return &rep, steps, nil
}

func (r *PGRCARepository) ListReportsByIncident(ctx context.Context, incidentID string) ([]*RCAReportRecord, error) {
	if r.pool == nil {
		return nil, errors.New("pg pool is nil")
	}

	query := `
		SELECT id, incident_id, 
		       COALESCE(task_id, ''), 
		       COALESCE(workflow_id, 'nightgate_analysis'), 
		       COALESCE(root_cause_uri, ''), 
		       COALESCE(root_cause_type, ''),
		       COALESCE(title, ''), 
		       COALESCE(conclusion, ''), 
		       COALESCE(confidence, 0), 
		       impact_scope, 
		       COALESCE(mitigation_action, ''),
		       COALESCE(status, 'running'), 
		       COALESCE(duration_ms, 0), 
		       COALESCE(user_rating, 0), 
		       COALESCE(user_feedback, ''), 
		       rated_at, created_at, completed_at
		FROM rca_reports
		WHERE incident_id = $1
		ORDER BY created_at DESC`

	rows, err := r.pool.Query(ctx, query, incidentID)
	if err != nil {
		return nil, fmt.Errorf("list rca_reports: %w", err)
	}
	defer rows.Close()

	list := make([]*RCAReportRecord, 0)
	for rows.Next() {
		var rep RCAReportRecord
		var impactRaw []byte
		if err := rows.Scan(
			&rep.ID, &rep.IncidentID, &rep.TaskID, &rep.WorkflowID, &rep.RootCauseURI, &rep.RootCauseType,
			&rep.Title, &rep.Conclusion, &rep.Confidence, &impactRaw, &rep.MitigationAction,
			&rep.Status, &rep.DurationMs, &rep.UserRating, &rep.UserFeedback, &rep.RatedAt, &rep.CreatedAt, &rep.CompletedAt,
		); err != nil {
			slog.Warn("scan rca_report failed in ListReportsByIncident", "error", err)
			continue
		}
		if len(impactRaw) > 0 {
			_ = json.Unmarshal(impactRaw, &rep.ImpactScope)
		}
		list = append(list, &rep)
	}
	return list, nil
}

// GetStats 汇总全网历史 RCA 诊断成效指标与高频根因分类
func (r *PGRCARepository) GetStats(ctx context.Context) (*RCAStats, error) {
	if r.pool == nil {
		return nil, errors.New("pg pool is nil")
	}

	stats := &RCAStats{
		RootCauseDistribution: make([]RootCauseDistributionItem, 0),
	}

	// 1. 宏观指标统计
	querySummary := `
		SELECT 
			COUNT(*),
			COUNT(DISTINCT incident_id),
			(SELECT COUNT(*) FROM incidents),
			COALESCE(AVG(duration_ms), 0)::BIGINT,
			COALESCE(AVG(CASE WHEN user_rating > 0 THEN user_rating ELSE NULL END), 0)::FLOAT8
		FROM rca_reports`

	var totalReports, analyzedIncidents, totalIncidents int
	var avgDuration int64
	var avgRating float64

	if err := r.pool.QueryRow(ctx, querySummary).Scan(
		&totalReports,
		&analyzedIncidents,
		&totalIncidents,
		&avgDuration,
		&avgRating,
	); err != nil {
		return nil, fmt.Errorf("query rca stats summary: %w", err)
	}

	stats.TotalReports = totalReports
	stats.AnalyzedIncidents = analyzedIncidents
	stats.TotalIncidents = totalIncidents
	if totalIncidents > 0 {
		stats.CoverageRate = float64(analyzedIncidents) * 100.0 / float64(totalIncidents)
		if stats.CoverageRate > 100.0 {
			stats.CoverageRate = 100.0
		}
	} else if analyzedIncidents > 0 {
		stats.CoverageRate = 100.0
	}
	stats.AvgDurationMs = avgDuration
	stats.AvgRating = avgRating

	// 2. 根因类别分布统计 TOP 5
	queryDist := `
		SELECT COALESCE(root_cause_type, '未知异常'), COUNT(*)
		FROM rca_reports
		WHERE root_cause_type IS NOT NULL AND root_cause_type != ''
		GROUP BY root_cause_type
		ORDER BY COUNT(*) DESC
		LIMIT 5`

	rows, err := r.pool.Query(ctx, queryDist)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var item RootCauseDistributionItem
			if err := rows.Scan(&item.Type, &item.Count); err == nil {
				stats.RootCauseDistribution = append(stats.RootCauseDistribution, item)
			}
		}
	}

	return stats, nil
}

// ==================== 内存 Fallback 实现 (用于单测或无 PG 环境) ====================

// MemRCARepository 内存实现的 RCARepository
type MemRCARepository struct {
	mu      sync.RWMutex
	reports map[int64]*RCAReportRecord
	steps   map[int64][]*RCAStepRecord
	nextID  int64
}

// NewMemRCARepository 创建 MemRCARepository
func NewMemRCARepository() *MemRCARepository {
	return &MemRCARepository{
		reports: make(map[int64]*RCAReportRecord),
		steps:   make(map[int64][]*RCAStepRecord),
		nextID:  1,
	}
}

func (m *MemRCARepository) CreateReport(_ context.Context, report *RCAReportRecord) (*RCAReportRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	report.ID = m.nextID
	m.nextID++
	if report.CreatedAt.IsZero() {
		report.CreatedAt = time.Now()
	}
	cp := *report
	m.reports[report.ID] = &cp
	return report, nil
}

func (m *MemRCARepository) UpdateReport(_ context.Context, report *RCAReportRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.reports[report.ID]; !ok {
		return ErrRCAReportNotFound
	}
	cp := *report
	m.reports[report.ID] = &cp
	return nil
}

func (m *MemRCARepository) SaveReportFeedback(_ context.Context, reportID int64, rating int, feedback string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.reports[reportID]
	if !ok {
		return ErrRCAReportNotFound
	}
	now := time.Now()
	r.UserRating = rating
	r.UserFeedback = feedback
	r.RatedAt = &now
	return nil
}

func (m *MemRCARepository) SaveStep(_ context.Context, step *RCAStepRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	step.ID = m.nextID
	m.nextID++
	if step.CreatedAt.IsZero() {
		step.CreatedAt = time.Now()
	}
	cp := *step
	m.steps[step.ReportID] = append(m.steps[step.ReportID], &cp)
	return nil
}

func (m *MemRCARepository) GetReportByID(_ context.Context, reportID int64) (*RCAReportRecord, []*RCAStepRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	r, ok := m.reports[reportID]
	if !ok {
		return nil, nil, ErrRCAReportNotFound
	}
	// 过滤掉 running 态的残留步骤
	var steps []*RCAStepRecord
	for _, s := range m.steps[reportID] {
		if s.Status != "running" {
			steps = append(steps, s)
		}
	}
	return r, steps, nil
}

func (m *MemRCARepository) GetLatestReport(_ context.Context, incidentID string) (*RCAReportRecord, []*RCAStepRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var latest *RCAReportRecord
	for _, r := range m.reports {
		if r.IncidentID == incidentID {
			if latest == nil || r.CreatedAt.After(latest.CreatedAt) {
				latest = r
			}
		}
	}
	if latest == nil {
		return nil, nil, nil
	}
	// 过滤掉 running 态的残留步骤
	var steps []*RCAStepRecord
	for _, s := range m.steps[latest.ID] {
		if s.Status != "running" {
			steps = append(steps, s)
		}
	}
	return latest, steps, nil
}

func (m *MemRCARepository) GetLatestCompletedReport(_ context.Context, incidentID string) (*RCAReportRecord, []*RCAStepRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var latest *RCAReportRecord
	for _, r := range m.reports {
		if r.IncidentID == incidentID && r.Status == "completed" {
			if latest == nil || r.CreatedAt.After(latest.CreatedAt) {
				latest = r
			}
		}
	}
	if latest == nil {
		return nil, nil, nil
	}
	// 过滤掉 running 态的残留步骤
	var steps []*RCAStepRecord
	for _, s := range m.steps[latest.ID] {
		if s.Status != "running" {
			steps = append(steps, s)
		}
	}
	return latest, steps, nil
}

func (m *MemRCARepository) ListReportsByIncident(_ context.Context, incidentID string) ([]*RCAReportRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*RCAReportRecord
	for _, r := range m.reports {
		if r.IncidentID == incidentID {
			list = append(list, r)
		}
	}
	return list, nil
}

func (m *MemRCARepository) GetStats(_ context.Context) (*RCAStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	stats := &RCAStats{
		TotalReports:          len(m.reports),
		RootCauseDistribution: make([]RootCauseDistributionItem, 0),
	}

	if len(m.reports) == 0 {
		return stats, nil
	}

	incSet := make(map[string]struct{})
	var totalDuration int64
	var totalConf int
	var totalRating int
	var ratedCount int
	typeCount := make(map[string]int)

	for _, rep := range m.reports {
		incSet[rep.IncidentID] = struct{}{}
		totalDuration += rep.DurationMs
		totalConf += rep.Confidence
		if rep.UserRating > 0 {
			totalRating += rep.UserRating
			ratedCount++
		}
		rcType := rep.RootCauseType
		if rcType == "" {
			rcType = "网络协议/链路异常"
		}
		typeCount[rcType]++
	}

	stats.AnalyzedIncidents = len(incSet)
	stats.TotalIncidents = len(incSet)
	if len(incSet) > 0 {
		stats.CoverageRate = 100.0
	}
	stats.AvgDurationMs = totalDuration / int64(len(m.reports))
	if ratedCount > 0 {
		stats.AvgRating = float64(totalRating) / float64(ratedCount)
	}

	for k, v := range typeCount {
		stats.RootCauseDistribution = append(stats.RootCauseDistribution, RootCauseDistributionItem{
			Type:  k,
			Count: v,
		})
	}

	return stats, nil
}

