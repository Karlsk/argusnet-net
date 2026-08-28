-- V10: RCA 诊断报告运维专家评分 (1~5星) 与反馈闭环字段扩展
ALTER TABLE rca_reports 
    ADD COLUMN IF NOT EXISTS user_rating INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS user_feedback TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS rated_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_rca_reports_user_rating ON rca_reports(user_rating);
