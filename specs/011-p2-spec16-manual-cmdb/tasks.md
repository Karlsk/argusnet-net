# Tasks: V3-1A 手工 CMDB 与批量导入

**输入** [需求与十项确认](spec.md) · [计划](plan.md) · [模型](data-model.md) · [契约](contracts/cmdb.md) · [研究](research.md) · [验收步骤](quickstart.md)

**状态** 任务已人工审核，已执行 speckit-analyze。每组测试先运行并记录预期 RED，随后 GREEN 和重构。Go 实现任务逐项执行 go build ./... 和 go test -race -count=1 对应包。每个前端实现任务在 web 运行 npm run lint 和 npm run build。路径相对仓库根。仅 [P] 表示同一阶段可独立并行。

## Phase 1 · Setup

- [X] T001 对照 changelog/v5/spec/v3/P2_spec_16_manual_cmdb_device_and_batch_import.md 和 specs/011-p2-spec16-manual-cmdb/plan.md，复查分支、000024 空闲、三错误码、Go/前端依赖、Docker、存量告警及覆盖率；禁止新增 GPL/AGPL 和未批准依赖。
- [X] T002 核对 internal/graph/pg_memory_integration_test.go 的 21→20→21 与最新迁移路径，记录容器实测或明确环境限制；保持存量断言，独立验证 000024。

## Phase 2 · Foundational 基础能力（原 T1、T2）

- [X] T003 [P] 在 internal/repository/manual_cmdb_repo_test.go 和 internal/repository/manual_cmdb_integration_test.go 先测 CRUD、筛选总数、来源、创建信息、唯一冲突、JSON 非空、批次计数和整批回滚，独立测试 23→24→23→24 与索引。
- [X] T004 [P] 在 internal/service/cmdb_import_service_test.go 先测五类设备、本体 URI、同名异键、控制器 name 与真实序列号不同、凭据自定义 UID 映射、空值、121/122 字符、IP、重复前缀和身份不可变。
- [X] T005 完整创建可逆迁移，字段约束同时引用 T006 的 data-model.md 后八项。按 data-model.md 的 ManualCMDBDevice.id、ManualCMDBDevice.device_uri、ManualCMDBDevice.serial_number、ManualCMDBDevice.hostname、ManualCMDBDevice.management_ip、ManualCMDBDevice.vendor、ManualCMDBDevice.model、ManualCMDBDevice.device_type、ManualCMDBDevice.os_version 编写 internal/repository/migrations/000024_manual_cmdb_devices.up.sql 和 internal/repository/migrations/000024_manual_cmdb_devices.down.sql，并在 ontology/device.yaml 仅扩展枚举。
- [X] T006 核验 T005 的来源、锁、审计、索引及默认值，在 internal/repository/manual_cmdb_repo.go 实现模型、过滤和五方法 PG 仓储 ManualCMDBRepository（List、GetByURI、Upsert、BatchUpsert、Delete），依据 data-model.md 的 ManualCMDBDevice.source_mode、ManualCMDBDevice.is_manual_locked、ManualCMDBDevice.locked_fields、ManualCMDBDevice.extra_props_jsonb、ManualCMDBDevice.created_by、ManualCMDBDevice.created_at、ManualCMDBDevice.updated_at。参数化单事务 BatchUpsert，ON CONFLICT (device_uri) DO UPDATE，验证 T003。
- [X] T007 在 internal/service/cmdb_import_service_test.go 先测 BOM、CSV/JSON、五行两错的行号和字段、缺列、恶意保留字段、2000/2001、重复 UID、预检零写入和未授权覆盖冲突。
- [X] T008 在 internal/service/cmdb_import_service.go 实现 CMDBImportService 的共享字段校验、ParseAndValidateCSV、内部 JSON 解析、BatchImportPreview 与 RowErrors；按 data-model.md 的 ManualCMDBDevice.serial_number、ManualCMDBDevice.management_ip、ManualCMDBDevice.device_type、ManualCMDBDevice.locked_fields 校验并调用既有规范化流程，验证 T004、T007。

