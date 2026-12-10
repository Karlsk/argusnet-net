---
name: spec-dev
description: >-
  按定稿 PR 级 Spec 驱动开发 NetworkDigitalTwinPlatform (ArgusNet) 的一个 feature：
  输入 Spec 文档路径（changelog/v5/spec/<v1|v2|v3>/P2_spec_NN_*.md），自动完成
  前置核查 → /speckit-specify → /speckit-clarify → /speckit-plan →
  /speckit-tasks（固定停等确认）→ /speckit-analyze → /speckit-implement →
  （可选 /speckit-converge）→ Spec 级验收报告，全程施加硬/软两类门禁，
  保证产出严格贴合 AGENTS.md、CLAUDE.md、constitution.md 与 Spec 冻结契约。
  当用户说「按 spec 开发 / 实施 P2_spec_NN / 实施 V1-1A / 用 spec-kit 做某篇 spec」时使用。
compatibility: "Requires NetworkDigitalTwinPlatform workspace with .specify/, installed speckit-* skills, AGENTS.md, and changelog/v5/spec/"
metadata:
  argument-hint: "Spec 文档路径，如：changelog/v5/spec/v1/P2_spec_01_device_ext_and_ssh_credentials.md"
---

# 按 Spec 驱动开发 Skill (`network-digital-twin` / ArgusNet)

## User Input

```text
$ARGUMENTS
```

参数是 PR 级 Spec 文档路径（`changelog/v5/spec/<v1|v2|v3>/P2_spec_<NN>_*.md`，对应看板 `V1-1A` ~ `V3-1E`，共 20 篇）。流程原理见 [docs/spec-kit-execution-guide.md](../../../docs/spec-kit-execution-guide.md)——本 Skill 是其可执行版本，条款以本文为准执行，无需向用户复读手册原文。

> **子技能路径解析**：执行下文各 `speckit-*` 步骤时，按当前仓库激活的 spec-kit 集成定位对应 `SKILL.md`（优先 `.agents/skills/speckit-<cmd>/SKILL.md`，若当前激活为 `claude` 集成则读取 `.claude/skills/speckit-<cmd>/SKILL.md`）。

## 总纪律（贯穿全程）

> **能机器判的绝不留给人，机器判不了的绝不自行发挥。**

- **硬门禁**（在仓库根目录执行，不过不放行，不许绕）：
  1. `gofmt -l .` 零输出（若意外遇到与本篇无关的外部未格式化文件，严禁擅改无关文件，改为确保本篇全部新增/修改 `.go` 文件 `gofmt -l <changed files>` 零输出并向用户报告存量漂移）；
  2. `go vet ./...` 零告警；
  3. `go build ./...` 全绿（涉及 `internal/webfs/dist` 缺失时按第 1 步环境规则处理；涉及发布二进制改动时同步验证 `make build`）；
  4. `go test -race ./...` 全绿（纯单测在沙箱若遇 `httptest` 回环端口受限需显式标注环境限制或按规范申请放行，不得伪造通过）；
  5. `PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m` 零新增告警（若环境确实未安装 `golangci-lint`，明确标注为环境阻塞而非误报代码错误）；
  6. 本篇涉及包覆盖率不低于改动前基线，目标 ≥ 80%（若 Spec `§9` 有更高要求如 `internal/graph/pg_memory.go` ≥ 85% 或核心路径 ≥ 95%，按 `§9` 执行）：`go test -race -cover ./<涉及包>/...`；
  7. **Spec `§9` 自定义静态扫描门禁**：凡本篇 Spec `§9` 给出具体静态检查命令（如 `spec_06`/`spec_07` 的 `grep -rn "MATCH (" internal/ --exclude="*_test.go"` 仅命中 `internal/graph/neo4j.go`），必须作为硬门禁逐条实测通过；
  8. 涉及 PG17 迁移（`internal/repository/migrations/0000NN_*.{up,down}.sql`）时：核对 `.up.sql` 与 `.down.sql` 成对且可逆、迁移号严格大于当前仓内最大迁移号（防并行合入乱序）、JSONB 默认 `'{}'::jsonb` 或 `'[]'::jsonb`（出口严禁 `null`）、时间列使用 `TIMESTAMPTZ(3)`、SQL 全部采用 `$1, $2` 参数化占位符；若本地具备 Docker / PG 环境必跑集成测试（`go test -v -tags=integration ./<涉及包>/...`），无环境时必须在验收报告中显式标明 PG 集成测试为待人工/CI 验证项，不得伪造通过；
  9. 涉及前端 `web/` 变更时：先确认 `web/node_modules` 就绪（缺失时停下提示先执行 `cd web && npm ci` 或 `npm install`），再必跑 `cd web && npm run lint && npm run build` 全绿；
  10. 涉及新增第三方依赖（Go 或 npm）时：必须核查开源协议，**严禁引入任何 GPL / AGPL 协议代码或依赖**（仅允许 MIT / BSD / Apache-2.0 / ISC 等宽松协议）。
