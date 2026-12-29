# P2 | ArgusNet 研发 Spec 总盘与 PR DAG 排期看板（V1 / V2 / V3）

> **基线代码库**：`git@172.17.3.52:pml-ai/NetworkDigitalTwinPlatform.git` (`main` 分支)  
> **拆分粒度**：每篇 Spec 严格控制在 **`0.5 ~ 1.5 人天`**，对应 1 个独立可测试、可合入的原子 PR。  
> **格式规范**：所有 Spec 严格遵循 [spec-template.md](./spec-template.md) 10 节检查点结构，可直接进入 `/spec-dev` 开发流（执行指南见 [docs/spec-kit-execution-guide.md](../../../docs/spec-kit-execution-guide.md)）。  
> **规范对齐**：[AGENTS.md](../../../AGENTS.md) (`v2.0.0`) | [CLAUDE.md](../../../CLAUDE.md) (`v2.0.0`) | [constitution.md](../../../.specify/memory/constitution.md) (`v2.0.0`)

---

## 1. 修正后的依赖 DAG 与 Wave 实施路径（方案 1：图底座前置 + 浏览器闭环前置 + 迁移号 `000021~000031` 严格递增）

```mermaid
flowchart LR
    subgraph W1["Wave 1 (V1 Step 1): PG17 + 内存图底座去 Neo4j (000021)"]
        S05["05 (000021) GraphDB强类型与PGMemoryGraph"] --> S06["06 快照与Batfish去Cypher"]
        S05 --> S07["07 分析服务与爆炸半径去Cypher"]
    end

    subgraph W2["Wave 2 (V1 Step 2): SSH受控网关 & WebSSH & FullSync凭据 (000022~000023)"]
        S01["01 (000022) 扩展属性与AES凭据"] --> S02["02 (000023) AI SSH池/白名单/skip_global_cb"]
        S02 --> S03["03 华为VRPv8解析器"]
        S02 --> S04["04 WebSSH与.cast录像及凭据审计页"]
        S04 --> S04C["04c WebSSH回显命令提取与.cast.gz压缩配额"]
        S01 --> S04B["04b FullSync同步控制器设备SSH凭据"]
    end

    subgraph W3["Wave 3 (前置浏览器全闭环): 手动CMDB与拓扑画布 (000024)"]
        S16["16 (000024) 手动CMDB与批量导入"] --> S17["17 拓扑JSON导入与手动画布"]
    end

    subgraph W4["Wave 4 (V1 Step 3~4): 告警防抖静默 / 四层网业 / Influx模板 (000027~000028)"]
        S08["08 (000027) 震荡防抖与维护静默"] --> S09["09 IncidentHandler与外发P4"]
        S10["10 (000028) VPN_AC与客户业务本体"] --> S11["11 VPN正向与端口反向查询"]
        S12["12 InfluxDB骨干语义模板"]
    end

    subgraph W5["Wave 5 (V2): 告警处理器治理体系 (000029~000030)"]
        S13["13 (000029) 动态路由规则配置"] --> S14["14 (000030) PG17 Outbox重试与DLQ"] --> S15["15 IM通知与分发审计"]
    end

    subgraph W6["Wave 6 (V3 收官): 自动备份 / 解耦控制器 / 自监控 (000031)"]
        S18["18 配置变更自动备份闭环"]
        S19["19 解耦控制器LLDP/SNMP"] --> S20["20 (000031) 主动采集阈值与自监控"]
    end

    S07 --> S01
    S05 --> S02
    S01 --> S16
    S07 --> S16
    S07 --> S17
    S07 --> S08
    S05 --> S09
    S07 --> S10
    S02 --> S12
    S01 --> S13
    S09 --> S13
    S02 --> S18
    S08 --> S18
    S09 --> S18
    S02 --> S19
    S03 --> S19
    S16 --> S19
    S17 --> S19
    S02 --> S20
    S08 --> S20
    S14 --> S20
```

> **合入顺序铁律（PG17 迁移号单调递增）**：本看板已按**方案 1**理顺全部 PG17 迁移号（`000021` → `000031`），并将仅依赖已完成底座（`spec_01` + `spec_07`）的手工 CMDB（`spec_16`）与手动画布（`spec_17`）前置至 Wave 3，最快打通纯浏览器全闭环（`spec_04` 凭据/WebSSH/审计录像 → `spec_16` 手工录设备与批量导入 → `spec_17` 拓扑画布编辑）。执行时务必按 **Wave 1 (`05→06/07`) → Wave 2 (`01→02→04/03/04b`) → Wave 3 (`16→17`) → Wave 4 (`08→09`, `10→11`, `12`) → Wave 5 (`13→14→15`) → Wave 6 (`18/19→20`)** 顺序合入主干，确保 `golang-migrate` 零跳号、零乱序。

