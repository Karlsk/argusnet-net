# P2 | ArgusNet 研发 Spec 总盘与 PR DAG 排期看板（V1 / V2 / V3）

> **基线代码库**：`git@172.17.3.52:pml-ai/NetworkDigitalTwinPlatform.git` (`main` 分支)  
> **拆分粒度**：每篇 Spec 严格控制在 **`1.0 ~ 1.5 人天`**，对应 1 个独立可测试、可合入的原子 PR。  
> **格式规范**：所有 Spec 严格遵循 [spec-template.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/spec-template.md) 10 节检查点结构，可直接进入 `/spec-dev` 开发流。  
> **上位契约**：[P2_网络运维基础平台_PRD.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/需求文档/P2_网络运维基础平台_PRD.md) | [P2_网络运维基础平台_DDD.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/P2_网络运维基础平台_DDD.md)

---

## 1. 依赖 DAG 总览

```mermaid
flowchart LR
    subgraph V1_Step1["V1 Step 1: SSH受控网关 & 扩展属性"]
        S01["01 扩展属性与凭据"] --> S02["02 SSH池/白名单/只读CLI"]
        S02 --> S03["03 华为VRPv8解析器"]
        S02 --> S04["04 WebSSH与.cast录像"]
    end

    subgraph V1_Step2["V1 Step 2: PG17 + 内存图去Neo4j"]
        S05["05 GraphDB强类型与PGMemoryGraph"] --> S06["06 快照与Batfish去Cypher"]
        S05 --> S07["07 分析服务与爆炸半径去Cypher"]
    end

    subgraph V1_Step3["V1 Step 3: 防抖/静默/IncidentHandler"]
        S08["08 震荡防抖与维护静默"] --> S09["09 IncidentHandler与外发P4"]
    end

    subgraph V1_Step4["V1 Step 4: 四层网业关联 & Influx模板"]
        S07 --> S10["10 VPN_AC与客户业务本体"]
        S10 --> S11["11 VPN正向与端口反向查询"]
        S12["12 InfluxDB骨干语义模板"]
    end

    subgraph V2["V2: 告警处理器治理体系"]
        S09 --> S13["13 动态路由规则配置"] --> S14["14 PG17 Outbox重试与DLQ"] --> S15["15 IM通知与分发审计"]
    end

    subgraph V3["V3: 解耦控制器/手动CMDB/多模式拓扑/自监控"]
        S01 --> S16["16 手动CMDB与批量导入"]
        S07 --> S17["17 拓扑JSON导入与手动画布"]
        S02 --> S18["18 配置变更自动备份闭环"]
        S16 --> S19["19 解耦控制器LLDP/SNMP"]
        S17 --> S19 --> S20["20 主动采集阈值与自监控"]
    end
```

---

## 2. 全量 Spec 排期看板（20 篇，合计 ~25.5 人天）

### 2.1 V1（MVP 闭环核心 — 12 篇，约 14.5 人天）