- **软门禁（歧义必停原则）**：遇到下列任一情况或**任何需求、契约、架构、边界、实现上的歧义**，**必须立即暂停、向用户清晰列出歧义点与可选方案、等待人工明确确认后再继续**，严禁自行猜测、自动补全答案或替用户做折中决定：
  1. 任何存在多种合理解释、Spec 未写明细节（含引用外部上位 PRD/DDD 但细节缺失）、或 `/speckit-clarify` / `/speckit-analyze` 检出的未决歧义；
  2. 需要创建 Spec `§2 本篇交付物表` 之外的任何对外概念（导出类型/函数、REST 路由、MCP 工具、PG 表/列、Ontology YAML 实体/关系、错误码、配置项、前端页面）；
  3. 需要修改任何 `§4 冻结契约`（导出符号签名、URI 模板、路由契约、MCP 工具契约、`HHHMMX` 错误码/文案、SQL 契约、行为语义）——Spec 修订必须经用户显式批准，严禁通过改 Spec 让实现通过；
  4. Spec 与 `AGENTS.md` / `CLAUDE.md` / `.specify/memory/constitution.md` (`v2.0.0`) 冲突、Spec 内部自相矛盾、或 Spec 与仓库 `main` 既有代码现状冲突（如既有函数签名、迁移序号、结构体字段或路由路径与 Spec 描述不一致）；
  5. 需要破坏性修改前序已交付模块或共享核心接口（如 `internal/graph.GraphDB`、`internal/connector.Connector`、`internal/schema.SchemaRegistry`、`internal/api/response`、`internal/snapshot.GraphLock`）且未在当前 Spec `§4` 明确授权；
  6. 需要引入 Spec 未列明的第三方 Go/npm 依赖，或发现任何疑似 GPL/AGPL 许可证风险；
  7. 迁移编号乱序（如待新增迁移号小于仓内已有最大迁移号），需要重新顺延编号；
  8. 需要偏离核心架构红线：分层 IR 管线边界（Connector → Normalizer → GraphAssembler → GraphDB，GraphDB 不读 Schema，v5 业务层零原始 Cypher）、Interface-First 与无全局变量/`init()` 依赖注入、`GraphLock` 写锁互斥、MCP 双端同步与 `/mcp/*path` 鉴权、外部 5xx `skip_global_cb` 防误熔断、凭据强制脱敏与 WebSSH/AI SSH 池物理隔离。
- **反作弊**：严禁删断言、滥用 `t.Skip`（仅允许依赖外部 Docker/PG/Neo4j 的集成测试在缺少环境时按项目规范跳过）、调低覆盖率门槛、关闭 linter 规则或绕过 `-race` 让测试变绿。实现错修实现；怀疑 Spec/测试有误时停下报告。未全绿绝不宣称完成。
- **Git 与扩展钩子红线（严禁自动提交与越权改文档）**：
  - 全程**严禁自动执行 `git add`、`git commit`、`git push`**；
  - 执行任意 `speckit-*` 子技能时，**显式跳过 `.specify/extensions.yml` 中的 `speckit.git.commit`（自动提交）与 `speckit.agent-context.update`（自动改写 `CLAUDE.md`）钩子**；文档同步统一在第 7 步按 Spec `§7` 受控完成，Git 提交完全等待用户审阅后显式下达指令。本 Skill 仅在第 7 步验收报告末尾给出建议 commit message。
- **单篇边界**：每次仅处理**一篇** Spec；连续多篇时必须逐篇通过各自的验收门再进入下一篇。

---

## 第 0 步：输入解析与 Spec 分流

按文件路径、目录层级与文档元数据头判型；**一律定位仓内本地文件 `changelog/v5/spec/<v1|v2|v3>/P2_spec_NN_*.md`**（忽略 `changelog/v5/spec/README.md` 中可能存在的外部 `file://` 绝对路径）；无法判定直接询问用户，绝不猜测。

