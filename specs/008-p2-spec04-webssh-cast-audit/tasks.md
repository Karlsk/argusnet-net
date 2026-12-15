# Tasks: WebSSH 终端与录像审计 — 独立直连双工代理、一次性 Ticket 鉴权、.cast 录像回放与抽屉组件

**Input**: Design documents from `/specs/008-p2-spec04-webssh-cast-audit/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/webssh-contract.md](./contracts/webssh-contract.md)  
**Source PR Spec**: [P2_spec_04_webssh_terminal_and_cast_audit.md](../../changelog/v5/spec/v1/P2_spec_04_webssh_terminal_and_cast_audit.md) (`V1-1D`)

**Tests**: 后端严格遵循 TDD（红→绿→重构），前端通过 `npm run lint` (`oxlint`) + `npm run build` (`tsc -b && vite build`) 全量静态类型与打包门禁校验。

---

## Phase 1: Backend Core — TicketStore、CastRecorder 与独立直连 InteractiveDialer (Priority: P1) 🎯 MVP

**Goal**: 实现 30s 一次性防重放票据管理器、Asciinema v2 `.cast` 按日录像器（含 50MB 止写与 90 天清理）及物理隔离于 AI 池的交互式 PTY SSH 拨号器。

**Independent Test**: `go test -race -cover ./internal/bastion/...`

- [X] T001 [P] [US1] 编写 `internal/bastion/ticket_store_test.go` 与 `internal/bastion/cast_recorder_test.go`（TDD RED，对应原 Spec T1）：
  - `TicketStore`：32 字节随机 Hex 唯一性、首次 `Consume` 成功、二次重放返回 `false`、跨设备 `deviceUID` 返回 `false`、超 30s 过期失效、并发 `-race` 消费仅 1 协程成功；
  - `CastRecorder`：按 `<baseDir>/YYYY/MM/DD/<session_id>.cast` 落盘、首行合法 JSON `version:2` Header、输出帧时间戳单调递增、超出 `maxBytes` 安全止写不报错且保持文件合法、`CleanupExpiredCasts` 精确清理超期目录并保留期内文件。
- [X] T002 [US1] 实现 `internal/bastion/ticket_store.go`、`internal/bastion/cast_recorder.go` 与 `internal/bastion/webssh_dialer.go`（`InteractiveShell` / `InteractiveDialer` / `NewDefaultInteractiveDialer`，完全独立于 `sshPool`），使 T001 转绿。

---

## Phase 2: Backend HTTP / WS — 错误码、Auth 放行、WebSSH 双工代理与 `.cast` 防穿越下载 (Priority: P1) 🎯 MVP

**Goal**: 引入 `gorilla/websocket`（BSD-2），实现一次性票据签发、独立直连 WebSSH 双工代理（单设备并发上限 3、15 分钟空闲断连、密码行屏蔽、`skip_global_cb`）与 `.cast` 防路径穿越下载。

**Independent Test**: `go test -race -cover ./internal/api/response/... ./internal/api/middleware/... ./internal/api/handlers/...`

- [X] T003 [P] [US2] 引入 `github.com/gorilla/websocket v1.5.3`（BSD-2）至 `go.mod`/`go.sum`，更新 `internal/api/response/response.go` 补充 `401061`（`CodeBastionTicketInvalid`）、`429062`（`CodeBastionWebSSHLimitExceeded`）、`403063`（`CodeBastionCastPathForbidden`）、`404063`（`CodeBastionCastNotFound`）。
- [X] T004 [US2] 修改 `internal/api/middleware/auth.go` 严格按 `c.Request.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/webssh/")` 放行 WS 升级请求，并在 `internal/api/middleware/middleware_test.go` 补充测试验证 `GET /api/v1/webssh/R1` 放行而 `POST /api/v1/webssh/tickets` 无 Token 仍严格返回 401（对应原 Spec T2）。
- [X] T005 [US2] 编写 `internal/api/handlers/webssh_test.go`（TDD RED，对应原 Spec T3）：
  - `POST /api/v1/webssh/tickets` 签发 64 位 Hex 票据与 `expires_in_sec: 30`；
  - `GET /api/v1/webssh/:device_uid` 无效/过期/重放/跨设备 Ticket 返回 HTTP 401 + `401061`；
  - 单设备第 4 个并发 WebSSH 返回 HTTP 429 + `429062`；
  - 与 `bastion.Gateway.ExecReadonlyCLI` 并发互不阻塞（验证物理隔离）；
  - 真实 WS 双工代理（`input`/`resize` + 密码提示行屏蔽 + 断连后更新 `ssh_exec_audits` 为 `SUCCESS` 与 `cast_file_path` 落盘 + 独立 SSH 连接 `Close()` 释放）；
  - 建连失败 5xx 设置 `skip_global_cb=true`；
  - `GET /api/v1/bastion/audits/:id/cast` 正常流式返回 `text/plain`、恶意路径 `../../etc/passwd` 返回 HTTP 403 + `403063`、文件缺失返回 HTTP 404 + `404063`。
