# Feature Specification: WebSSH 终端与录像审计 — 独立直连双工代理、一次性 Ticket 鉴权、.cast 录像回放与抽屉组件

**Feature Branch**: `008-p2-spec04-webssh-cast-audit`  
**Created**: 2026-12-15  
**Status**: Draft  
**Source PR Spec**: [P2_spec_04_webssh_terminal_and_cast_audit.md](../../changelog/v5/spec/v1/P2_spec_04_webssh_terminal_and_cast_audit.md) (`V1-1D`)  
**Prerequisites**: `P2_spec_02` (`V1-1B`, `000023`, merged on `main`)

---

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 一次性 WebSSH 票据管理器与 Asciinema v2 `.cast` 录像治理 (Priority: P1)

作为安全运维与合规负责人，我希望浏览器打开 WebSSH 前先用标准 JWT 换取 30 秒有效、与目标 `device_uid` 绑定且原子一次性消费的随机 32 字节 Hex Ticket（绝不把长效 JWT 暴露在 URL Query 中），同时后端将整场终端交互按 Asciinema v2 格式按日落盘至 `<cast_dir>/YYYY/MM/DD/<session_id>.cast`，单文件硬限 `50MB`（超限止写不中断人工终端）并支持按 `cast_retention_days`（默认 90 天）清理过期录像。

**Why this priority**: 一次性票据是消除 WebSocket 鉴权盲区与防重放攻击的安全基座；Asciinema v2 录像器则是合规审计与事后回放的核心存储组件。

**Independent Test**: 运行 `go test -race -cover ./internal/bastion/...` 验证 `TicketStore` 原子单次消费、防重放、跨设备拒用、30s 过期失效，以及 `CastRecorder` 首行 v2 Header、单调递增时间戳、按日目录落盘、50MB 硬限安全止写与过期目录清理。

**Acceptance Scenarios**:

1. **Given** `TicketStore` 签发绑定 `device:NJ-PE-01`（自动归一 `NJ-PE-01`）的 64 位 Hex 随机票据，**When** 首次以 `Consume(ticket, "NJ-PE-01")` 核销，**Then** 返回对应 `*TicketPayload` 与 `true`；**When** 再次以同一票据调用 `Consume`，**Then** 返回 `(nil, false)`（防重放）；**When** 以不同设备 `NJ-PE-02` 或超 30s 后调用 `Consume`，**Then** 返回 `(nil, false)`。
2. **Given** `CastRecorder` 初始化 `cols=120, rows=36`，**When** 写入多帧终端输出 `[elapsedSec, "o", chunk]`，**Then** 文件落位于 `<baseDir>/YYYY/MM/DD/<session_id>.cast`，首行为合法 JSON `{"version":2,"width":120,"height":36,...}`，后续每行时间戳单调递增。
3. **Given** `CastRecorder` 设置 `maxBytes` 上限，**When** 持续写入超出上限的数据，**Then** 自动止写并记录告警，不返回中断错误且已写入内容保持合法 JSON 行格式。
4. **Given** `<baseDir>` 下存在早于 `retentionDays` 的旧日期目录与最近日期目录，**When** 执行 `CleanupExpiredCasts`，**Then** 仅删除过期 `.cast` 文件及空日期目录，保留未过期录像。

---

### User Story 2 - 独立直连 WebSSH 双工代理、单设备并发保护与 `.cast` 防穿越下载 (Priority: P1)

作为一线网络工程师，我希望通过 `POST /api/v1/webssh/tickets` 换票后建立 `GET /api/v1/webssh/:device_uid?ticket=...` WebSocket 全双工终端会话，按需独立直连目标路由器新建 `*ssh.Client` 与 PTY Shell（与 AI 只读池和 AI 串行队列 100% 物理隔离），支持 `{"type":"input","data":"..."}` 与 `{"type":"resize","cols":120,"rows":36}` 窗口自适应，实时拦截回车提取命令摘要（遇 `password:`/`passphrase:` 提示自动跳过防密码泄漏），15 分钟无键盘输入自动断开并收尾审计记录；同时支持通过 `GET /api/v1/bastion/audits/:id/cast` 严格防路径穿越地流式下载 `.cast` 录像。

