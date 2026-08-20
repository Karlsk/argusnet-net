-- V5: RCA 根因排查报告与链路思考过程持久化
-- 包含: rca_reports (RCA 诊断会话主表), rca_steps (思考节点与 SOP 执行明细表)

CREATE TABLE IF NOT EXISTS rca_reports (
    id                BIGSERIAL PRIMARY KEY,
    incident_id       VARCHAR(64) NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    task_id           VARCHAR(128),
    workflow_id       VARCHAR(64) NOT NULL DEFAULT 'nightgate_analysis',
    root_cause_uri    VARCHAR(256),
    root_cause_type   VARCHAR(64),
    title             TEXT,
    conclusion        TEXT,
    confidence        INTEGER NOT NULL DEFAULT 0,
    impact_scope      JSONB NOT NULL DEFAULT '[]',
    mitigation_action TEXT,
    status            VARCHAR(32) NOT NULL DEFAULT 'running',
    duration_ms       BIGINT NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at      TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_rca_reports_incident_id ON rca_reports(incident_id);
CREATE INDEX IF NOT EXISTS idx_rca_reports_task_id ON rca_reports(task_id);
CREATE INDEX IF NOT EXISTS idx_rca_reports_created_at ON rca_reports(created_at DESC);

CREATE TABLE IF NOT EXISTS rca_steps (
    id            BIGSERIAL PRIMARY KEY,
    report_id     BIGINT NOT NULL REFERENCES rca_reports(id) ON DELETE CASCADE,
    incident_id   VARCHAR(64) NOT NULL,
    step_index    INTEGER NOT NULL DEFAULT 1,
    node_id       VARCHAR(128) NOT NULL,
    node_name     VARCHAR(128) NOT NULL,
    node_type     VARCHAR(64) NOT NULL DEFAULT 'general',
    exec_type     VARCHAR(64) NOT NULL DEFAULT 'local',
    mcp_tool      VARCHAR(128),
    llm_model     VARCHAR(64),
    status        VARCHAR(32) NOT NULL DEFAULT 'success',
    summary       TEXT,
    details       JSONB NOT NULL DEFAULT '{}',
    logs          JSONB NOT NULL DEFAULT '[]',
    elapsed_ms    BIGINT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_rca_steps_report_id ON rca_steps(report_id);
CREATE INDEX IF NOT EXISTS idx_rca_steps_incident_id ON rca_steps(incident_id);
