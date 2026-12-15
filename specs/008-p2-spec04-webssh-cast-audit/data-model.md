# Data Model: WebSSH 票据与 Asciinema v2 `.cast` 录像 (`P2_spec_04`)

## 1. 数据库表（复用，无新增迁移）

本篇完全复用 `000023_ssh_exec_audits` 表：
- 建连时：`CreateAudit` 插入 `actor_type = 'HUMAN_WEBSSH'`、`actor_id = payload.Username`、`device_uid = normUID`、`hostname`、`mgmt_ip`、`command_text = 'webssh session started'`、`exec_status = 'RUNNING'`、`cast_file_path = recorder.RelPath()`。
- 断连时（`defer`）：`UpdateAudit(ctx, auditID, "SUCCESS", costMs, cmdSummary, recorder.RelPath())`。

## 2. 内存票据载荷 (`internal/bastion/ticket_store.go`)

```go
type TicketPayload struct {
	Username  string
	Name      string
	Role      string
	DeviceUID string
	TraceID   string
	ExpiresAt time.Time
}
```

## 3. Asciinema v2 文件格式 (`internal/bastion/cast_recorder.go`)

```json
{"version":2,"width":120,"height":36,"timestamp":1765785600,"title":"NJ-PE-01 (alice)"}
[0.012451,"o","<NJ-PE-01>"]
[1.230100,"o","display version\r\nVRP v8\r\n<NJ-PE-01>"]
```

## 4. WebSocket 控制帧协议 (`internal/api/handlers/webssh.go`)

```go
type wsControlFrame struct {
	Type string `json:"type"` // "input" | "resize"
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}
```
