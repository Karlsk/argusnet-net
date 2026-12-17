# 设备、来源和状态

[原规范 §3–5](../../changelog/v5/spec/v3/P2_spec_16_manual_cmdb_device_and_batch_import.md) 规定表结构。Q1、Q4、Q5 补充输入和生命周期约束。仅新增 manual_cmdb_devices，迁移 000024。下列字段均 NOT NULL。

| 字段 | 存储与校验 |
|---|---|
| ManualCMDBDevice.id | BIGSERIAL 主键，更新不变 |
| ManualCMDBDevice.device_uri | VARCHAR(128) UNIQUE，由 device: 加稳定键生成，不接受客户端改写 |
| ManualCMDBDevice.serial_number | VARCHAR(128) UNIQUE，业务限 1–121 字符，规范化后非空且不可变。路径用 NormalizeDeviceUID，禁止前缀重复拼接 |
| ManualCMDBDevice.hostname | VARCHAR(128)，必填，经本体标准化 |
| ManualCMDBDevice.management_ip | VARCHAR(64)，必填，合法 IP |
| ManualCMDBDevice.vendor | VARCHAR(64)，默认空串 |
| ManualCMDBDevice.model | VARCHAR(64)，默认空串 |
| ManualCMDBDevice.device_type | VARCHAR(32)，默认 Edge，本体接受 Core、Edge、Access、Firewall、Switch |
| ManualCMDBDevice.os_version | VARCHAR(64)，默认空串 |
| ManualCMDBDevice.source_mode | VARCHAR(24)，默认 MANUAL，另有 CSV_IMPORT、JSON_IMPORT，按入口确定 |
| ManualCMDBDevice.is_manual_locked | BOOLEAN，默认 FALSE |
| ManualCMDBDevice.locked_fields | JSONB，默认 []，仅允许人工可编辑基础字段，不能修改稳定键、来源、关系、运行状态或凭据 |
| ManualCMDBDevice.extra_props_jsonb | JSONB，默认 {}，不得覆盖保留字段或携带秘密 |
| ManualCMDBDevice.created_by | VARCHAR(64)，默认空串，首次写入取认证操作人 |
| ManualCMDBDevice.created_at | TIMESTAMPTZ(3)，默认 CURRENT_TIMESTAMP(3)，保留初值 |
| ManualCMDBDevice.updated_at | TIMESTAMPTZ(3)，默认 CURRENT_TIMESTAMP(3)，写入时刷新 |

索引 idx_manual_cmdb_ip 覆盖 management_ip，idx_manual_cmdb_vendor 覆盖 vendor、device_type。回滚仅撤销本表及其索引。禁止改动 000021–000023。数组、对象在出口保持非 null。

## 状态与投影

| 输入 | 有效节点 | 删除手工记录 |
|---|---|---|
| 只有人工 | 规范化，图来源 MANUAL，台账仍保留原始导入渠道 | 移除台账和图节点，保留独立凭据与审计 |
| 只有控制器 | 使用既有控制器 UID，基础信息只读，可操作扩展侧表 | 拒绝手工删除 |
| 两者同 URI | 仅一个节点，默认控制器值。非空列表逐字段保护，否则总锁开启保护 management_ip、hostname、vendor、model | 撤销人工覆盖，恢复控制器值及原有关联，保留扩展 |

控制器成功全量采集后某设备消失且仍有台账时转为纯人工。控制器采集失败时不得据此判定来源改变。人工字段锁与 spec17 的拓扑锁独立。既有 device_ext_attrs.device_uid 使用去前缀 UID，ssh_credential_id 引用 ssh_credentials，无凭据复制或新增归属列。

## 批次

BatchImportPreview 收集 RowErrors 的 row、field、message。校验失败、预览和确认相互隔离，确认时再次校验请求及现有记录。BatchImportResult 只统计整批成功的 inserted、updated。不得回显秘密、保存预览批次或部分提交。

## 已确认的 Q7、Q8

internal/connector/controller/controller.go 上报 VPN、ISIS、BGP 等部分采集失败，禁止发布残图，Connector 接口不变。纯人工删除在台账事务中清除 device_ext_attrs 及绑定，保留 ssh_credentials 与审计，双源保留扩展。验证子采集失败及同 UID 重建不会继承旧绑定。
