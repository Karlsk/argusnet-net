# 设计依据与取舍

## 身份及扩展信息 · Q1、Q3、Q4

[控制器转换](../../internal/connector/controller/transform.go#L107) 使用 name 填充 serial_number 和 hostname。沿用 [设备本体](../../ontology/device.yaml#L9) 生成的完整 URI 作为融合键。展示名和 IP 均会变化，按任一值推断会错绑。凭据采集还支持字段映射，核对 [取值顺序](../../internal/connector/controller/transform.go#L595) 与实际配置，测试 name 与硬件序列号不同的情形，不做历史迁移。

[前端既有调用](../../web/src/api/bastion.ts#L101) 支持选择和更新。扩展 PUT 是全量写入，编辑前读取完整值并保留未变字段，区别未编辑和显式解绑。绑定检查 ID 存在，人工 updated_by 取认证身份。PG 条件写与内存互斥均须保护非空人工绑定，禁止在服务侧先查再无条件写。保留 [04b 规则](../../internal/repository/bastion_repo.go#L369)，不增加独立归属列。updated_by 同时记录扩展编辑者，人工编辑后有非空绑定时按人工记录保护，解绑后允许重新自动绑定。现有 PG 与内存实现补绑时保留非空人工 updated_by，后续轮换可能再被跳过，Q4 沿用该行为。

## 全量同步 · Q2、Q6

1. 以 SyncService 实例内可取消的串行入口防止两次全量交错。采集前在共享读锁下获取 default 图的不可变基准。释放读锁后 Collect、Normalize，避免阻塞读者。通过 Metadata.Type 区分 controller 与既有容错测试中的 mock，控制器采集失败终止发布，其他连接器保持既有警告策略。无控制器可单独加载手工台账。
2. 写锁内复核基准，按 URI、关系键和属性比较，消除遍历顺序影响。增量或恢复已改变图则本次过期，拒绝发布，重新采集才能继续。比较的代价是两次只读全图获取，需测试千节点耗时。避免改动共享 GraphLock 公共接口。所有读写锁限定在独立函数内并 defer 释放，存储调用带超时。
3. 读取最新完整台账，纯人工记录走 Resource 和 Normalize，失败禁止发布。以 URI 去重，按锁定策略修改副本，保留动态属性和关系。Assemble 后按序预留 spec10、spec17 的合并点。孤儿边沿用警告及计数。只调用一次 ReplaceGraph，不在外部 ClearDB。成功时捕获最终模型和更新活跃快照状态，避免锁外回调覆盖后发生的 Restore。
4. 解锁后再运行 spec04b、成功日志、CreateFromData 和配置备份。凭据失败仅脱敏告警。失败路径记录原错误、计数并禁止成功副作用。
5. [PG 持久层](../../internal/graph/pg_memory_store.go#L119) 已在同一事务替换数据，[内存层](../../internal/graph/pg_memory.go#L119) 旧路径向现有对象写入。因此独立方法先构造新 memDB 和索引，PG 提交后在驱动锁内切换并维护 LRU，纯内存走同样的切换。失败保留原对象。
6. [Neo4j](../../internal/graph/neo4j.go#L283) 的分批 session.Run 无法提供跨批原子性。新路径在同一写事务内限定 $_db 删除、分批写节点和关系，消费结果并校验，任一失败回滚。Cypher 原文仅在 neo4j.go，事务控制、分组等非查询逻辑可按职责拆出。保留 [快照加载](../../internal/snapshot/manager.go#L733) 的 BulkCreate。拒绝清库后再以备份补救的全量同步方案。

## 台账和投影一致性 · Q5

- 先完成格式和批内校验，再在共享写锁内重查现有记录与冲突。批量 PG 事务使用参数化 ON CONFLICT (device_uri) DO UPDATE，保护创建信息，统计插入与更新。预览不调用任何写方法。前端不把预览当成提交许可。
- 双源设备解锁或删除人工覆盖后需要原控制器值，不能从已经覆盖的图属性反推。以同一控制器采集和归一化路径获取权威原值，必要时在锁外刷新，入锁后复核，失败不删旧节点。控制器扩展编辑直接走既有接口。
- 每次写入前记录受影响台账、节点、关系及本次涉及的扩展前像。尽可能将台账与关联侧表置于同一 PG 事务，图更新失败回滚，提交失败恢复图前像；已提交的跨存储步骤用受限时的独立清理上下文逆序补偿。仅恢复本操作写入的版本，避免覆盖并发人工凭据更新。普通新增用 Upsert，移除旧属性或恢复关系时须验证完整前像。补偿错误合并返回并记录脱敏错误，禁止报成功。PG 与 Neo4j 无分布式提交保证，必须验证故障窗口，不能声称跨进程崩溃自动恢复。

## 已确认的 Q7、Q8

internal/connector/controller/controller.go 上报 VPN、ISIS、BGP 等部分采集失败，禁止发布残图，Connector 接口不变。纯人工删除在台账事务中清除 device_ext_attrs 及绑定，保留 ssh_credentials 与审计，双源保留扩展。验证子采集失败及同 UID 重建不会继承旧绑定。
