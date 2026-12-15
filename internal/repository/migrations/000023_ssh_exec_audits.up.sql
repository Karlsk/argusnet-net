-- 000023: Bastion 受控 SSH 执行与 WebSSH 会话统一审计表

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