**检查点** 数据与预检独立可测，尚未开放写路由。

## Phase 3 · US2 全量同步保护（P1，原 T3 与 Q2/Q6）

**独立验证** 通过模拟台账和连接器验证 SC-002、SC-004，无需页面或真实控制器。

- [X] T009 [P] [US2] 在 internal/graph/pg_memory_test.go 和 internal/graph/pg_memory_integration_test.go 先测 ReplaceGraph 成功清理旧节点、边、多标签索引，空图替换、PG 回滚、重启一致及隔离其他逻辑库。
- [X] T010 [P] [US2] 在 internal/graph/neo4j_replace_test.go 和 internal/graph/neo4j_replace_integration_test.go 先测同事务清理、节点或关系批次出错、取消、回滚、关系属性保真、逻辑库隔离及原 BulkCreate 兼容。
- [X] T011 [P] [US2] 在 internal/service/sync_service_test.go、internal/service/testhelper_test.go 处理原用例，超长测试文件按职责拆分并保留全部场景，迁移旧 FullSync 调用断言，保留清理和写入故障传播、锁释放、空注册表和互斥验证。断言一次 ReplaceGraph、零外部 ClearDB、缺少能力安全失败；原 BulkCreate 和快照回归保持有效。
- [X] T012 [US2] 在 internal/connector/controller/controller_test.go 注入 VPN 单侧及 ISIS、BGP 单设备失败。 在 internal/service/sync_service_test.go 先测 2+1=3、同 URI 去重、来源、默认锁与字段锁、管理地址锁定且 status 更新、纯手工环境、控制器失败与普通 mock 容错、手工读取/规范化/组装失败保留旧图。
- [X] T013 [US2] 在 internal/service/sync_cmdb_concurrency_test.go 用通道屏障测试慢采集时读可用、并发全量串行、增量/Restore/手工变更不被覆盖、失败无成功快照、凭据和配置副作用、锁外 spec04b 调用。
- [X] T014 [P] [US2] 在 internal/graph/pg_memory.go 复用 internal/graph/pg_memory_store.go 的 pgBulkCreate，实现独立 ReplaceGraph；新 memDB 预构索引，PG 提交后整体换入并维护 LRU，失败保留旧图。
- [X] T015 [P] [US2] 在 internal/graph/neo4j.go 实现独立 ReplaceGraph，限定 $_db 的单写事务，消费并校验批次结果，失败回滚。将既有超长文件中的非查询辅助按职责拆分以遵守 800 行上限，分组和事务辅助可拆至 internal/graph/neo4j_replace.go，原始 Cypher 只留在 neo4j.go，原 GraphDB 和快照调用不变。
- [X] T016 [US2] 在 internal/service/sync_service.go 通过 WithManualCMDBRepository 和私有替换接口注入依赖；在 internal/service/sync_cmdb.go 实现 Normalizer 后按稳定 URI 合并、复制锁定值、去重、保留来源与关系，按 data-model.md 的 ManualCMDBDevice.device_uri、ManualCMDBDevice.source_mode、ManualCMDBDevice.is_manual_locked、ManualCMDBDevice.locked_fields 处理。
- [X] T017 [US2] 在 internal/connector/controller/controller.go 传播部分采集错误，保留 Connector 签名。 在 internal/service/sync_service.go 和 internal/service/sync_cmdb.go 实现实例内串行、锁外采集、共享 GraphLock 写锁加 defer、旧结果检测、最新台账合并、Assemble 和单次 ReplaceGraph。按 research.md 处理失败与锁外副作用，依次标明未来 spec10、spec17 位置，不实现两篇功能。
- [X] T018 [US2] 在 internal/snapshot/manager.go、internal/service/sync_service_test.go 对照运行快照加载、恢复、04b 凭据及双驱动回归，验证失败旧图完整且无死锁，不修改快照契约。

## Phase 4 · US1 单台纳管和凭据（P1，原 T4、T5 单台部分）