| 状态 | 篇号 | PR 编号 | 阶段步骤 | Spec 文件 | 预估工时 | 前置依赖 |
| :---: | :---: | :---: | :---: | :--- | :---: | :--- |
| `[ ]` | 01 | `V1-1A` | Step 1 | [P2_spec_01_device_ext_and_ssh_credentials.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_01_device_ext_and_ssh_credentials.md) | 1.0 人天 | 无 |
| `[ ]` | 02 | `V1-1B` | Step 1 | [P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md) | 1.5 人天 | `spec_01` |
| `[ ]` | 03 | `V1-1C` | Step 1 | [P2_spec_03_huawei_vrpv8_cli_json_parser.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_03_huawei_vrpv8_cli_json_parser.md) | 1.0 人天 | `spec_02` |
| `[ ]` | 04 | `V1-1D` | Step 1 | [P2_spec_04_webssh_terminal_and_cast_audit.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_04_webssh_terminal_and_cast_audit.md) | 1.5 人天 | `spec_02` |
| `[ ]` | 05 | `V1-2A` | Step 2 | [P2_spec_05_graphdb_typed_interface_and_pg_store.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md) | 1.5 人天 | 无（可与 Step 1 并行） |
| `[ ]` | 06 | `V1-2B` | Step 2 | [P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md) | 1.0 人天 | `spec_05` |
| `[ ]` | 07 | `V1-2C` | Step 2 | [P2_spec_07_migrate_analysis_and_impact_engine.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_07_migrate_analysis_and_impact_engine.md) | 1.0 人天 | `spec_05` |
| `[ ]` | 08 | `V1-3A` | Step 3 | [P2_spec_08_alert_flapping_and_maintenance_window.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_08_alert_flapping_and_maintenance_window.md) | 1.5 人天 | 无 |
| `[ ]` | 09 | `V1-3B` | Step 3 | [P2_spec_09_incident_handler_interface_and_p4_webhook.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_09_incident_handler_interface_and_p4_webhook.md) | 1.0 人天 | `spec_08` |
| `[ ]` | 10 | `V1-4A` | Step 4 | [P2_spec_10_vpn_ac_and_biz_service_ontology.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_10_vpn_ac_and_biz_service_ontology.md) | 1.5 人天 | `spec_07` |
| `[ ]` | 11 | `V1-4B` | Step 4 | [P2_spec_11_vpn_forward_and_port_reverse_impact.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_11_vpn_forward_and_port_reverse_impact.md) | 1.0 人天 | `spec_10` |
| `[ ]` | 12 | `V1-4C` | Step 4 | [P2_spec_12_influxdb_backbone_semantic_templates.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v1/P2_spec_12_influxdb_backbone_semantic_templates.md) | 1.0 人天 | 无 |

### 2.2 V2（告警处理器治理完善 — 3 篇，约 4.0 人天）

| 状态 | 篇号 | PR 编号 | Spec 文件 | 预估工时 | 前置依赖 |
| :---: | :---: | :---: | :--- | :---: | :--- |
| `[ ]` | 13 | `V2-1A` | [P2_spec_13_incident_handler_routing_rules.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v2/P2_spec_13_incident_handler_routing_rules.md) | 1.5 人天 | `spec_09` |
| `[ ]` | 14 | `V2-1B` | [P2_spec_14_handler_retry_outbox_and_dlq.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v2/P2_spec_14_handler_retry_outbox_and_dlq.md) | 1.5 人天 | `spec_13` |
| `[ ]` | 15 | `V2-1C` | [P2_spec_15_im_notify_handlers_and_delivery_audit.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v2/P2_spec_15_im_notify_handlers_and_delivery_audit.md) | 1.0 人天 | `spec_14` |

### 2.3 V3（通用解耦、手动扩展与自监控 — 5 篇，约 7.0 人天）

| 状态 | 篇号 | PR 编号 | Spec 文件 | 预估工时 | 前置依赖 |
| :---: | :---: | :---: | :--- | :---: | :--- |
| `[ ]` | 16 | `V3-1A` | [P2_spec_16_manual_cmdb_device_and_batch_import.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v3/P2_spec_16_manual_cmdb_device_and_batch_import.md) | 1.5 人天 | `spec_01`, `spec_07` |
| `[ ]` | 17 | `V3-1B` | [P2_spec_17_topo_json_import_and_manual_canvas.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v3/P2_spec_17_topo_json_import_and_manual_canvas.md) | 1.5 人天 | `spec_07` |
| `[ ]` | 18 | `V3-1C` | [P2_spec_18_config_change_auto_backup_loop.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v3/P2_spec_18_config_change_auto_backup_loop.md) | 1.0 人天 | `spec_02` |
| `[ ]` | 19 | `V3-1D` | [P2_spec_19_controller_decouple_lldp_and_snmp_connector.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v3/P2_spec_19_controller_decouple_lldp_and_snmp_connector.md) | 1.5 人天 | `spec_02`, `spec_16`, `spec_17` |
| `[ ]` | 20 | `V3-1E` | [P2_spec_20_self_monitoring_and_threshold_alerting.md](file:///Users/gaorenjie/Documents/Company/aiops-brainstorming-gemini/设计文档/网络运维基础平台/spec/v3/P2_spec_20_self_monitoring_and_threshold_alerting.md) | 1.5 人天 | `spec_19` |