> **迁移号顺延说明（2026-12-28 确认）**：审计项 04c-1（WebSSH 命令摘要被 `VARCHAR(1024)` 列宽截断）用补充迁移 `000025` 放宽 `ssh_exec_audits.command_text`，后续规划号整体顺延一位（`08` → `000026`、`10` → `000027`、`13` → `000028`、`14` → `000029`、`20` → `000030`）。审计项 04b-2 又用补充迁移 `000026` 重命名自动同步的凭据，后续规划号再顺延一位（`08` → `000027`、`10` → `000028`、`13` → `000029`、`14` → `000030`、`20` → `000031`）。各篇已冻结的 Spec 正文里的迁移号不作改动；开发每篇时以**仓库当前最大迁移号 + 1** 为准。

---

## 2. 全量 Spec 排期看板（22 篇，合计 ~26.5 人天）

### 2.1 V1（MVP 闭环核心 — 14 篇，约 15.5 人天）

| 状态 | 建议顺序 | 篇号 | PR 编号 | 迁移号 | Spec 文件 | 预估工时 | 前置依赖 |
| :---: | :---: | :---: | :---: | :---: | :--- | :---: | :--- |
| `[x]` | W1-1 | 05 | `V1-2A` | `000021` | [P2_spec_05_graphdb_typed_interface_and_pg_store.md](./v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md) | 1.5 人天 | 无（全平台图引擎底座首篇） |
| `[x]` | W1-2 | 06 | `V1-2B` | — | [P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md](./v1/P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md) | 1.0 人天 | `spec_05` |
| `[x]` | W1-3 | 07 | `V1-2C` | — | [P2_spec_07_migrate_analysis_and_impact_engine.md](./v1/P2_spec_07_migrate_analysis_and_impact_engine.md) | 1.0 人天 | `spec_05`（建议在 `spec_06` 后完成彻底去 Neo4j） |
| `[x]` | W2-1 | 01 | `V1-1A` | `000022` | [P2_spec_01_device_ext_and_ssh_credentials.md](./v1/P2_spec_01_device_ext_and_ssh_credentials.md) | 1.0 人天 | `spec_07`（共享 `QueryTopologyPaged` 且迁移号承接 `000021`） |
| `[x]` | W2-2 | 02 | `V1-1B` | `000023` | [P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md](./v1/P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md) | 1.5 人天 | `spec_01`, `spec_05` |
| `[x]` | W2-3 | 04 | `V1-1D` | — | [P2_spec_04_webssh_terminal_and_cast_audit.md](./v1/P2_spec_04_webssh_terminal_and_cast_audit.md) | 1.5 人天 | `spec_02`（可优先于 `03`/`04b` 实施，最快打通浏览器 WebSSH/凭据/审计页） |
| `[ ]` | W2-4 | 03 | `V1-1C` | — | [P2_spec_03_huawei_vrpv8_cli_json_parser.md](./v1/P2_spec_03_huawei_vrpv8_cli_json_parser.md) | 1.0 人天 | `spec_02` |
| `[x]` | W2-5 | 04b | `V1-1E` | — | [P2_spec_04b_fullsync_device_credential_sync.md](./v1/P2_spec_04b_fullsync_device_credential_sync.md) | 0.5 人天 | `spec_01`（复用 `000022` 表与 `pkg/crypto`，0 新迁移） |
| `[x]` | W2-6 | 04c | `V1-1F` | — | [P2_spec_04c_webssh_cmd_parser_and_cast_storage.md](./v1/P2_spec_04c_webssh_cmd_parser_and_cast_storage.md) | 0.5 人天 | `spec_04`（PTY 回显命令提取 + `.cast.gz` 压缩 + 磁盘配额，0 新迁移；审计项 04c-1 另以补充迁移 `000025` 放宽 `command_text` 列） |
| `[ ]` | W4-1 | 08 | `V1-3A` | `000027` | [P2_spec_08_alert_flapping_and_maintenance_window.md](./v1/P2_spec_08_alert_flapping_and_maintenance_window.md) | 1.5 人天 | `spec_07`, `spec_16`（按迁移号承接 `000026`） |
| `[ ]` | W4-2 | 09 | `V1-3B` | — | [P2_spec_09_incident_handler_interface_and_p4_webhook.md](./v1/P2_spec_09_incident_handler_interface_and_p4_webhook.md) | 1.0 人天 | `spec_05`, `spec_08` |
| `[ ]` | W4-3 | 10 | `V1-4A` | `000028` | [P2_spec_10_vpn_ac_and_biz_service_ontology.md](./v1/P2_spec_10_vpn_ac_and_biz_service_ontology.md) | 1.5 人天 | `spec_07`, `spec_08`（按迁移号承接 `000027`） |
| `[ ]` | W4-4 | 11 | `V1-4B` | — | [P2_spec_11_vpn_forward_and_port_reverse_impact.md](./v1/P2_spec_11_vpn_forward_and_port_reverse_impact.md) | 1.0 人天 | `spec_10` |
| `[ ]` | W4-5 | 12 | `V1-4C` | — | [P2_spec_12_influxdb_backbone_semantic_templates.md](./v1/P2_spec_12_influxdb_backbone_semantic_templates.md) | 1.0 人天 | `spec_02`（依赖 `circuitbreaker.go` `skip_global_cb` 与 `MCPOption`） |

