# Spec-Kit 执行指导：从 `changelog/v5/spec/` PR Spec 到全栈代码

`changelog/v5/spec/<v1|v2|v3>/` 下的 **20 篇 PR 级 Spec（`P2_spec_01` ~ `P2_spec_20`，对应看板 `V1-1A` ~ `V3-1E`）** 具有双重身份：既是冻结的**工程契约文档**（导出接口签名 / PG17 迁移 DDL / REST 与 MCP 路由 / `HHHMMX` 错误语义 / 验收门），也是 Spec-Kit 的**开发输入原料**。本手册说明如何把一篇 PR Spec 稳定转化为 `specs/` 下的可执行 Feature 与高质量 Go 1.26 / React 19 代码——全部 20 篇均可按同一套流程循环推进。

> **本流程已固化为可执行 Skill**：日常直接调用 `/spec-dev <Spec 文档路径>`（唯一真相源：[.agents/skills/spec-dev/SKILL.md](../.agents/skills/spec-dev/SKILL.md)；若使用 Claude Code，`.claude/skills/spec-dev` 以相对软链指向同一目录），它会按本文门禁自动编排前置核查与 Spec-Kit 各阶段、在 `tasks` 产出后停等人工确认。本文档保留作原理说明与手动逐命令兜底参考。

---

## 一、总原则：一次只喂一篇 PR Spec

每篇 Spec 的「`§2 本篇交付物表`」就是一个独立 Feature / PR 的硬边界（单篇粒度约 `1.0 ~ 1.5 人天`）。**篇号与 PR 编号遵循阶段 DAG 实施顺序**（见 [changelog/v5/spec/README.md](../changelog/v5/spec/README.md) §1–§2：按 `V1 Step 1~4 → V2 → V3` 推进，无依赖的 Step 可并行，但需注意 PG17 迁移编号顺序，见第五章），这是拆成 20 篇独立可审、可测原子 PR 的核心目的。

两层输入严格分离，不要混喂：

- **`/speckit-specify` 只喂 WHAT / WHY**——业务或工程背景、用户/调用方场景、可测试的功能需求、明确边界、验收标准与前置依赖，不带具体 Go 签名与 SQL DDL；
- **`/speckit-plan` 喂 HOW**——锁定技术栈、模块落位映射（`§2`）、数据库与本体设计（`§3`）、冻结契约（`§4` 的导出符号 / 路由与 MCP 契约 / `HHHMMX` 错误语义 / SQL）、测试策略（`§8`）。

`NetworkDigitalTwinPlatform`（ArgusNet）的 PR Spec 10 节结构（见 [changelog/v5/spec/spec-template.md](../changelog/v5/spec/spec-template.md)）天然匹配这一分工：

| Spec 章节 | 对应 Spec-Kit 阶段 | 用途 |
|---|---|---|
| `§1 背景与范围`、`§5 行为语义` | `/speckit-specify` | 提炼需求、用户场景、功能需求与本篇边界 |
| `§2 本篇交付物表` | `/speckit-plan`、`/speckit-tasks` | 模块落位映射与任务完整性对账清单 |
| `§3 数据库设计`、`§4 冻结契约` | `/speckit-plan` | 逐字冻结签名、PG17 迁移 DDL、路由、MCP 工具与错误语义 |
| `§6 任务清单（TDD 粒度）` | `/speckit-tasks`、`/speckit-implement` | TDD 红绿拆分与执行顺序参考 |
| `§7 文档同步`、`§8 测试清单`、`§9 验收门` | `/speckit-implement`、`/speckit-converge`、验收报告 | 机器判卷门禁与人工抽查清单 |
| `§10 可提交节点` | 验收通过后由用户触发提交 | 标准 Commit Message 建议 |

全流程三条铁律：
1. **Spec 即契约，歧义必停人工确认**——在任意阶段（输入分流、`/speckit-clarify`、`/speckit-plan`、`/speckit-analyze`、`/speckit-implement`、`/speckit-converge`）发现任何需求/契约/实现歧义、Spec 内部矛盾、Spec 与 `AGENTS.md` / `CLAUDE.md` / `constitution.md` 冲突、或 Spec 与 `main` 代码现状冲突时，**必须立即暂停并请求人工确认，严禁自行猜测、脑补答案或偷偷改 Spec 凑通过**。
2. **严禁自动 `git add` / `git commit` / `git push`**——全程只修改工作区文件，绝不自动暂存、提交或推送；执行任意 `speckit-*` 子技能时，**显式跳过 `.specify/extensions.yml` 中的 `speckit.git.commit` 与 `speckit.agent-context.update` 钩子**（文档同步统一在验收收尾阶段按 Spec `§7` 受控完成，Git 提交完全由用户在验收后手动或显式指令触发）。
3. **不越界改存量**——只修改本篇 `§2` / `§7` 范围内的文件，绝不顺手重构无关模块或批量改动无关历史文件。