| Spec 类型 | 判据 | 处理 |
|---|---|---|
| PR 级规范分篇 | `changelog/v5/spec/<v1\|v2\|v3>/P2_spec_NN_*.md`，含元数据头 + `§2 交付物表` + `§4 冻结契约` + `§9 验收门`（状态为 `冻结待实施` 或 `draft`） | 走完整流程（第 1~7 步） |
| 排期看板 / 模版 / 上位文档 | `changelog/v5/spec/README.md`、`spec-template.md`、`docs/*.md`、`changelog/v1~v4/*`、`changelog/RDP.md` | 拒绝并说明：此类文档不直接产码，仅作排期总盘或上位契约；引导改传 `changelog/v5/spec/<v1\|v2\|v3>/P2_spec_NN_*.md` |
| 已实施 | 状态头或 `changelog/v5/spec/README.md` 看板标为 `已实施` / `[x]` | 停下确认是否重复实施（如为增量改动，确认直接改或另出新 Spec） |
| 暂缓中 | 状态头含 `暂缓` | 停下等待用户明确开工指令 |
| 无效输入 / 未传路径 / 仅传编号 | 路径不存在、为空，或仅传 `V1-1A` / `spec 01` | 读取 `changelog/v5/spec/README.md` 看板并映射至仓内 `changelog/v5/spec/<v1\|v2\|v3>/P2_spec_NN_*.md`，列出对应文件或下一批可开工的未完成 PR（如 `P2_spec_01` / `P2_spec_05` / `P2_spec_08` / `P2_spec_12`）请用户确认 |

---

## 第 1 步：开工纪律——必读、环境、基线与依赖检查

1. **读三样**（完整读取，不凭记忆）：
   - 本篇 Spec 全文——重点 `§1 背景与范围`、`§2 交付物表`、`§3 数据库设计`、`§4 冻结契约`、`§5 行为语义`、`§6 任务清单`、`§7 文档同步`、`§8 测试清单`、`§9 验收门`、`§10 可提交节点`；
   - `AGENTS.md`、`CLAUDE.md`、`.specify/memory/constitution.md`（`v2.0.0`，7 条核心原则）以及本篇涉及模块的既有代码；
   - `changelog/v5/spec/README.md` 看板状态与本篇「前置依赖」的前序 PR 交付物。
   - *注*：若 Spec 头「上位契约」指向仓外目录（如 `设计文档/网络运维基础平台/...`）且仓内未收录，以本篇冻结 Spec + 仓内 `docs/` + `main` 代码为准；仅当缺失的外部引用导致真实歧义时才停下请求用户提供对应片段。
2. **既有代码现状与迁移序号核验（冲突必停）**：
   - 核对本篇 `§2 交付物表` 中所有标为「修改」的现有文件、待新增的迁移序号（对比 `internal/repository/migrations/` 当前最大编号，严防撞号或小于现有最大号导致 `golang-migrate` 乱序）、待新增的错误码（核对 `internal/api/response/response.go`）、待修改的 `cmd/server/main.go` 装配顺序、`internal/api/server.go` 路由挂载与 `internal/mcp/registry.go` + `internal/api/handlers/mcp.go`；
   - **Spec 与 `main` 代码现状冲突必停（硬规则）**：一旦发现 Spec 假设的函数签名、表结构、迁移编号、配置项或前端路由与当前代码真实状态不一致，**严禁自行拍脑袋魔改，必须立即暂停并列出具体差异（附精确文件路径与行号）等待人工确认**。
3. **前置依赖存在性检查**：核实前置 PR 的核心包/文件/导出符号/迁移脚本已在仓库中落地。任何前置缺失 → **停下报告「需先完成 P2_spec_XX（PR 编号）」**，不得跳篇自造。
4. **环境与构建测试基线检查**：
   - **`internal/webfs/dist` 检查**：确认 `internal/webfs/dist/` 是否存在（`internal/webfs/webfs.go` 含 `//go:embed all:dist`）。若缺失，先告知用户：可构建前端并复制到 `internal/webfs/dist`（不提交进 Git），或在纯后端开发阶段对受影响包/非 `webfs` 包运行基线并记录限制；切勿将临时占位目录提交进 Git；
   - **工具链与前端依赖检查**：确认 `PATH="$(go env GOPATH)/bin:$PATH"` 下 `golangci-lint`（及需要时 `swag`）可用；若本篇涉及 `web/`，确认 `web/node_modules` 已安装；
   - **基线运行**：`internal/webfs/dist` 就绪时运行全仓 `go build ./... && go test -race ./...`（若未就绪且仅做后端开发，先对本篇涉及包与非 `webfs` 依赖包跑基线并显式标注限制；涉及 `web/` 时同步 `cd web && npm run lint && npm run build`）。基线不绿立即停下报告，不在脏基线上开工。