### 2.2 V2（告警处理器治理完善 — 3 篇，约 4.0 人天）

| 状态 | 建议顺序 | 篇号 | PR 编号 | 迁移号 | Spec 文件 | 预估工时 | 前置依赖 |
| :---: | :---: | :---: | :---: | :---: | :--- | :---: | :--- |
| `[ ]` | W5-1 | 13 | `V2-1A` | `000029` | [P2_spec_13_incident_handler_routing_rules.md](./v2/P2_spec_13_incident_handler_routing_rules.md) | 1.5 人天 | `spec_01`, `spec_09`, `spec_10`（按迁移号承接 `000028`） |
| `[ ]` | W5-2 | 14 | `V2-1B` | `000030` | [P2_spec_14_handler_retry_outbox_and_dlq.md](./v2/P2_spec_14_handler_retry_outbox_and_dlq.md) | 1.5 人天 | `spec_13` |
| `[ ]` | W5-3 | 15 | `V2-1C` | — | [P2_spec_15_im_notify_handlers_and_delivery_audit.md](./v2/P2_spec_15_im_notify_handlers_and_delivery_audit.md) | 1.0 人天 | `spec_14` |

### 2.3 V3（通用解耦、手动扩展与自监控 — 5 篇，约 7.0 人天；其中 `16`/`17` 已前置至 Wave 3）

| 状态 | 建议顺序 | 篇号 | PR 编号 | 迁移号 | Spec 文件 | 预估工时 | 前置依赖 |
| :---: | :---: | :---: | :---: | :---: | :--- | :---: | :--- |
| `[x]` | **W3-1** | 16 | `V3-1A` | **`000024`** | [P2_spec_16_manual_cmdb_device_and_batch_import.md](./v3/P2_spec_16_manual_cmdb_device_and_batch_import.md) | 1.5 人天 | `spec_01`, `spec_07`, `spec_02`（按迁移号承接 `000023`；**前置打通浏览器 CMDB+WebSSH 闭环**） |
| `[ ]` | **W3-2** | 17 | `V3-1B` | — | [P2_spec_17_topo_json_import_and_manual_canvas.md](./v3/P2_spec_17_topo_json_import_and_manual_canvas.md) | 1.5 人天 | `spec_07`, `spec_16`（统一 `SyncService.FullSync` 4 阶段融合流水线，0 新迁移） |
| `[ ]` | W6-1 | 18 | `V3-1C` | — | [P2_spec_18_config_change_auto_backup_loop.md](./v3/P2_spec_18_config_change_auto_backup_loop.md) | 1.0 人天 | `spec_02`, `spec_05`, `spec_08`, `spec_09` |
| `[ ]` | W6-2 | 19 | `V3-1D` | — | [P2_spec_19_controller_decouple_lldp_and_snmp_connector.md](./v3/P2_spec_19_controller_decouple_lldp_and_snmp_connector.md) | 1.5 人天 | `spec_01`, `spec_02`, `spec_03`, `spec_16`, `spec_17` |
| `[ ]` | W6-3 | 20 | `V3-1E` | `000031` | [P2_spec_20_self_monitoring_and_threshold_alerting.md](./v3/P2_spec_20_self_monitoring_and_threshold_alerting.md) | 1.5 人天 | `spec_02`, `spec_05`, `spec_08`, `spec_14`（迁移号承接 `000030`）, `spec_19` |