---

## 二、前提确认与事实源优先级

开工前只需确认以下前提（已在仓库就绪，无需重复初始化）：

1. **Spec-Kit v1.4.7 已就绪**：仓库已升级至 `specify-cli v1.4.7`（[init-options.json](../.specify/init-options.json)），已安装 `speckit-*` 技能（含 `speckit-converge`）及 `git`（`v1.0.10`）、`agent-context`（`v1.0.3`）扩展。
2. **项目宪章已升级至 `v2.0.0`**：[.specify/memory/constitution.md](../.specify/memory/constitution.md)（7 条不可妥协核心原则）：
   - **I. Layered IR Pipeline Integrity**：`Connector → Normalizer → GraphAssembler → GraphDB` 严格单向转换；v5 业务层统一调用强类型 `GraphDB` 方法，原始 Cypher 仅限 `internal/graph/neo4j.go`；
   - **II. Interface-First Design & Explicit DI**：跨模块依赖通过 Go 接口与 `NewXxx(...)` 构造函数注入，Handler 零业务逻辑经 `HandlerDeps` 注入，MCP 经 `MCPOption` 扩展，禁全局变量与 `init()`；
   - **III. Schema-Driven Zero-Code Extension**：新增实体/关系优先通过 `ontology/*.yaml` + `relations.yaml` 零代码扩展，URI 严格基于不可变 `stableKeys`；
   - **IV. Test-First Development (NON-NEGOTIABLE)**：强制 TDD（`RED → GREEN → REFACTOR`），本流程中 **`tasks.md` 人工停点（手动第 4 步 / Skill 第 5 步）即代表对本篇 TDD 测试计划的统一审批**，覆盖率 ≥ 80%（关键路径或 Spec `§9` 更高要求按 `§9` 执行）；
   - **V. Concurrent Safety via GraphLock & Non-Blocking Reliability**：写操作经共享 `GraphLock` 写锁互斥并 `defer Unlock()`；Webhook 非阻塞入队（202 / 满队 503）；外部设备/第三方 5xx 须标记 `c.Set("skip_global_cb", true)` 防击穿全局熔断器；
   - **VI. Error Handling, API Envelope & Storage Consistency**：`fmt.Errorf("...: %w", err)` + 哨兵错误；统一响应信封 `internal/api/response` + 6 位 `HHHMMX` 错误码（`MM=00`~`08`）；双驱动 `GraphDB` 逻辑 DB 隔离；PG17 成对可逆迁移 + `$1, $2` 参数化 + `ON CONFLICT` + JSONB 非 `null`；
   - **VII. Security, Secret Hygiene & Open-Source License Compliance**：凭据 AES-256-GCM 密文落盘 + `json:"-"` + 日志零明文；`/api/v1/*` 与 `/mcp/*path` 走 `middleware.Auth`；AI 只读 SSH 池与人类 WebSSH 物理隔离；**零 GPL / AGPL 代码或依赖**。
3. **开发规范已同步至 `v2.0.0`**：[AGENTS.md](../AGENTS.md) 与 [CLAUDE.md](../CLAUDE.md) 与 `constitution.md (v2.0.0)` 完全同步；[.agents/skills/spec-dev/SKILL.md](../.agents/skills/spec-dev/SKILL.md) 固化了可执行开发流。
4. **`specs/` 留痕目录隔离**：`/speckit-specify` 生成的特征目录位于根目录 `specs/<NNN>-<slug>/`（如既有 `001-schema-ontology-types`、`002-core-interface-definitions`），与 `changelog/v5/spec/` 互不覆盖。
5. **事实源优先级（冲突裁决顺位）**：
   > **`AGENTS.md` / `CLAUDE.md` & `.specify/memory/constitution.md` (`v2.0.0`，最高硬红线) > 仓内 `docs/` 架构定稿 > `changelog/v5/spec/<v1|v2|v3>/P2_spec_NN_*.md` 冻结契约 > `specs/` 下 Spec-Kit 生成留痕 > 仓库 `main` 既有历史实现**
   - `specs/` 是执行留痕，与 PR Spec 出入时以 PR Spec 为准并回修 `specs/` 留痕，不擅改 PR Spec 定稿；
   - **关于外部上位契约路径**：本仓未收录外部脑暴仓的 `设计文档/网络运维基础平台/...` 与 `P2_PRD`，且 [changelog/v5/spec/README.md](../changelog/v5/spec/README.md) 中的链接可能包含外部绝对路径。实际执行时**一律定位仓内 `changelog/v5/spec/<v1|v2|v3>/P2_spec_NN_*.md`**，以本篇冻结 Spec + 仓内 `docs/` + `main` 代码为准；仅当 Spec 引用外部上位章节且关键细节缺失导致歧义时，才停下请求用户补充对应片段。

