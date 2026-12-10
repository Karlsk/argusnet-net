# spec 04 | WebSSH 终端与录像审计 — 独立直连双工代理、一次性 Ticket 鉴权、.cast 录像回放与抽屉组件

- **状态**：`冻结待实施`
- **篇号顺序**：04（预估工时：`1.5 人天`）
- **对应 PR**：`V1-1D`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/03_内嵌SSH受控网关与WebSSH终端详细设计.md` §3.4；`P2_PRD` §3.1
- **前置依赖**：`P2_spec_02_ssh_pool_whitelist_and_readonly_cli`
- **下游消费者**：P4 `CortexOps` 作战室底部 WebSSH 穿透复用

## 1. 背景与范围

在 MVP 阶段（L2/L3 辅助排障），当 AI 输出经过验证的华为修复建议 CLI 后，人类网工需要能够直接在浏览器中打开目标华为路由器的 SSH 终端粘贴执行，并满足合规审计要求（记录全量输入命令与可回放的操作录像）。

本篇基于 `gorilla/websocket`（BSD-2）与前端 `xterm.js`（MIT）+ `asciinema-player`（Apache-2.0）净室实现 WebSSH 终端与 `.cast` 录像回放，并严格落定两项安全与稳定性红线：
1. **与 AI/MCP 只读 SSH 池 100% 物理隔离**：WebSSH 按需独立直连新建 `*ssh.Client`，绝不进入 AI 连接池也不占 AI 单设备串行队列（避免人类发呆卡死 AI 排障），会话关闭立即 `Close()` 释放 VTY；
2. **一次性 Ticket 安全鉴权**：解决浏览器原生 `WebSocket` 无法携带 `Authorization: Bearer` Header、直接挂载 `/api/v1` 会被现有 `middleware.Auth` 拦截 401，以及把长效 JWT 放 URL Query 泄露到日志的安全隐患。

本篇**不包含**多用户协同抢占终端与实时围观功能。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | Asciinema v2 `.cast` 按日分目录录像器（含体积上限与过期清理） | `internal/bastion/cast_recorder.go` | 新增 |
| 2 | 一次性 WebSSH 票据管理器（30s TTL、原子消费、防重放） | `internal/bastion/ticket_store.go` | 新增 |
| 3 | WebSSH 独立直连双工桥接、票据签发与 `.cast` 下载 Handler | `internal/api/handlers/webssh.go` + `internal/api/server.go` + `internal/api/response/response.go` | 新增/修改 |
| 4 | `middleware.Auth` 对 `GET /api/v1/webssh/` WS 升级路径放行（交由一次性 Ticket 核销） | `internal/api/middleware/auth.go` | 修改 |
| 5 | 前端依赖安装 (`@xterm/xterm`, `@xterm/addon-fit`, `asciinema-player`) 与 Vite WS 代理 (`ws: true`) | `web/package.json` + `web/vite.config.ts` | 修改 |
| 6 | 可复用 WebSSH 终端抽屉组件、API 客户端、审计录像回放页面与侧边栏导航接入 | `web/src/components/Bastion/WebSSHTerminalDrawer.tsx` + `web/src/api/bastion.ts` + `web/src/pages/BastionAudit.tsx` + `web/src/App.tsx` + `web/src/components/Layout/AppLayout.tsx` | 新增/修改 |

## 3. 数据库设计

本篇无新增数据表，复用 `000023`（`spec_02`）已建的 `ssh_exec_audits` 表（写入 `actor_type = 'HUMAN_WEBSSH'`、`device_uid` 经 `utils.NormalizeDeviceUID` 去前缀、`command_text` 汇总行与 `cast_file_path` 相对路径）及 `BastionRepository` 的 `CreateAudit`/`UpdateAudit`/`GetAuditByID` 方法。

## 4. 冻结契约

### 4.1 导出符号
- `bastion.NewTicketStore(ttl time.Duration) *TicketStore`（`Issue(claims *auth.CustomClaims, deviceUID string) (ticket string)`、`Consume(ticket, deviceUID string) (*TicketPayload, bool)` — 原子单次消费；`claims` 从 `c.Get("currentUser")` 提取 `*auth.CustomClaims`）
- `bastion.NewCastRecorder(baseDir, sessionID string, cols, rows int, title string, maxBytes int64) (*CastRecorder, error)`
- 前端共享组件 Props：`WebSSHTerminalDrawerProps { deviceUid: string; hostname: string; open: boolean; presetCli?: string; onClose: () => void }`；前端审计页路由冻结为 `/bastion`（在 `AppLayout.tsx` 侧边栏注册入口）；
- **WS 升级与 `.cast` 鉴权防偏约束**：
  - `websocket.Upgrader` 显式配置 `CheckOrigin`（放行同源及配置的开发/反代来源），且 WS 升级前若 SSH 建连失败返回 5xx 须设置 `c.Set("skip_global_cb", true)`；
  - 前端 `asciinema-player` 无法直接给 URL 附加 `Authorization: Bearer` Header，播放 `.cast` 须先经 `fetch('/api/v1/bastion/audits/:id/cast', { headers: { Authorization: ... } })` 获取文本并构造 `URL.createObjectURL(blob)` 传入播放器（组件卸载时 `URL.revokeObjectURL`）。

### 4.2 路由契约
- `POST /api/v1/webssh/tickets`（走标准 `Authorization: Bearer <jwt>` 鉴权，入参 `{"device_uid":"NJ-PE-01","trace_id":"..."}`，返回 `{"ticket":"<random_32b_hex>","expires_in_sec":30}`）
- `GET /api/v1/webssh/:device_uid?ticket=<one_time_ticket>&cols=120&rows=36`（WebSocket 升级接口，Handler 校验并一次性核销 `ticket` 与 `device_uid` 绑定关系）
- `GET /api/v1/bastion/audits/:id/cast`（流式返回 `text/plain` 格式的 Asciinema v2 `.cast` 文件）
- WS 控制帧约定：`{"type":"input","data":"..."}`、`{"type":"resize","cols":120,"rows":36}`

### 4.3 错误语义
- 统一纳入 `MM=06` 错误码段（`internal/api/response/response.go`）：
  - `401061` (`CodeBastionTicketInvalid`)：WebSSH Ticket 缺失、过期、已消费或与目标 `device_uid` 不匹配
  - `429062` (`CodeBastionWebSSHLimitExceeded`)：单设备并发 WebSSH 会话数达到上限（默认 `3`，保护华为 VTY 槽位）
  - `403063` (`CodeBastionCastPathForbidden`)：`.cast` 文件路径越界穿越防护触发
  - `404063` (`CodeBastionCastNotFound`)：录像文件不存在或已过期清理

### 4.4 SQL 契约
- WebSSH 会话建立时立即插入一条 `exec_status='RUNNING'` 的审计记录；会话断开（无论正常退出、空闲超时或异常断连）`defer` 更新 `exec_status='SUCCESS'`、`cost_ms`、`command_text` 与 `cast_file_path`。

## 5. 行为语义

- **100% 物理隔离于 AI 池**：WebSSH 使用 `DeviceLocator` 与 `BastionRepository` 解析管理 IP 与加密凭据后，按需新建独立 `*ssh.Client` 与 PTY Shell；绝不从 AI 连接池借连接，也不占用 AI 单设备串行队列；会话关闭立即 `Close()` 释放 VTY；
- **实时双工与窗口自适应**：收到 `resize` JSON 帧调用 SSH `WindowChange(rows, cols)`；
- **命令提取与录像治理**：
  - 设备输出同步写给 WebSocket 与 `.cast` 文件（`[elapsedSec, "o", chunk]`）；
  - 文件按日期落盘 `<cast_dir>/YYYY/MM/DD/<session_id>.cast`，单文件硬限 `50MB`（超限停止继续录屏但不中断人工终端操作并打告警日志），后台每日清理超过 `bastion.cast_retention_days`（默认 `90` 天）的过期录像；
  - 拦截客户端回车键提取人类敲入的命令摘要（检测提示含 `password:`/`passphrase:` 时跳过记录防密码泄漏）；
- **快捷粘贴与空闲断连**：前端抽屉传入 `presetCli` 时，顶部工具栏提供 `【一键粘贴至终端】` 按钮；默认 `15` 分钟无键盘输入自动关闭 SSH 会话并安全收尾 `.cast` 文件。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 实现 `internal/bastion/ticket_store.go`（30s TTL + 原子一次性消费 + 设备绑定校验）与 `cast_recorder.go`（按日落盘 + 50MB 上限 + 清理任务）及单测
- [ ] T2: 修改 `internal/api/middleware/auth.go` 严格按 `c.Request.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/webssh/")` 放行 WS 升级请求，确保 `POST /api/v1/webssh/tickets` 仍走严格 JWT 鉴权
- [ ] T3: 实现 `internal/api/handlers/webssh.go`（独立直连 SSH Shell、单设备并发 WebSSH 上限=3、`.cast` 安全下载）与完整单测
- [ ] T4: 在 `web/` 封装 `<WebSSHTerminalDrawer />`（先换 ticket 再建 WS）并在设备列表/拓扑详情挂载“打开终端”入口
- [ ] T5: 实现 `web/src/pages/BastionAudit.tsx`（凭据管理 Tab + 命令审计与录像回放弹窗 Tab），运行后端测试与 `npm run build`

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新前端新增页面、WebSSH 一次性票据流程及与 AI 连接池隔离说明
- [ ] Swagger 注解更新 `/api/v1/webssh/tickets` 与 `/api/v1/bastion/audits/:id/cast`
- [ ] `changelog/v5/spec/README.md`：`V1-1D` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 一次性 Ticket 消费、过期与防重放 | `internal/bastion/ticket_store_test.go` | 同一 ticket 第二次 `Consume` 返回 false；跨设备使用返回 false；超 30s 过期失效 |
| Asciinema v2 Header、按日落盘与 50MB 上限 | `internal/bastion/cast_recorder_test.go` | 首行为合法 JSON `version:2`，时间戳单调递增；超上限安全止写不报错 |
| WS 鉴权拦截、单设备并发上限(=3)与独立连接释放 | `internal/api/handlers/webssh_test.go` | 无效 Ticket 返回 `401061`；第 4 个并发会话返回 `429062`；断连后审计表 `cast_file_path` 落盘且连接关闭 |
| `.cast` 下载路径穿越防护 | `internal/api/handlers/webssh_test.go` | 恶意路径 `../../etc/passwd` 返回 HTTP 403 且 `code == 403063` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./...` 与 `cd web && npm run lint && npm run build` 均零错误通过
- [ ] 在启用 `auth.enabled = true` 的环境下验证浏览器可正常换取 ticket 打开 WebSSH、执行命令并在审计页回放 `.cast` 录像
- [ ] 验证打开 WebSSH 期间并发调用 `POST /api/v1/exec/readonly-cli` 互不阻塞、互不串话
- [ ] 全部依赖为 MIT/BSD/Apache-2.0，零 GPL/AGPL 引入

## 10. 可提交节点

- 建议 commit：`feat(webssh): add isolated WebSSH terminal with one-time ticket auth and Asciinema cast recording（spec 04，PR V1-1D）`