5. **既有代码风格对齐**：快速检索相邻包确认 `log/slog` 结构化日志、错误包装 `%w`、哨兵错误、`response.OK`/`response.Created`/`response.Fail`、`middleware.Auth`、`GraphLock` 及表驱动单测风格，确保新代码与仓内完全一致。
6. **分支准备**：`before_specify` hook（`/speckit-git-feature`）会按规范创建 feature 分支；若未自动切分支，则遵循规范创建分支（如 `003-p2-spec01-device-ext-ssh-creds`），避免直接在 `main` 上大改。

---

## 第 2 步：组装并执行 `/speckit-specify`

按当前激活的 `speckit-specify` 技能执行（跳过 `after_specify` 的 `git.commit` / `agent-context.update` 钩子），从 **Spec `§1 背景与范围`、`§5 行为语义`** 提炼输入（只写 WHAT / WHY，不把 `§3` DDL 与 `§4` Go 签名塞进 specify 层）：

```text
P2_spec_NN（PR <编号>）需求：<Spec 标题>——<一句话产品与工程定位>

背景与价值：<提炼 Spec §1 背景与解决的问题；强调核心架构红线（分层 IR 管线解耦、Interface-First 依赖注入、YAML 本体零代码扩展、GraphLock 写锁互斥、PG17 可逆迁移与强制脱敏、零 GPL/AGPL）>

用户/调用方场景：
1. <场景 1：把 §5 行为语义提炼为运维人员、外部 Agent (MCP) 或下游模块可感知的端到端场景>
2. <场景 2>
3. <场景 3>

功能需求：
- FR1：<从 §1 / §5 逐条提炼，每条独立可测试>
- FR2：...

明确不做（边界）：<逐项照搬 Spec §1 本篇边界>

验收标准：以 <Spec 路径> §8/§9 为准：gofmt/go vet/go build/go test -race/golangci-lint 及 §9 静态检查全绿（含前端构建如涉及），关键回归点：<提炼 §8 关键断言>；人工/集成项见 §9。

依赖与假设：<前置依赖 P2_spec_XX 现状、下游消费者 P2_spec_YY，以及纯内存/Mock 单测隔离假设>
```

---

## 第 3 步：`/speckit-clarify`（必跑 · 歧义必停）

按当前激活的 `speckit-clarify` 技能执行（跳过 `git.commit` 钩子）。对识别出的每一个歧义点：
- 仅当本篇 Spec、`AGENTS.md`、`CLAUDE.md`、`.specify/memory/constitution.md` (`v2.0.0`) 或仓内既有权威设计文档中**有白纸黑字、唯一无歧义的原文规定**时，才可引用原文自动回答；
- **只要存在任何未明确说明、多种解释空间、文档间不一致、或与 `main` 代码现状存在偏差之处，必须立即暂停，向用户逐项列出歧义与候选方案，等待人工确认后方可继续**——严禁自行脑补或替用户做决定；
- 仅在确认**零未决歧义**后进入第 4 步。

---

## 第 4 步：组装并执行 `/speckit-plan`

按当前激活的 `speckit-plan` 技能执行（跳过 `git.commit` 与 `agent-context.update` 钩子），输入由 **固定技术栈句 + 模块落位句 + 冻结契约句 + 测试策略句** 拼装：

- **固定技术栈句**（按本篇涉及范围裁剪无关说明）：
  `技术栈：Go 1.26.1（仓库根目录，module gitlab.com/pml/network-digital-twin，CGO_ENABLED=0 静态编译）+ Gin v1.12 + PostgreSQL 17（jackc/pgx/v5 pgxpool + golang-migrate/migrate/v4 可逆 up/down 迁移）+ 图引擎（GraphDB 强类型接口：PGMemoryGraph / Neo4j 双驱动兼容，逻辑多 DB 隔离）+ YAML Schema Registry（ontology/*.yaml，gopkg.in/yaml.v3）+ EventBus（Channel / IBM sarama Kafka）+ Streamable HTTP MCP（/mcp/*path，modelcontextprotocol/go-sdk）+ Viper + log/slog + OpenTelemetry / Prometheus + Swagger（swaggo）；前端（如涉及）采用 web/ 下的 React 19 + TypeScript 6 + Vite 8 + Ant Design 6 + Cytoscape + Three.js + Zustand + oxlint（构建产物经 internal/webfs 嵌入）。严禁引入任何 GPL / AGPL 协议代码或依赖；严禁全局变量与 init()，所有依赖经 NewXxx(...) 构造函数与接口注入。`
