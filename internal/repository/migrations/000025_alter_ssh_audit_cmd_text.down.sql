-- 000025_alter_ssh_audit_cmd_text.down.sql
-- 回退是有损的：超过旧列宽 VARCHAR(1024) 的命令摘要先按字符截到前 1024 个字符。

UPDATE ssh_exec_audits SET command_text = left(command_text, 1024) WHERE length(command_text) > 1024;
ALTER TABLE ssh_exec_audits ALTER COLUMN command_text TYPE VARCHAR(1024);