**Why this priority**: 这是人类运维操作闭环与物理隔离保护 AI 排障稳定性的核心后端实现。

**Independent Test**: 使用 `httptest.Server` + `gorilla/websocket` Dialer + 本地 loopback Mock SSH Server 端到端测试 `webssh_test.go`，验证 `POST /tickets` JWT 鉴权、`GET /webssh/:device_uid` 无效 Ticket 返回 `401061`、第 4 个并发会话返回 `429062`、与 AI `ExecReadonlyCLI` 并发互不阻塞、断连后 `ssh_exec_audits` 更新 `exec_status='SUCCESS'` 与 `cast_file_path`、以及恶意路径 `../../etc/passwd` 返回 HTTP 403 + `403063`。

**Acceptance Scenarios**:

1. **Given** `middleware.Auth` 启用，**When** 未携带有效 Token 调用 `POST /api/v1/webssh/tickets`，**Then** 返回 HTTP 401；**When** `GET /api/v1/webssh/NJ-PE-01?ticket=invalid` 请求升级，**Then** 放行至 Handler 核销票据并返回 HTTP 401 + `401061`（`CodeBastionTicketInvalid`）。
2. **Given** `webssh_max_per_device = 3`，**When** 同一设备已建立 3 个活跃 WebSSH 会话，再发起第 4 个会话，**Then** 立即返回 HTTP 429 + `429062`（`CodeBastionWebSSHLimitExceeded`）；同时并发调用 `POST /api/v1/exec/readonly-cli` 不受任何阻塞。
3. **Given** WebSSH 建连前目标路由器 SSH 不可达，**When** 升级前返回 5xx 错误，**Then** 必须调用 `c.Set("skip_global_cb", true)`，避免触发全局熔断器导致全站 503。
4. **Given** 会话正常建立与断开，**When** 查询 `ssh_exec_audits`，**Then** 建连时即写入 `actor_type='HUMAN_WEBSSH'`、`exec_status='RUNNING'`，断开后更新为 `exec_status='SUCCESS'`、记录 `cost_ms`、`command_text`（已跳过密码行）与相对路径 `cast_file_path`。
5. **Given** 审计记录中 `cast_file_path` 被篡改为 `../../etc/passwd` 或指向基础目录外路径，**When** 调用 `GET /api/v1/bastion/audits/:id/cast`，**Then** 返回 HTTP 403 + `403063`（`CodeBastionCastPathForbidden`）；文件不存在返回 HTTP 404 + `404063`（`CodeBastionCastNotFound`）。

---

### User Story 3 - 前端可复用 `<WebSSHTerminalDrawer />` 抽屉组件与 `/bastion` 审计回放页面 (Priority: P2)

作为使用 Web 管理台的网络运维人员，我希望在拓扑图设备详情面板点击“打开终端”直接唤起可复用的 `<WebSSHTerminalDrawer />`（基于 `@xterm/xterm` + `@xterm/addon-fit`，自动换取一次性 Ticket 建连，支持传入 `presetCli` 时展示“一键粘贴至终端”快捷按钮与自适应 resize），并能通过侧边栏进入 `/bastion` 堡垒机管理页（含“凭据管理”Tab 与“命令审计 & 录像回放”Tab，使用带 `Authorization` Header 的 `fetch` 拉取 `.cast` 构造 Blob URL 交给 `asciinema-player` 回放并卸载回收）。

**Why this priority**: 交付完整的前后端可用体验，同时为 P4 `CortexOps` 作战室沉淀可复用抽屉组件。

**Independent Test**: 执行 `cd web && npm run lint && npm run build` 零错误通过，并核查 `WebSSHTerminalDrawer`、`BastionAudit`、`bastion.ts`、`App.tsx`、`AppLayout.tsx`、`Topology.tsx` 与 `vite.config.ts` (`ws: true`) 全部契约。

**Acceptance Scenarios**:

1. **Given** `web/vite.config.ts`，**When** 开发模式通过 `/api/v1/webssh/...` 建立 WebSocket，**Then** `/api` 代理配置含 `ws: true` 正常升级转发。
2. **Given** `<WebSSHTerminalDrawer deviceUid="..." hostname="..." open presetCli="display bfd session all" onClose={...} />`，**When** 抽屉打开，**Then** 自动调用 `POST /api/v1/webssh/tickets` 获取 Ticket 并以 `ws(s)://.../api/v1/webssh/:uid?ticket=...&cols=...&rows=...` 建连，顶部工具栏渲染“一键粘贴至终端”按钮。
3. **Given** `/bastion` 路由页面，**When** 点击某条含 `cast_file_path` 的审计记录“回放录像”，**Then** 通过带 `Authorization: Bearer <token>` 的 `fetch` 获取 `.cast` 内容、构造 `Blob URL` 挂载 `asciinema-player` 播放，并在弹窗关闭或组件卸载时调用 `URL.revokeObjectURL`。

---

### Edge Cases

- `middleware.Auth` 白名单精准匹配：仅放行 `c.Request.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/webssh/")`；**严禁**放行 `POST /api/v1/webssh/tickets`！
- `websocket.Upgrader.CheckOrigin`：同源放行（`Origin == ""` 或 `origin.Host == r.Host`），兼容常见本地开发反代来源（如 `localhost` / `127.0.0.1`），防止任意跨站劫持同时不阻断 Vite 开发代理。
- `cols` / `rows` 参数越界保护：默认 `cols=120, rows=36`，钳制到合理范围 `20..500` × `10..200`，避免恶意超大 PTY 尺寸。
- 密码行屏蔽：检测终端最近输出尾行是否含 `password:` / `passphrase:` / `enter password`（大小写不敏感），处于密码输入态时客户端敲入回车不将字符写入 `command_text` 摘要。
- 会话空闲断连：默认 `15` 分钟无键盘输入自动关闭 SSH 与 WS 连接并安全收尾 `.cast` 文件及审计更新。
- 客户端突然断网 / SSH 主动退出：双向读写任意一端退出时立即取消另一端，确保 `ssh.Session`、`ssh.Client`、`websocket.Conn`、`CastRecorder`、单设备并发计数器与审计 `UpdateAudit` 在 `defer` 中 100% 释放不泄漏。
- 路径穿越防护：校验相对路径不能为绝对路径或含 `..`，将 `filepath.Clean(filepath.Join(absBaseDir, relPath))` 与 `absBaseDir + string(os.PathSeparator)` 前缀比对，同时 `filepath.EvalSymlinks`（当文件存在时）二次防符号链接逃逸！