---

## 三、完整执行序列（手动兜底流程）

> 推荐使用 `/spec-dev changelog/v5/spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md` 按方案 A（Wave 1 首篇）一键编排以下全部步骤；如需手动分步运行，按第 0~6 步依次执行。

### 第 0 步：前置核查（开工前三分钟）

1. 核查 [changelog/v5/spec/README.md](../changelog/v5/spec/README.md) 看板，确认本篇的「前置依赖」PR 均已落地，并在代码库中验证前置包、导出符号与 `internal/repository/migrations/` 当前最大迁移编号（防撞号/乱序）；
2. **环境与内嵌静态资源前置检查**：
   - **`internal/webfs/dist` 检查**：[webfs.go](../internal/webfs/webfs.go) 使用 `//go:embed all:dist` 且构建产物不提交进 Git。冷克隆工作区若缺少 `internal/webfs/dist/`，全仓 `go build ./...` 与 `go test -race ./...` 会在 `webfs`/`api`/`cmd/server` 三个包报 `no matching files found`。开工前请确认：
     - 方案 A（推荐）：在 `web/` 构建后复制产物 `cp -r web/dist internal/webfs/dist`（切勿提交进 Git）；
     - 方案 B（纯后端快速开发）：若暂不构建前端，可先针对本篇涉及包与非 `webfs` 包跑基线，或在本地临时准备 `internal/webfs/dist` 并在验收前清理（严禁纳入版本控制）；
   - **Go 工具链 `PATH`**：`golangci-lint` 与 `swag` 通常安装在 `$(go env GOPATH)/bin`，执行前确认 `export PATH="$(go env GOPATH)/bin:$PATH"`；
   - **前端依赖（仅当本篇 `§2` 涉及 `web/`）**：检查 `web/node_modules` 是否存在，缺失时先执行 `cd web && npm ci`（或 `npm install`）。
3. 在仓库根目录跑基线检查：

```bash
export PATH="$(go env GOPATH)/bin:$PATH"
gofmt -l .
go vet ./...
go build ./...
go test -race ./...
# 涉及前端 web/ 时同步检查：
# (cd web && npm run lint && npm run build)
```

基线不绿或前置交付物缺失，先报告处理，不在脏基线上开工。

### 第 1 步：`/speckit-specify`（生成规格）

将按第四章骨架提炼的需求陈述整段作为参数（`before_specify` hook 会自动建立 feature 分支；**跳过** `after_specify` 的 `speckit.git.commit` 与 `speckit.agent-context.update` 钩子）：

```text
/speckit-specify <粘贴按第四章骨架提炼的 WHAT/WHY 需求全文>
```

### 第 2 步：`/speckit-clarify`（必跑 · 歧义必停）

```text
/speckit-clarify
```

挑出规格里的歧义点（最多 3~5 个）。仅当本篇 Spec、仓内 `docs/`、`AGENTS.md`、`CLAUDE.md` 与 `constitution.md (v2.0.0)` 有唯一无歧义的原文规定时才引用作答；**凡存在任何未写明细节、多种理解、或与 `main` 代码现状偏差，必须立即暂停由人工拍板后再继续**。

### 第 3 步：`/speckit-plan`（技术方案）

```text
/speckit-plan <按第四章「plan 参数骨架」组装：固定技术栈句 + 模块落位句 + 冻结契约句 + 测试策略句>
```

确认生成的 `plan.md` 中 `## Constitution Check` 对照 `.specify/memory/constitution.md` (`v2.0.0`) 7 条原则逐条通过。

