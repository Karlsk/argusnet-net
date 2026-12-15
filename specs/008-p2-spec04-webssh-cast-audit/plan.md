# Implementation Plan: WebSSH 终端与录像审计 — 独立直连双工代理、一次性 Ticket 鉴权、.cast 录像回放与抽屉组件

**Branch**: `008-p2-spec04-webssh-cast-audit` | **Date**: 2026-12-15 | **Spec**: [spec.md](./spec.md)  
**Source PR Spec**: [P2_spec_04_webssh_terminal_and_cast_audit.md](../../changelog/v5/spec/v1/P2_spec_04_webssh_terminal_and_cast_audit.md) (`V1-1D`)

## Summary

实现前后端完整闭环的人类运维 WebSSH 终端与 Asciinema v2 `.cast` 录像回放：后端新增一次性 30s 票据管理器 `TicketStore`、按日落盘 50MB 硬限 + 90 天清理的 `CastRecorder`、基于 `gorilla/websocket`（BSD-2）与 `golang.org/x/crypto/ssh`（BSD-3）的独立直连双工代理 `WebSSHHandler`（与 AI 只读池 100% 物理隔离、单设备并发上限 3、15 分钟空闲断连、密码行屏蔽、路径穿越防护）以及精准的 `middleware.Auth` GET 放行规则；前端安装 `@xterm/xterm`、`@xterm/addon-fit`、`asciinema-player`（MIT/Apache-2.0），配置 Vite `ws: true`，实现可复用 `<WebSSHTerminalDrawer />`、`/bastion` 堡垒机管理与录像回放页面，并在拓扑图设备详情抽屉与侧边栏导航接入入口。

## Technical Context

- **Backend**: Go 1.26.1 + `github.com/gorilla/websocket v1.5.3`（BSD-2）+ `golang.org/x/crypto/ssh`（BSD-3）
- **Frontend**: React 19 + TypeScript 6 + Vite 8 + Ant Design 6 + `@xterm/xterm` (MIT) + `@xterm/addon-fit` (MIT) + `asciinema-player` (Apache-2.0)
- **Storage**: 复用 `000023` `ssh_exec_audits` 表 + 本地按日目录 `<cast_dir>/YYYY/MM/DD/<session_id>.cast`
- **Testing**: 后端 `go test -race -cover`（覆盖 `TicketStore`、`CastRecorder`、`middleware.Auth` 与真实 loopback Mock SSH Server + WebSocket 端到端代理测试）；前端 `cd web && npm run lint && npm run build`。
- **Constraints**:
  - 严禁触碰 AI SSH 连接池或 AI 单设备串行队列；
  - 严禁放行 `POST /api/v1/webssh/tickets` 免鉴权；
  - 严禁引入 GPL/AGPL 依赖；
  - 单文件 ≤ 800 行（建议 ≤ 450 行）。

## Constitution Check

| 原则 | 门禁要求 | 符合性评估 |
|------|----------|-----------|
| I. 分层 IR 架构与单向依赖边界 | `WebSSHHandler → bastion.{TicketStore,CastRecorder,DeviceLocator} + repository.BastionRepository`；绝不反向依赖 | **PASS** |
| II. 本体驱动 | 不改动本体 YAML | **PASS** |
| III. 双图驱动兼容与零业务 Cypher | 复用 `bastion.NewGraphDeviceLocator(gdb)`（强类型 `GetNodeByURI`），零 Cypher | **PASS** |
| IV. 并发安全与锁纪律 | `TicketStore` / `CastRecorder` / 单设备并发计数器均加锁并发安全；与 AI 池 100% 物理隔离 | **PASS** |
| V. 安全、脱敏与零破坏契约 | 一次性 30s Ticket 防 JWT 泄露与重放、密码输入行跳过审计、`.cast` 路径穿越硬拦截（`403063`）、`CheckOrigin` 显式配置、SSH 失败设 `skip_global_cb=true` | **PASS** |
| VI. 质量、TDD 与开源协议合规 | 全部新增 Go/npm 依赖为 BSD-2 / MIT / Apache-2.0；TDD 先测后写、`-race`、`golangci-lint`、`oxlint`、`tsc -b && vite build` | **PASS** |

