# Frozen Contract: Bastion Readonly CLI Gateway & MCP Tool (`P2_spec_02`, PR `V1-1B`)

## 1. Exported Go Interfaces & Functions (`internal/bastion`)

```go
func ValidateHuaweiReadonlyCommand(rawCmd string) (cleanCmd string, isProbeCmd bool, err error)
func CleanAndTruncateOutput(raw, command string, maxBytes int) (cleaned string, totalLines int, truncated bool)

type DeviceLocator interface {
	ResolveDevice(ctx context.Context, deviceUID string) (hostname, mgmtIP string, err error)
}

type OutputParser interface {
	Parse(command string, cleanedOutput string) (structured map[string]any, complete bool)
}

type SSHShell interface {
	Exec(ctx context.Context, cmd string, maxBytes int) (rawOutput string, dirty bool, err error)
	Close() error
}

type SSHDialer interface {
	Dial(ctx context.Context, target DialTarget) (SSHShell, error)
}

func NewGraphDeviceLocator(gdb graph.GraphDB) DeviceLocator
func NewDefaultSSHDialer() SSHDialer
func NewGateway(repo repository.BastionRepository, locator DeviceLocator, cfg config.BastionConfig, dialer SSHDialer, parser OutputParser) *Gateway
func (g *Gateway) ExecReadonlyCLI(ctx context.Context, req ExecRequest) (*ExecResponse, error)
func (g *Gateway) Close() error
```

## 2. Repository Audit Extension (`internal/repository`)

```go
CreateAudit(ctx context.Context, audit *SSHExecAudit) (int64, error)
UpdateAudit(ctx context.Context, id int64, status string, costMs int, cmdText, castPath string) error
GetAuditByID(ctx context.Context, id int64) (*SSHExecAudit, error)
ListAudits(ctx context.Context, filter AuditFilter) ([]SSHExecAudit, int, error)
```

## 3. Error Codes (`internal/api/response/response.go`, `MM=06`)

| Code | 常量名 | HTTP | 语义 | 特殊处理 |
|---|---|---|---|---|
| `400061` | `CodeBastionCommandBlocked` | `400` | 非白名单/注入/禁用关键字/大表无过滤/超大发包 | 写 `BLOCKED_WHITELIST` 审计 |
| `400062` | `CodeBastionCredentialInUse` | `400` | （spec_01 已有）凭据被引用未强制删除 | — |
| `403062` | `CodeBastionPrivilegeDenied` | `403` | 非 `READ_ONLY` 凭据且 `enforce_readonly_cred=true` | 写 `ERROR` 审计 |
| `404061` | `CodeBastionCredentialNotFound` | `404` | （spec_01 已有）未绑定有效 SSH 凭据 | 写 `ERROR` 审计 |
| `404062` | `CodeBastionDeviceOrIPNotFound` | `404` | 设备不存在或无可用 `management_ip` | 写 `ERROR` 审计 |
| `429061` | `CodeBastionDeviceBusy` | `429` | 单设备 `1+8` 队列已满或等待超 `15s` | 写 `DEVICE_BUSY`/`QUEUE_TIMEOUT` 审计 |
| `500061` | `CodeBastionSSHFailed` | `500` | SSH 连接失败或命令执行超时 | **必设 `c.Set("skip_global_cb", true)`** |

## 4. REST Routes & MCP Contracts

- `POST /api/v1/exec/readonly-cli` → `200` `response.OK(c, *bastion.ExecResponse)`
- `GET /api/v1/bastion/audits` → `200` `response.PageOK(c, items, total)`（支持 `trace_id`、`device_uid`、`actor_type`、`exec_status`、`limit`、`offset`）
- `NewNetworkTwinServer(analysisSvc, snapshotSvc, syncSvc, deviceSvc, opts ...MCPOption)`
  - `WithBastionGateway(gw bastionGateway) MCPOption`（仅非 nil 时注册 `run_huawei_readonly_cli`）
- `cmd/server/main.go`：`/mcp` 与 `/mcp/*path` 统一挂载 `middleware.Auth(cfg.Auth)`。
- `GET /api/v1/mcp/tools`：包含 `evaluate_blast_radius` 与 `run_huawei_readonly_cli`（共 9 个工具），`Protocol = "Streamable HTTP / JSON-RPC 2.0"`。