### 第 4 步：`/speckit-tasks`（拆任务 + 人工确认停点）

```text
/speckit-tasks
```

产出 `tasks.md` 后**必须停下来做一次人工对账**（本停点同时完成 `constitution.md` 原则 IV 的测试计划审批）：
- 逐项核对 `tasks.md` 是否完整覆盖 Spec `§2 交付物表`（不漏项、不私增导出概念）；
- 核对任务顺序是否符合 Spec `§6 任务清单` 的 TDD 粒度；
- 核对 Spec `§4`、`§5` 与 `AGENTS.md` 的硬红线（分层解耦、`GraphLock`、脱敏、可逆迁移、`HHHMMX` 错误码、MCP 双端同步、防误熔断 `skip_global_cb`、零 GPL/AGPL）是否体现为任务约束。

### 第 5 步：`/speckit-analyze`（必跑，一致性检查）

```text
/speckit-analyze
```

交叉核对 `spec.md` / `plan.md` / `tasks.md` 与 `.specify/memory/constitution.md`（7 条原则）及原 PR Spec 有无违背或遗漏。

### 第 6 步：`/speckit-implement`（逐任务 TDD 执行）+ `/speckit-converge`（收尾收敛核验）

```text
/speckit-implement
```

执行期遵守四条铁律：
1. **逐任务 TDD**：按 `RED`（依 `§4` 写单测先红）→ `GREEN`（最小实现）→ `REFACTOR` 推进，每完成一个任务立刻跑 `go build ./... && go test -race -count=1 ./<当前包>/...`（前端任务同步跑 `cd web && npm run lint && npm run build`）；
2. **收敛核验（推荐）**：全部任务完成后，运行 `/speckit-converge` 交叉评估代码与 `spec.md`/`plan.md`/`tasks.md`/`constitution.md` 是否存在遗漏或偏离，若有 `CRITICAL`/`HIGH` 缺口则追加任务补齐后复跑；
3. **硬门禁全绿**：
   - `gofmt -l .`（或本篇所有新增/修改 `.go` 文件零输出）
   - `go vet ./...`
   - `go build ./...`（涉及发布二进制改动时验证 `make build`）
   - `go test -race ./...` 与 `go test -race -cover ./<涉及包>/...`（覆盖率 ≥ 80%，按 `§9` 执行）
   - `PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m`（零新增告警）
   - **Spec `§9` 自定义静态门禁**：如 `spec_06`/`spec_07` 要求的 `grep -rn "MATCH (" internal/ --exclude="*_test.go"` 仅命中 `internal/graph/neo4j.go`
   - 涉及前端 `web/` 时：`cd web && npm run lint && npm run build` 零错误
   - 涉及 PG17 迁移时：校验 `.up.sql` / `.down.sql` 可逆；具备 Docker/PG 环境时运行集成测试（无环境则在验收报告中如实标明待验证项）
4. **范围、歧义与 Git 纪律**：只做本篇交付物清单内的事，不顺手重构无关模块；实现期遇到任何歧义立即暂停人工确认；**严禁自动执行 `git add` / `git commit` / `git push`**，验收报告确认后再由用户显式决定按 `§10 可提交节点` 提交。

---

## 四、输入模板示例（以首篇 `P2_spec_01` / `V1-1A` 为例）

> 跑 `/speckit-specify` 时粘贴「spec 需求」整段（只含 WHAT/WHY）；冻结签名、SQL DDL 与文件落位留给 `/speckit-plan`。

### 4.1 `/speckit-specify` 输入示例（`P2_spec_01` / `V1-1A`）