---

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001（一次性 Ticket 管理器）**: MUST 新增 `internal/bastion/ticket_store.go`，提供 `NewTicketStore(ttl time.Duration)`、`Issue(claims *auth.CustomClaims, deviceUID string) string`（32 字节随机 Hex）、`Consume(ticket, deviceUID string) (*TicketPayload, bool)`（原子单次消费、TTL 校验、归一化 `deviceUID` 绑定校验）及后台过期清理与 `Close()`。
- **FR-002（Asciinema v2 `.cast` 录像器）**: MUST 新增 `internal/bastion/cast_recorder.go`，提供 `NewCastRecorder(baseDir, sessionID string, cols, rows int, title string, maxBytes int64)`、线程安全 `WriteOutput(chunk string)`（写入 `[elapsedSec, "o", chunk]`，超 `maxBytes` 默认 50MB 安全止写并打告警）、`RelPath() string`、`Close() error` 及过期录像清理 `CleanupExpiredCasts(baseDir string, retentionDays int)`。
- **FR-003（错误码 `MM=06` 补齐）**: MUST 在 `internal/api/response/response.go` 新增 `CodeBastionTicketInvalid (401061)`、`CodeBastionWebSSHLimitExceeded (429062)`、`CodeBastionCastPathForbidden (403063)`、`CodeBastionCastNotFound (404063)`。
- **FR-004（`middleware.Auth` 精准放行）**: MUST 修改 `internal/api/middleware/auth.go`，仅对 `c.Request.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/webssh/")` 放行，保证 `POST /api/v1/webssh/tickets` 与 `GET /api/v1/bastion/audits/:id/cast` 均严格走 JWT/API Key 鉴权。
- **FR-005（WebSSH 独立直连与 `.cast` 下载 Handler）**: MUST 引入 `github.com/gorilla/websocket`（BSD-2），新增 `internal/api/handlers/webssh.go` 实现：
  - `POST /api/v1/webssh/tickets`（签发 30s 票据）
  - `GET /api/v1/webssh/:device_uid`（一次性核销 Ticket → 单设备并发上限检查 `webssh_max_per_device` 默认 3 → 独立直连 `*ssh.Client` + PTY Shell，物理隔离于 AI 池 → 建连写 `RUNNING` 审计 → 全双工 `input`/`resize` + `.cast` 录像 + 命令提取脱敏 + 15 分钟空闲断连 → `defer` 释放连接、更新 `SUCCESS` 审计与 `cast_file_path`；建连失败 5xx 前必设 `skip_global_cb=true`）
  - `GET /api/v1/bastion/audits/:id/cast`（路径穿越防护 `403063`、文件缺失 `404063`、流式返回 `text/plain`）
  - 全部端点带 Swaggo 注解，并在 `internal/api/server.go` 与 `cmd/server/main.go` 完成路由与后台清理任务装配。
- **FR-006（前端 WebSSH 抽屉、API、审计回放页与导航接入）**: MUST 安装 `@xterm/xterm`、`@xterm/addon-fit`、`asciinema-player`（均为 MIT/Apache-2.0，零 GPL/AGPL），配置 `web/vite.config.ts` `/api` 代理 `ws: true`，新增 `web/src/api/bastion.ts`、`web/src/components/Bastion/WebSSHTerminalDrawer.tsx`、`web/src/pages/BastionAudit.tsx`，并在 `web/src/App.tsx` 注册 `/bastion`、`web/src/components/Layout/AppLayout.tsx` 增加侧边栏菜单、`web/src/pages/Topology.tsx` 设备详情抽屉挂载“打开终端”入口。
- **FR-007（文档与看板同步）**: MUST 同步更新 `AGENTS.md` 与 `CLAUDE.md`（逐字节一致）记录前端 `/bastion` 页面、WebSSH 一次性票据流程及与 AI 连接池隔离说明，并在 `changelog/v5/spec/README.md` 将 `V1-1D` 勾选 `[x]`。

### Key Entities *(include if feature involves data)*

- **`TicketPayload` (`internal/bastion/ticket_store.go`)**: `Username`, `Name`, `Role`, `DeviceUID`, `TraceID`, `ExpiresAt`。
- **`CastRecorder` (`internal/bastion/cast_recorder.go`)**: Asciinema v2 Header + JSON 事件行流写入器（`<cast_dir>/YYYY/MM/DD/<session_id>.cast`）。
- **复用 `SSHExecAudit`（`000023` `ssh_exec_audits`）**: 无新增表。

---

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 全仓 Go 包（含构建 `web/dist` 并视情况检验后端包）通过 `go vet`、`go build`、`go test -race`。
- **SC-002**: `cd web && npm run lint && npm run build` 零错误通过。
- **SC-003**: `internal/bastion` 与 `internal/api/handlers/webssh.go` 单测完整覆盖一次性 Ticket、50MB `.cast` 上限、无效 Ticket `401061`、第 4 并发 `429062`、路径穿越 `403063`、独立连接释放与与 AI `ExecReadonlyCLI` 并发互不阻塞。
- **SC-004**: `golangci-lint run --new-from-rev=main --timeout=5m` 零新增告警；`gofmt -l .` 为空；`diff -q AGENTS.md CLAUDE.md` 无差异；所有新增 Go/npm 依赖均为 MIT/BSD/Apache-2.0（零 GPL/AGPL）。