- **模块落位句**：从 Spec `§2 本篇交付物表` 逐行生成「交付物 → 仓库真实路径」映射，并显式注明分层与职责红线（如 Handler 零业务逻辑只经 `HandlerDeps` 调 Service、GraphDB 不读 Schema、v5 业务层零原始 Cypher、Normalizer 不推导关系、Connector 不做字段映射、写操作走 `GraphLock` 互斥、MCP 双端注册 `registry.go` + `handlers/mcp.go`、WebSSH 与 AI SSH 池物理隔离）。
- **冻结契约句**：
  `冻结契约逐字对齐 <Spec 路径> §4（导出接口与方法签名、Ontology URI 模板、/api/v1/... 路由与鉴权、MCP 工具契约与 /mcp/*path 鉴权、internal/api/response 统一信封与 6 位 HHHMMX 错误码、外部 5xx skip_global_cb 防误熔断、PG17 $1/$2 参数化 SQL 与 ON CONFLICT 契约），引用条目使用 Spec 原文命名不自造同义词。`
- **测试策略句**：
  `测试策略按 <Spec 路径> §8 执行：<测试文件与核心断言清单>；采用同包 *_test.go 表驱动测试 + Mock 接口隔离；PG 集成测试使用 testcontainers 或受控测试库并验证 up/down 可逆迁移。完成标准为仓库根目录 gofmt -l . 零输出、go vet ./...、go build ./...、go test -race ./...、PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m 及 Spec §9 自定义静态检查全绿且涉及包覆盖率达标（目标 ≥ 80% 或按 §9 要求）；涉及前端时 cd web && npm run lint && npm run build 全绿。`

---

## 第 5 步：`/speckit-tasks` + 固定软停点（不可跳过）

1. 按当前激活的 `speckit-tasks` 技能生成 `tasks.md`（跳过 `git.commit` 钩子）。
2. **自动比对**：
   - 将 `tasks.md` 与 Spec `§2 交付物表` 逐项核对（有无漏项或多余导出项）；
   - 将任务顺序与 Spec `§6 任务清单（TDD 粒度）` 核对（确保测试任务先于或伴随对应实现）；
   - 检查 Spec `§4`、`§5` 与 `AGENTS.md` / `constitution.md` (`v2.0.0`) 中的硬红线（含 MCP 双端同步、`skip_global_cb`、脱敏、可逆迁移、零 GPL/AGPL）是否已落地为具体任务或任务约束。
3. 向用户输出清晰的比对清单（齐 / 缺什么 / 多什么），**停下等待用户明确确认**后再进入第 6 步。这是全流程唯一的固定人工确认停点（同时视作对本篇 TDD 测试计划的审批，满足 `constitution.md` 原则 IV），绝不跳过。

---

## 第 6 步：`/speckit-analyze`（必跑）+ `/speckit-implement`（+ 推荐 `/speckit-converge`）

1. 先按当前激活的 `speckit-analyze` 技能执行跨工件一致性检查（跳过 `git.commit` 钩子），核对 `spec.md` / `plan.md` / `tasks.md` 与 `.specify/memory/constitution.md`（`v2.0.0`，7 条原则）及原 PR Spec 有无冲突；若有 CRITICAL/HIGH 冲突，修复留痕后再写代码（与 PR Spec 冲突时以 PR Spec 为准，不擅改 PR Spec）。
2. 按当前激活的 `speckit-implement` 技能逐任务执行（跳过 `git.commit` 钩子），附加以下编码门禁：
   - **写前**：核对新增依赖协议合规（零 GPL/AGPL）；核对前置包导出签名与现有迁移编号；
   - **写中**：
     - 严格遵守 `AGENTS.md`、`CLAUDE.md` 与 `constitution.md` (`v2.0.0`) 全部硬红线：分层 IR 管线职责隔离、v5 业务层零原始 Cypher、Interface-First + `NewXxx(...)` 构造函数注入（禁全局变量与 `init()`）、`GraphLock` 读写锁 + `defer Unlock()`、MCP 工具同步登记 `registry.go`（经 `MCPOption`）与 `handlers/mcp.go`、外部设备/第三方 5xx 设置 `c.Set("skip_global_cb", true)`、PG17 `$1,$2` 参数化 + `ON CONFLICT` + JSONB 非 `null`、敏感凭据 AES-256-GCM 密文存储 + `json:"-"` + 日志严禁明文密钥、`log/slog` 结构化日志（不打大对象）、`fmt.Errorf("...: %w", err)` + 哨兵错误（小写无句号）、单文件原则 ≤ 400 行（硬上限 800 行）；
     - 严格 TDD：RED（依据 `§4` 契约先写 `*_test.go` 运行确认红灯——新符号未定义导致的编译失败属于 Go 正常 RED）→ GREEN（最小实现，不越界堆设计）→ REFACTOR（测试保护下整理可读性、消除冗余）；
   - **写后（任务级 DoD）**：每完成一个 Go 任务即跑 `go build ./... && go test -race -count=1 ./<当前包>/...`；每完成一个前端任务即跑 `cd web && npm run lint && npm run build`，红灯当场修，不攒到最后；
   - **关键回归测试保真**：Spec `§8` 列出的测试点与关键断言必须逐条落地；
   - **范围红线**：严禁顺手重构无关文件或提前实现后续 PR 的功能；发现改进建议仅记录在收尾报告中供用户决策。