```text
P2_spec_01（PR V1-1A）需求：Bastion & CMDB 扩展——设备人工扩展属性与 AES-256 加密 SSH 凭据管理

背景与价值：现有 NetworkDigitalTwinPlatform (main) 的设备台账全部由 SDN 控制器 FullSync 全量刷新写入，无法持久化保存设备 SSH 登录凭据关联、机房位置、责任人及自定义标签（否则下次同步即被清空覆盖）。本篇在 PostgreSQL 17 中独立沉淀加密 SSH 凭据库与设备人工扩展属性表，并在拓扑设备列表查询时自动左联合入人工扩展属性，为后续只读 SSH 网关（spec_02）、WebSSH 终端（spec_04）与手动 CMDB 扩展（spec_16）奠定安全数据基座。

用户/调用方场景：
1. 运维管理员通过 API 创建、查询、更新与删除 SSH 凭据（支持密码与私钥两种认证方式、READ_ONLY/READ_WRITE 权限级别），所有凭据密钥以 AES-256-GCM 密文落盘，查询接口与日志绝不暴露明文或密文，仅返回 has_secret 标识；
2. 运维人员为设备维护机房位置、责任团队、管理 IP 覆盖值、自定义标签及绑定的 SSH 凭据；无论入口传入带 `device:` 前缀还是裸序列号，系统统一归一化为去前缀的 `device_uid` 消除歧义；
3. 当管理员误删仍被设备绑定的凭据时，未携带 force=true 时系统拒绝删除并返回明确业务错误码；更新凭据且未传入新密钥时自动保留原密文；
4. 控制器执行 FullSync 清空重写图拓扑后，查询拓扑设备列表时仍自动合入 PG17 中的设备人工扩展属性（`_ext`），人工数据绝不因同步丢失。

功能需求：
- FR1：提供 32 字节密钥驱动的 AES-256-GCM 加解密工具（随机 Nonce、防篡改）以及全局统一的 `device_uid` 归一化规则；
- FR2：在 PG17 中持久化 SSH 凭据与设备人工扩展属性（支持幂等 Upsert、JSONB 自定义标签默认 `{}` 非 `null`），并提供内存 Mock 实现以支撑纯内存单测；
- FR3：暴露凭据 CRUD 与设备扩展属性读写 REST API，统一响应信封与 `MM=06` 错误码，并实现强制脱敏与被引用删除保护；
- FR4：服务启动时校验 Bastion AES 密钥配置（支持环境变量 `BASTION_AES_KEY`），拓扑设备分页查询自动批量合入 `_ext` 扩展属性。

明确不做（边界）：本篇不包含 SSH 建连、连接池与只读命令执行（留给 spec_02），不包含华为 VRPv8 CLI 解析（留给 spec_03），不包含 WebSSH 终端（留给 spec_04），不包含手动新增非控制器设备（留给 V3 spec_16）。

验收标准：以 changelog/v5/spec/v1/P2_spec_01_device_ext_and_ssh_credentials.md §8/§9 为准：gofmt/go vet/go build/go test -race/golangci-lint 全绿，pkg/crypto 与新增 handler 覆盖率 ≥ 80%，000022 迁移 up/down 可逆，凭据接口零密钥泄漏，全量依赖零 GPL/AGPL。

依赖与假设：前置依赖 P2_spec_07（Wave 1 图引擎底座，迁移号承接 spec_05 的 000021）；下游消费者为 spec_02、spec_04、spec_13、spec_16、spec_19；所有单测基于纯内存/Mock 独立运行，PG 集成测试在有数据库环境时执行。
```

### 4.2 `/speckit-plan` 参数骨架（组装时替换尖括号内容）

