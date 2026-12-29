-- 000025_alter_ssh_audit_cmd_text.up.sql
-- 04c-1：ssh_exec_audits.command_text 由 VARCHAR(1024) 放宽为 TEXT。
-- VARCHAR → TEXT 二进制兼容，只改系统目录、不重写表；长度上限改由应用层
-- repository.MaxAuditCmdTextBytes（16KB）控制，与 raw_output 的做法一致。
-- 必须先执行本迁移，再发布放宽上限的应用版本。

ALTER TABLE ssh_exec_audits ALTER COLUMN command_text TYPE TEXT;
