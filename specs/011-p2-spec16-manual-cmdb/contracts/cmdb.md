# V3-1A 接口对照

冻结依据见 [§4](../../../changelog/v5/spec/v3/P2_spec_16_manual_cmdb_device_and_batch_import.md) 和 [Q1–Q8](../spec.md#clarifications)。字段以 [数据模型](../data-model.md) 为准。

## HTTP

统一前缀 /api/v1，沿用 middleware.Auth、JWT/API Key 和当前权限。Handler 只解析、获取 currentUsername(c)、调用服务、映射响应。除 CSV 下载外统一使用 response，成功 200 或创建 201，列表使用 PageOK。来源过滤在融合去重后分页。所有 UID 入参使用 utils.NormalizeDeviceUID，客户端编码路径段。

| 方法与相对路径 | 输入和结果 |
|---|---|
| GET /cmdb/devices | source_mode=ALL、CONTROLLER 或 MANUAL。控制器来源与手工台账可分别检索，ALL 同 URI 只返回一个有效设备，所有导入渠道计入人工 |
| POST /cmdb/devices | 单条手工记录，允许同时提交 device_ext_attrs 与已有 ssh_credential_id，成功后 GetNodeByURI 立即命中 |
| PUT /cmdb/devices/:device_uid | 更新对应人工数据及锁定策略，重新计算有效节点，不改变身份 |
| DELETE /cmdb/devices/:device_uid | 仅移除人工来源，按数据模型处理纯人工与重叠 |
| GET /cmdb/devices/import-template | 返回标准 CSV 文件，字段与解析器一致，不含秘密 |
| POST /cmdb/devices/import | multipart/form-data CSV 或 application/json 设备批次。dry_run=true 仅预检，含可定位行错误的预览返回 RowErrors 集合。确认重传数据并复检，成功返回新增与更新数 |
| GET、PUT /devices/:uid/ext | 复用 spec01。两种设备均可操作，更新时保留未编辑的扩展值。明确解绑发送空引用 |
| GET /bastion/credentials | 复用已有脱敏列表，仅选择已有 ID |

新增与导入默认不覆盖。overwrite=true 仅允许写入人工侧，不改控制器原始数据。批内重复即使开启覆盖也拒绝。整体格式错误、超限、无效提交使用 400065，预览中的逐行问题使用预览结果呈现。无手工记录使用 404065，已有序列号未允许覆盖使用 409065。常量分别为 CodeManualCMDBBadRequest、CodeManualCMDBNotFound、CodeManualCMDBConflict。存储失败沿用现有内部错误，避免泄露驱动信息。不得修改 response.Fail 信封或添加 MCP 工具。

## Go

repository.ManualCMDBRepository 使用以下签名。

~~~go
List(ctx context.Context, filter ManualCMDBFilter) ([]ManualCMDBDevice, int, error)
GetByURI(ctx context.Context, uri string) (*ManualCMDBDevice, error)
Upsert(ctx context.Context, dev *ManualCMDBDevice) error
BatchUpsert(ctx context.Context, devs []ManualCMDBDevice) (inserted int, updated int, err error)
Delete(ctx context.Context, uri string) error
~~~

service.CMDBImportService 沿用 §4.1，ManualCMDBDevice 指 repository.ManualCMDBDevice。

~~~go
ParseAndValidateCSV(r io.Reader) (*BatchImportPreview, error)
CommitImport(ctx context.Context, items []ManualCMDBDevice, operator string) (*BatchImportResult, error)
~~~

JSON 和覆盖决策走内部解析及同一提交编排，不改变以上参数，不通过全局变量或复用 operator 传参。service.WithManualCMDBRepository(repo repository.ManualCMDBRepository) 接入现有 SyncOption。HandlerDeps 接入 ManualCMDBRepo，复用 BastionRepo、GraphDB、GraphLock。构造器按项目 NewXxx 规范注入服务，业务锁和融合留在服务层。

## Q6 独立替换能力

消费者侧定义私有窄接口，两个驱动提供以下方法。

~~~go
ReplaceGraph(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error
~~~

只替换指定逻辑库，成功去除旧残留，失败保留旧图。FullSync 调用一次，缺少能力时返回错误且不清库。保留 GraphDB、BulkCreate、快照加载、原有其他消费者及 MCP 契约。该决定替代原 §5 末尾单次 BulkCreate 的调用方式，保留单次发布语义。

## 已确认的 Q7、Q8

internal/connector/controller/controller.go 上报 VPN、ISIS、BGP 等部分采集失败，禁止发布残图，Connector 接口不变。纯人工删除在台账事务中清除 device_ext_attrs 及绑定，保留 ssh_credentials 与审计，双源保留扩展。验证子采集失败及同 UID 重建不会继承旧绑定。