**独立验证** 以空台账及一台控制器设备测试 SC-001、删除与人工绑定，批量入口无需启用。

- [X] T019 [P] [US1] 在 internal/service/cmdb_device_test.go 先测融合列表去重分页、三来源、单台实时写图、双源撤锁和删除、纯人工删除扩展与绑定且保留凭据实体和审计、拒绝删除控制器，以及台账、图和扩展失败的前像恢复。
- [X] T020 [P] [US1] 在 internal/api/handlers/manual_cmdb_test.go 先测四个 CRUD 端点、认证上下文、UID 编码、三冻结码、凭据 ID 校验、脱敏和 POST 后立即 GetNodeByURI 命中。
- [X] T021 [P] [US1] 在 internal/repository/bastion_repo_test.go、internal/service/sync_credential_cmdb_test.go 先测 PG 与内存人工绑定并发保护、更换、解绑后首次自动补绑及保留人工 updated_by 时再次轮换跳过、CredentialsSkippedManual 计数、控制器不建手工行、扩展值不丢及敏感值不泄露。
- [X] T022 [US1] 在 internal/service/cmdb_device.go 配合 internal/repository/manual_cmdb_repo.go 在纯人工删除事务内清除扩展和绑定，双源保留。实现融合视图、手工写入、更新和按来源删除，读写共享锁并 defer 释放，手工 Resource 走 Normalize 和 Assemble 后实时 Upsert；按 research.md 恢复控制器原值、保留关联和扩展，跨存储失败执行补偿并报告错误。
- [X] T023 [US1] 在 internal/service/cmdb_device.go 复用 BastionRepo，校验现有凭据 ID，绑定使用去前缀 UID 和认证操作人。验证 internal/repository/bastion_repo.go 既有条件更新及内存互斥，不引入归属列、明文或新 SSH 通道。
- [X] T024 [US1] 在 internal/api/response/response.go 登记 CodeManualCMDBBadRequest 400065、CodeManualCMDBNotFound 404065、CodeManualCMDBConflict 409065；在 internal/api/handlers/manual_cmdb.go 实现 CRUD、currentUsername(c)、utils.NormalizeDeviceUID、统一响应与 Swagger 注解，禁止 Handler 编排业务。
- [X] T025 [US1] 在 cmd/server/main.go、internal/api/server.go 接入 PG 仓储、SyncOption、HandlerDeps.ManualCMDBRepo、BastionRepo、GraphDB、同一 GraphLock 和服务，挂载 contracts/cmdb.md 四个 CRUD 端点。保持迁移早于图初始化、认证和 MCP 装配，外部 5xx 按规则标记 skip_global_cb。
- [X] T026 [US1] 按 specs/011-p2-spec16-manual-cmdb/quickstart.md 场景 2–4 先记录页面验证预期；在 web/src/api/cmdb.ts、web/src/pages/DeviceAssets.tsx 实现列表、来源过滤、表单、锁定和删除。复用 web/src/api/bastion.ts 读取完整扩展、选择、更换和明确解绑，两类设备均支持，控制器基础信息只读。
- [X] T027 [US1] 在 web/src/App.tsx 和 web/src/components/Layout/AppLayout.tsx 接入 /cmdb/devices，验证登录、加载、空态、错误恢复、手工创建、控制器绑定与再次同步。

## Phase 5 · US3 批量导入（P2，原 T2 提交编排和 T4、T5 批量部分）

**独立验证** 使用五行文件和模拟仓储验证 SC-003，无控制器也可执行。