3. **收敛核验（推荐）**：全部任务实现后，按当前激活的 `speckit-converge` 技能核查当前代码与 `spec.md` / `plan.md` / `tasks.md` / `constitution.md` 是否完全收敛；若发现 `CRITICAL`/`HIGH` 缺口，追加收敛任务并补齐后再进入第 7 步。

---

## 第 7 步：Spec 级收尾——证据 DoD 与验收报告

全部满足后才可宣布本篇完成，并在对话中输出完整、可审计的验收报告（不另开报告文件）：

1. **全量硬门禁实测证据**（贴关键命令与实测输出摘要）：
   - `gofmt -l .`（零输出）
   - `go vet ./...`
   - `go build ./...`（若 `internal/webfs/dist` 缺失，须说明先注入 `web/dist` 或给出非 `webfs` 依赖包完整构建结果）
   - `go test -race ./...`（同上，并注明沙箱/外部环境限制项，绝不伪造通过）
   - `PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m`（零新增告警）
   - `go test -race -cover ./<本篇涉及包>/...`（覆盖率对比基线与 `§9` 目标）
   - Spec `§9` 自定义静态扫描命令实测输出（如有，如去 Cypher `grep` 检查）
   - 涉及 PG17 迁移/仓储时：迁移 `.up.sql` / `.down.sql` 可逆性核验与集成测试实测结果（无 Docker/PG 环境时明确标为待人工/CI 验证）
   - 涉及前端 `web/` 时：`cd web && npm run lint && npm run build` 实测结果
2. **交付物与测试清单对账**：
   - `§2 交付物表` 逐项文件存在性与导出签名核对；
   - `§8 测试清单` 逐项用例落地核对；
   - 红线自检（分层边界、Interface-First、`GraphLock`、MCP 双端同步与鉴权、防误熔断 `skip_global_cb`、脱敏与安全红线、统一信封与 `HHHMMX` 错误码、零 GPL/AGPL 依赖）。
3. **文档同步核对（Spec `§7`）**：
   - `CLAUDE.md` & `AGENTS.md` 目录树与模块说明双端同步情况；
   - Swagger 注解（`@Router`）更新情况（如涉及 HTTP 路由）；
   - `changelog/v5/spec/README.md` 看板状态更新（按 `§7` 要求更新并在未提交前标明）。
4. **变更总结（Reviewer 导读）**——以 `git status --short` / `git diff --stat` 实测为准，固定三段：
   - **改动点**：按包/目录分组列出新增/修改/删除的文件及一句话动机；触碰既有共享契约或启动装配顺序（如 `cmd/server/main.go`）的单独高亮；
   - **重点 Review 清单**：按风险排序 3~6 条（分层/安全/脱敏红线、冻结契约逐字保真点、并发/锁/超时边界、迁移可逆性与编号顺序），每条附精确文件与行号链接；
   - **如何验证**：可直接复制执行的命令块与预期输出，以及剩余**人工验证项清单**（如真实 PG17 `up/down` 迁移回归、真机/容器联调、前端页面手工交互验证、`make swagger` 生成核对等）。
5. **收尾停止（禁止自动 Git 提交）**：明确告知用户「自动验收门已通过，剩余人工项如上」，附上 Spec `§10 可提交节点` 的建议 commit message，**严禁自动执行 `git add` / `git commit` / `git push`**，等待用户审阅并明确下达提交指令。
