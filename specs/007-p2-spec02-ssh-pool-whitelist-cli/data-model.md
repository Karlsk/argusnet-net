# Data Model: SSH 执行审计表与领域模型 (`P2_spec_02`)

## 1. PostgreSQL 17 Schema (`000023_ssh_exec_audits.{up,down}.sql`)

```sql
CREATE TABLE IF NOT EXISTS ssh_exec_audits (
    id             BIGSERIAL PRIMARY KEY,
    trace_id       VARCHAR(64) NOT NULL DEFAULT '',
    actor_type     VARCHAR(16) NOT NULL,
    actor_id       VARCHAR(64) NOT NULL,
    device_uid     VARCHAR(128) NOT NULL,
    hostname       VARCHAR(128) NOT NULL DEFAULT '',
    mgmt_ip        VARCHAR(64) NOT NULL DEFAULT '',
    command_text   VARCHAR(1024) NOT NULL,
    exec_status    VARCHAR(32) NOT NULL,
    cost_ms        INT NOT NULL DEFAULT 0,
    raw_output     TEXT NOT NULL DEFAULT '',
    parsed_jsonb   JSONB DEFAULT NULL,
    cast_file_path VARCHAR(256) NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
);

CREATE INDEX IF NOT EXISTS idx_ssh_audit_trace ON ssh_exec_audits (trace_id);
CREATE INDEX IF NOT EXISTS idx_ssh_audit_dev_time ON ssh_exec_audits (device_uid, created_at DESC);
```

### Down Migration (`000023_ssh_exec_audits.down.sql`)

```sql
DROP INDEX IF EXISTS idx_ssh_audit_dev_time;
DROP INDEX IF EXISTS idx_ssh_audit_trace;
DROP TABLE IF EXISTS ssh_exec_audits;
```

## 2. Go 审计模型 (`internal/repository/bastion_audit_repo.go`)

```go
const MaxAuditRawOutputBytes = 64 * 1024 // 64KB 落库上限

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

type AuditFilter struct {
	TraceID    string
	DeviceUID  string
	ActorType  string
	ExecStatus string
	Limit      int
	Offset     int
}
```