```text
技术栈：Go 1.26.1（仓库根目录，module gitlab.com/pml/network-digital-twin，CGO_ENABLED=0 静态编译）+ Gin v1.12 + PostgreSQL 17（jackc/pgx/v5 pgxpool + golang-migrate/migrate/v4 可逆 up/down 迁移）+ 图引擎（GraphDB 强类型接口：PGMemoryGraph / Neo4j 双驱动兼容，逻辑多 DB 隔离）+ YAML Schema Registry（ontology/*.yaml，gopkg.in/yaml.v3）+ EventBus（Channel / IBM sarama Kafka）+ Streamable HTTP MCP（/mcp/*path，modelcontextprotocol/go-sdk）+ Viper + log/slog + OpenTelemetry / Prometheus + Swagger（swaggo）；前端（如涉及）采用 web/ 下的 React 19 + TypeScript 6 + Vite 8 + Ant Design 6 + Cytoscape + Three.js + Zustand + oxlint（构建产物经 internal/webfs 嵌入）。严禁引入任何 GPL / AGPL 协议代码或依赖；严禁全局变量与 init()，所有依赖经 NewXxx(...) 构造函数与接口注入。

模块落位：<从 Spec §2 交付物表逐行映射「交付物 → 仓库真实路径」，标明层级职责与边界红线；例如 spec_01：internal/repository/migrations/000022_device_ext_and_ssh_creds.{up,down}.sql、pkg/crypto/aes.go + pkg/utils/uri.go、internal/repository/bastion_repo.go、internal/config/config.go + configs/config.yaml、internal/api/handlers/device_ext.go + internal/api/handlers/auth_helper.go + internal/api/server.go、internal/api/response/response.go（MM=06）、internal/service/analysis_service.go + cmd/server/main.go>。

冻结契约逐字对齐 <Spec 路径> §4（导出接口与函数签名、Ontology URI 模板、`/api/v1/...` 路由与鉴权、MCP 工具双端注册与 `/mcp/*path` 鉴权、`internal/api/response` 统一信封与 6 位 HHHMMX 错误码、外部 5xx `skip_global_cb` 防误熔断、PG17 `$1,$2` 参数化 SQL 与 `ON CONFLICT` 契约），引用条目使用 Spec 原文命名不自造同义词。

测试策略按 <Spec 路径> §8 执行：<测试文件与核心断言清单>；采用同包 `*_test.go` 表驱动测试与 Mock 接口隔离；PG 集成测试使用 testcontainers 或受控测试库并验证 up/down 可逆迁移。完成标准为仓库根目录 `gofmt -l .` 零输出、`go vet ./...`、`go build ./...`、`go test -race ./...`、`PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m` 及 Spec §9 自定义静态扫描全绿，新增核心包覆盖率 ≥ 80%（若 §9 有更高要求如 ≥ 85% 按 §9 执行）；涉及前端时 `cd web && npm run lint && npm run build` 全绿。
```

---

## 五、20 篇 PR Spec 推进路线与注意事项

1. **按 `changelog/v5/spec/README.md` 方案 A（Wave 1 ~ Wave 5）顺序逐阶段推进（零依赖倒置 + 迁移号 `000021~000029` 严格递增）**：
   - **Wave 1 — PG17 + 内存图底座去 Neo4j（3 篇）**：`spec_05` (`V1-2A`, `000021`) → `spec_06` (`V1-2B`) / `spec_07` (`V1-2C`)
   - **Wave 2 — SSH 受控网关 & WebSSH（4 篇）**：`spec_01` (`V1-1A`, `000022`) → `spec_02` (`V1-1B`, `000023`) → 并行 `spec_03` (`V1-1C`) / `spec_04` (`V1-1D`)
   - **Wave 3 — 告警治理 + 四层网业 + Influx 模板（5 篇）**：`spec_08` (`V1-3A`, `000024`) → `spec_09` (`V1-3B`)；`spec_10` (`V1-4A`, `000025`) → `spec_11` (`V1-4B`)；`spec_12` (`V1-4C`，依赖 `spec_02` 的 `skip_global_cb` 与 `MCPOption`)
   - **Wave 4 — V2 告警处理器治理体系（3 篇）**：`spec_13` (`V2-1A`, `000026`) → `spec_14` (`V2-1B`, `000027`) → `spec_15` (`V2-1C`)
   - **Wave 5 — V3 手动 CMDB / 多模式拓扑 / 自动备份 / 解耦控制器 / 自监控（5 篇）**：`spec_16` (`V3-1A`, `000028`) → `spec_17` (`V3-1B`) / `spec_18` (`V3-1C`) → `spec_19` (`V3-1D`) → `spec_20` (`V3-1E`, `000029`)
2. **PG17 迁移编号合入铁律**：
   - `golang-migrate/migrate/v4` 严格要求已执行数据库的迁移版本号**单调递增**。方案 A 已将全部 9 个迁移按 `000021(spec_05) → 000022(spec_01) → 000023(spec_02) → 000024(spec_08) → 000025(spec_10) → 000026(spec_13) → 000027(spec_14) → 000028(spec_16) → 000029(spec_20)` 顺排；若未来需打破 Wave 顺序提前合入含迁移的 PR，必须在合入前与人工确认并顺延调整编号。
3. **每完成一篇及时更新看板与文档**：验收通过并由用户确认后，按 Spec `§7` 同步更新 `CLAUDE.md` / `AGENTS.md`、Swagger 注解及 [changelog/v5/spec/README.md](../changelog/v5/spec/README.md) 看板勾选状态 `[ ]` → `[x]`。
4. **不产码文档不走本流程**：`docs/*.md`、`changelog/v1~v4/*`、`changelog/RDP.md`、`changelog/v5/spec/README.md` 与 `spec-template.md` 均属上位设计、提案归档或排期总盘，只作契约溯源与引用，不直接喂给 `/spec-dev`。
5. **常用快捷指令**：
   ```text
   /spec-dev changelog/v5/spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md
   ```