- [X] T006 [US2] 实现 `internal/api/handlers/webssh.go`（含 Swaggo 注解）、更新 `internal/api/server.go` 路由注册与 `cmd/server/main.go`（初始化 `TicketStore`、每日清理协程与 `HandlerDeps` 注入），使 T005 转绿。

---

## Phase 3: Frontend — 依赖安装、Vite WS 代理、可复用终端抽屉与 `/bastion` 审计回放页 (Priority: P2)

**Goal**: 完整交付前端 WebSSH 抽屉组件、`/bastion` 堡垒机凭据与审计录像回放页，并在拓扑图设备详情与侧边栏挂载入口。

**Independent Test**: `cd web && npm run lint && npm run build`

- [X] T007 [US3] 在 `web/` 安装 `@xterm/xterm`、`@xterm/addon-fit`、`asciinema-player`（核验 MIT / Apache-2.0 协议，零 GPL/AGPL）并更新 `web/vite.config.ts` 为 `/api` 代理开启 `ws: true`（对应原 Spec §2 #5）。
- [X] T008 [US3] 新增 `web/src/api/bastion.ts`（凭据 CRUD、设备扩展属性、WebSSH Ticket 签发、审计分页查询与带 `Authorization` Header 的 `fetchAuditCast`）与 `web/src/components/Bastion/WebSSHTerminalDrawer.tsx`（严格遵循 `WebSSHTerminalDrawerProps`，先换 ticket 再建 WS、`@xterm/xterm` + `@xterm/addon-fit` 自适应、`presetCli` 顶部“一键粘贴至终端”按钮、断开与重连控制）（对应原 Spec T4）。
- [X] T009 [US3] 新增 `web/src/pages/BastionAudit.tsx`（Tab 1 凭据管理 CRUD + Tab 2 命令审计检索与 `asciinema-player` Blob URL 录像回放弹窗，关闭/卸载自动 `URL.revokeObjectURL`），并在 `web/src/App.tsx` 注册 `/bastion`、`web/src/components/Layout/AppLayout.tsx` 增加侧边栏菜单、`web/src/pages/Topology.tsx` 设备详情抽屉挂载“打开终端”按钮与 `<WebSSHTerminalDrawer />`（对应原 Spec T4 & T5）。

---

## Phase 4: Docs Sync & Full Acceptance Gates (Priority: P2)

- [X] T010 [P] 同步文档（对应原 Spec §7）：
  - 更新 `AGENTS.md` & `CLAUDE.md`（逐字节一致）：记录前端 `/bastion` 页面与 `<WebSSHTerminalDrawer />`、WebSSH 一次性 30s Ticket 鉴权流程及与 AI 连接池物理隔离说明；
  - 更新 `changelog/v5/spec/README.md`：`V1-1D`（篇号 04）状态由 `[ ]` 更新为 `[x]`。
- [X] T011 运行全量验收门禁（对应原 Spec §9）：
  - 后端：`gofmt -l .`、`go vet`、`go build`、`go test -race -cover`、`golangci-lint run --new-from-rev=main --timeout=5m`、零业务 Cypher `grep`、`diff -q AGENTS.md CLAUDE.md`；
  - 前端：`cd web && npm run lint && npm run build`；
  - 核查 Go & npm 新增依赖许可证（零 GPL/AGPL）；
  - 输出 Spec 级验收报告及“代码按模块拆分、文档独立提交”的 commit 计划。

---

## Dependencies & Execution Order

- **Phase 1 (T001 → T002)** → **Phase 2 (T003, T004, T005 → T006)** → **Phase 3 (T007 → T008 → T009)** → **Phase 4 (T010 → T011)**
- 后端 Phase 1 & Phase 2 严格 TDD 先测后写；前端 Phase 3 完成后验证 `npm run lint && npm run build`。