## Project Structure

### Documentation (this feature)

```text
specs/008-p2-spec04-webssh-cast-audit/
├── spec.md                              # 需求与验收规范
├── plan.md                              # 本实现规划
├── research.md                          # 隔离直连、WS 帧协议、脱敏与前端 Blob 回放研究
├── data-model.md                        # TicketPayload、CastRecorder 与复用审计契约
├── quickstart.md                        # 前后端验证命令清单
├── contracts/
│   └── webssh-contract.md               # 冻结接口、路由、WS 控制帧、错误码与 React Props
├── checklists/
│   └── requirements.md                  # 规范质量清单 (16/16)
└── tasks.md                             # TDD 粒度任务清单（Step 5 生成）
```

### Source Code (repository root)

```text
internal/
├── bastion/
│   ├── ticket_store.go                  # [新增] 30s TTL 一次性票据管理器（原子消费 + 设备绑定）
│   ├── ticket_store_test.go             # [新增] 单次消费、防重放、跨设备、过期单测
│   ├── cast_recorder.go                 # [新增] Asciinema v2 按日录像器 + 50MB 上限 + 过期清理
│   ├── cast_recorder_test.go            # [新增] Header、单调时间戳、50MB 止写、清理单测
│   └── webssh_dialer.go                 # [新增] 独立直连交互式 PTY SSH Session（绝不进 AI 池，支持 WindowChange）
├── api/
│   ├── response/
│   │   └── response.go                  # [修改] 新增 MM=06 WebSSH/Cast 错误码 (401061, 429062, 403063, 404063)
│   ├── middleware/
│   │   ├── auth.go                      # [修改] 精准放行 GET /api/v1/webssh/*（保留 POST /tickets 严鉴权）
│   │   └── middleware_test.go           # [修改] 补充 GET /webssh/ 放行与 POST /webssh/tickets 401 单测
│   ├── handlers/
│   │   ├── webssh.go                    # [新增] WebSSHHandler (POST tickets / GET ws / GET cast + Swagger)
│   │   └── webssh_test.go               # [新增] Ticket 401061、并发 429062、AI 隔离并发、路径穿越 403063、Mock SSH 端到端单测
│   └── server.go                        # [修改] HandlerDeps 增加 WebSSH 依赖并注册 3 条路由
cmd/server/
└── main.go                              # [修改] 初始化 TicketStore + 每日过期录像清理协程并注入 HandlerDeps
go.mod / go.sum                          # [修改] 新增 github.com/gorilla/websocket v1.5.3 (BSD-2)
web/
├── package.json / package-lock.json     # [修改] 新增 @xterm/xterm, @xterm/addon-fit, asciinema-player
├── vite.config.ts                       # [修改] /api 代理增加 ws: true
└── src/
    ├── api/bastion.ts                   # [新增] 凭据 CRUD、扩展属性、Ticket 签发、审计分页与鉴权 fetch .cast
    ├── components/Bastion/
    │   └── WebSSHTerminalDrawer.tsx     # [新增] 可复用 xterm.js 终端抽屉（一键粘贴 presetCli + fit + resize）
    ├── pages/BastionAudit.tsx           # [新增] /bastion 堡垒机管理页（凭据管理 + 命令审计 & asciinema 录像回放）
    ├── pages/Topology.tsx               # [修改] 设备详情抽屉挂载“打开终端”按钮与 <WebSSHTerminalDrawer />
    ├── App.tsx                          # [修改] 注册 /bastion 路由
    └── components/Layout/AppLayout.tsx  # [修改] 侧边栏菜单新增“堡垒机审计”(/bastion)
AGENTS.md / CLAUDE.md                    # [同步] 更新前端新增页面、WebSSH 票据与 AI 池隔离说明
changelog/v5/spec/README.md              # [同步] V1-1D 勾选 [x]
```

## Complexity Tracking

无宪法违例。新增依赖 `gorilla/websocket`（BSD-2）、`@xterm/xterm`（MIT）、`@xterm/addon-fit`（MIT）、`asciinema-player`（Apache-2.0）均符合开源合规红线。