- [X] T028 [P] [US3] 在 internal/service/cmdb_import_service_test.go 先测确认重校验、预览后竞争、overwrite=true 仅人工、批内重复、单事务回滚、写图失败补偿、计数和零凭据写入。
- [X] T029 [P] [US3] 在 internal/api/handlers/manual_cmdb_test.go 先测模板下载、multipart CSV 与 JSON、dry_run=true、RowErrors、400065/409065 及导入鉴权。
- [X] T030 [US3] 在 internal/service/cmdb_import_service.go 实现冻结 CommitImport、BatchImportResult 及内部覆盖策略，复用共享锁和补偿流程，参数化单事务批写，更新图后返回计数。
- [X] T031 [US3] 在 internal/api/handlers/manual_cmdb.go、internal/api/server.go 注册 GET /api/v1/cmdb/devices/import-template 和 POST /api/v1/cmdb/devices/import，验证静态路由与 UID 路径兼容，补齐 Swagger。
- [X] T032 [US3] 依据 specs/011-p2-spec16-manual-cmdb/quickstart.md 场景 5 先写验收输入；在 web/src/api/cmdb.ts、web/src/components/DeviceBatchImportModal.tsx、web/src/pages/DeviceAssets.tsx 完成模板、上传、预检、行错误高亮、显式覆盖与确认、结果刷新及失败重试。

## Phase 6 · 收尾

- [X] T033 按 specs/011-p2-spec16-manual-cmdb/quickstart.md 执行全量硬门禁与 §9 命令，对比 plan.md 覆盖率，核验 PG17 正反迁移、Neo4j 事务、前端操作和原始 Cypher 扫描，未实测项单列，禁止降阈值。
- [X] T034 检查零新增业务 Cypher、AES-256-GCM 和秘密不入响应日志，对照 internal/mcp/registry.go、internal/api/handlers/mcp.go 和 internal/api/server.go 核验工具清单未变、鉴权、凭据脱敏、SSH 池隔离和熔断。核对 go.mod、web/package.json 许可与依赖差异。
- [X] T035 在验收满足后同步 AGENTS.md、CLAUDE.md、changelog/v5/spec/README.md 的 V3-1A 状态并标注未提交；核验 internal/api/handlers/manual_cmdb.go 六条 @Router。按 §7–§10 输出对账、测试证据、风险和人工项，仅给建议提交信息。

## Dependencies & Execution Order

T001–T002 → T003–T008 → US2 → US1 → US3 → T033–T035。两项 P1 中先验证同步保护，避免资产写入口早于安全替换上线。T005 一次写齐所有列、索引和回滚脚本，T006 验证仓储映射。T008 完成输入预检，T030 复用已验证的实时写图与补偿。

## Parallel Examples

- US2 的 T009、T010、T011 可并行编写，测试红灯确认后 T014 与 T015 可并行。
- US1 的 T019、T020、T021 彼此独立。
- US3 的 T028 与 T029 使用不同测试文件，可并行。

## Implementation Strategy

首个可演示版本包括 US2 的安全同步和 US1 的单台闭环，随后交付 US3。一次仅实施 Spec16。任何额外导出、共享契约变化或新歧义均停审。全程禁自动暂存、提交、合并、推送和代理上下文钩子。

## Phase 7: Convergence

- [X] T036 CRITICAL 补 internal/repository/manual_cmdb_repo_test.go、internal/api/server_cmdb_test.go、internal/graph/neo4j_replace_test.go 的仓储、路由及事务用例，复核基线与整包门槛 per Constitution IV
- [X] T037 CRITICAL 在 internal/service/sync_cmdb.go 和 internal/api/handlers/{sync,manual_cmdb}.go 传播并识别外部错误，测试 skip_global_cb 与脱敏 per Constitution V
- [X] T038 在 internal/repository/manual_cmdb_repo.go 及 manual_cmdb_integration_test.go 验证仅绑定 ID 不清空已有扩展 per FR-007
- [X] T039 在 internal/service/cmdb_import_service_test.go 验证 2000 条有效记录提交及 web/src/pages/DeviceAssets.tsx 交互 per SC-003

## 验收补充（已确认范围）

- [X] T040 修正 connector 与 schema version 集成测试数据，复跑 PG17 和双驱动。
- [X] T041 修正 Swagger 生成参数并按 BasePath 校验六条接口。
- [X] T042 对 repository、service、api、handlers 补测并核验整包覆盖率。
