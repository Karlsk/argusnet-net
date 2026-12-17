# Implementation Plan: 手工 CMDB 与原子全量同步

**Branch** `codex/011-p2-spec16-manual-cmdb` · 2026-12-17 · [需求](spec.md) · [冻结规范](../../changelog/v5/spec/v3/P2_spec_16_manual_cmdb_device_and_batch_import.md)

## Summary

V3-1A 以独立台账提供人工录入和批量导入，统一资产页维护扩展与凭据。以 Q1–Q10 为已核准补充，唯一新增的跨驱动方法为 ReplaceGraph。原 PR Spec 保持原文。任务已审核，已执行 analyze、实现及收敛检查。

## Technical Context

- Go 1.26.1，gitlab.com/pml/network-digital-twin，Gin 1.12、pgx/v5、golang-migrate、PostgreSQL 17、PGMemoryGraph 与 Neo4j、YAML Registry、slog、Swagger。生产静态构建 CGO_ENABLED=0，竞态测试使用支持 race 的工具链。
- Web 服务及嵌入式 SPA 使用 React 19、TypeScript 6、Vite 8、Ant Design 6、现有 HTTP 客户端、oxlint。保持现有 EventBus、MCP、鉴权、指标、追踪和终端边界。无新三方依赖。
- 沿用宪章目标，全量 1000 节点小于 30 秒。单次导入上限 2000，按 URI 建索引线性融合，不逐行扫描全图。测试使用同包表驱动、Mock、纯内存、httptest、PG17 容器及隔离 Neo4j。
- 基线 2908af7。全仓 build 和 race 通过，前端 lint 通过且已有 15 条 warning，build 通过并有体积提示。Docker 未连通，真实数据库验证未执行。graph 86.6%、service 31.4%、repository 39.2%、api 67.3%、handlers 62.3%、response 100%。不得回退，新增及修改核心包按宪章 ≥80% 验收，较高基线继续保持。低基线包单列差距，不能用增量覆盖率替代整包结果，出现超范围补测需求先停审。

## Constitution Check

| v2.0.0 原则 | 设计前与设计后检查 |
|---|---|
| I 分层 | 手工数据也走 Resource → Normalize → Assemble；去重在 Service，图层仅操作强类型图 |
| II 注入 | 沿用构造器和 SyncOption、HandlerDeps，独立窄接口，不改 GraphDB，无全局状态和 init |
| III 本体 | 仅扩设备类型枚举，稳定键和模板不变 |
| IV TDD | tasks 需人工审批，逐项 RED → GREEN → 重构。存量断言迁移须保留等价故障注入与增强验证 |
| V 并发 | 锁外采集与凭据同步，共享锁保护发布，所有锁 defer 释放，外部失败遵循 skip_global_cb |
| VI 存储与响应 | 000024 可逆，参数化，双驱动按逻辑库隔离，标准信封及三项冻结码，CSV 下载流例外 |
| VII 安全 | 认证、脱敏、AES-256-GCM、终端隔离、禁止 GPL/AGPL，凭据只引用 ID |

设计两次对照均无未批准的架构例外。验收时 Docker 已可用，PG17 和 Neo4j 集成测试通过。整包竞态覆盖率为 repository 87.4%、service 80.4%、api 91.5%、handlers 81.5%、graph 87.1%、response 100%、controller 84.1%。

## Project Structure

### Documentation (this feature)

[研究记录](research.md) · [数据模型](data-model.md) · [接口对照](contracts/cmdb.md) · [验证指南](quickstart.md) · [任务清单](tasks.md)

### Source Code (repository root)

| §2 | 位置与责任 |
|---|---|
| 1 | internal/repository/migrations/000024_manual_cmdb_devices.{up,down}.sql、ontology/device.yaml，台账与枚举 |
| 2 | internal/repository/manual_cmdb_repo.go，五项仓储方法，单事务批量写入 |
| 3 | internal/service/cmdb_import_service.go、internal/service/sync_service.go，解析、提交、注入与全量融合。按职责拆私有辅助文件 |
| 4 | internal/api/handlers/manual_cmdb.go、internal/api/response/response.go、internal/api/server.go、cmd/server/main.go，六端点、错误码、依赖装配。PG 迁移早于图初始化 |
| 5 | web/src/pages/DeviceAssets.tsx、web/src/components/DeviceBatchImportModal.tsx、web/src/api/cmdb.ts、web/src/App.tsx、web/src/components/Layout/AppLayout.tsx，复用 web/src/api/bastion.ts |
| Q2/Q6 | internal/graph/pg_memory.go、internal/graph/pg_memory_store.go、internal/graph/neo4j.go 及私有辅助文件，独立图替换与兼容性测试 |

## Complexity Tracking

按 [研究记录](research.md) 处理锁外采集产生的并发窗口，以及跨存储失败补偿。保持原有快照加载。控制器 → 手工合并 → Assemble → 未来业务 → 未来锁定图层 → ReplaceGraph。后两项仅标明位置，不增加空实现、配置、表或工具。看板顺序为 16 → 17，随后 08 的 000025 先于 10 的 000026。

## 已确认的 Q7、Q8

internal/connector/controller/controller.go 上报 VPN、ISIS、BGP 等部分采集失败，禁止发布残图，Connector 接口不变。纯人工删除在台账事务中清除 device_ext_attrs 及绑定，保留 ssh_credentials 与审计，双源保留扩展。验证子采集失败及同 UID 重建不会继承旧绑定。

## 验收范围追加（人工确认 A）

- Q9 允许补测既有 repository、service、api、handlers 至整包 80%，修正 7 个 PG 用例缺少非空 JSON 的测试数据。基线 2908af7 独立复现相同失败，保持数据库约束。
- Q10 Swagger 沿用全局 BasePath /api/v1，六条 CMDB 注解相对该前缀，生成时解析内部及依赖模型。实际 HTTP 路径不变。
