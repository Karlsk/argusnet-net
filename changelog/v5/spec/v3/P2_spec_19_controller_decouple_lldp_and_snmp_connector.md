# spec 19 | V3 解耦控制器 — 无控制器 SSH LLDP 与 SNMPv2c/v3 拓扑资产发现连接器

- **状态**：`冻结待实施`
- **篇号顺序**：19（预估工时：`1.5 人天`）
- **对应 PR**：`V3-1D`（见 `changelog/v5/spec/README.md` §2.3）
- **上位契约**：`设计文档/网络运维基础平台/00_P2_基于NetworkDigitalTwinPlatform演进总体技术架构设计.md` §4；`P2_PRD` §3.5 & §5
- **前置依赖**：`P2_spec_01_device_ext_and_ssh_credentials`（`pkg/crypto`）、`P2_spec_02_ssh_pool_whitelist_and_readonly_cli`（`V1-1B`）、`P2_spec_03_huawei_vrpv8_cli_json_parser`（复用 `display bgp/isis peer` 解析）、`P2_spec_16_manual_cmdb_device_and_batch_import`（`V3-1A`）、`P2_spec_17_topo_json_import_and_manual_canvas`（`V3-1B`）
- **下游消费者**：`P2_spec_20`（主动采集阈值监控与平台自监控）

## 1. 背景与范围

现有 `main` 分支虽然在架构层抽象了 `connector.Connector` 接口与 `ConnectorFactory`（`internal/connector/factory.go`），但真正落地的自动发现仅依赖 SDN 大网控制器（`internal/connector/controller/`）。为了支撑 P2 走出单一 SDN 骨干网场景、推广至**无 SDN 控制器的华为园区网/数据中心/第三方独立传输网**，必须补齐不依赖控制器的原生网络发现连接器。

本篇实现两个全新的标准 `connector.Connector` 插件并注册进 `ConnectorFactory`：
1. **`SSHLLDPConnector`（`internal/connector/ssh_lldp/`）**：基于 `spec_02` 的受控 SSH 执行网关与 `spec_03` 的华为 VRPv8 解析能力，并发抓取设备 `display version`、`display interface brief`、`display lldp neighbor brief`、`display bgp peer`、`display isis peer`，自动组装标准 `Device`、`Interface`、`Link`、`BGP`、`ISIS` 资源；
2. **`SNMPConnector`（`internal/connector/snmp/`）**：引入轻量 **BSD-3-Clause 协议** Go 原生库 `github.com/gosnmp/gosnmp`，支持 SNMPv2c/v3 采集标准 MIB-II（`sysName`/`sysDescr`/`ifTable`/`ifXTable`）与 `LLDP-MIB`（`1.0.8802.1.1.2.1.4.1`），实现零控制器环境下的多厂商通用拓扑发现。

本篇**不包含**基于 SNMP 的周期性性能指标采集与阈值告警评估（留给 `spec_20`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | `SSHLLDPConnector` 实现（华为 VRPv8 LLDP/接口/路由发现） | `internal/connector/ssh_lldp/connector.go` + `parser.go` | 新增 |
| 2 | `SNMPConnector` 实现（SNMPv2c/v3 MIB-II + LLDP-MIB 采集） | `internal/connector/snmp/connector.go` + `mib_parser.go` | 新增 |
| 3 | `ConnectorFactory` 注册 `"ssh_lldp"`/`"snmp"` Builder（调整 `main.go` 装配顺序至 `bastionRepo`/`manualRepo`/`Gateway` 就绪之后） + 补齐连接器创建/删除与密钥加解密脱敏 API（含 `TestConnector` `skip_global_cb`） | `cmd/server/main.go` + `internal/connector/config.go` + `internal/service/connector_service.go` + `internal/api/handlers/connector.go` + `internal/api/server.go` | 修改 |
| 4 | 前端系统设置页连接器管理新增“创建连接器”弹窗（支持 `ssh_lldp`/`snmp`/`controller`/`mock` 类型模板与脱敏展示） | `web/src/pages/Settings.tsx` + `web/src/api/connectors.ts` | 修改 |
| 5 | 华为 VRPv8 & Cisco/标准 LLDP-MIB 真实回显样例单元测试 | `internal/connector/ssh_lldp/connector_test.go` + `internal/connector/snmp/connector_test.go` | 新增 |

## 3. 数据库设计

本篇无新增或修改数据表，**已拍板（选项 1）**：连接器配置直接复用既有 PG17 `connector_configs` 表与 `ConnectorConfigRepository`，设备种子列表来自 `manual_cmdb_devices` 或连接器 `config.seed_devices`；SNMPv2c `community` 与 SNMPv3 `auth_passphrase`/`priv_passphrase` 统一经 `pkg/crypto.EncryptAESGCM(aesKey, ...)` 加密后以 `encrypted_community` / `encrypted_auth_passphrase` / `encrypted_priv_passphrase` 字段存入 `connector_configs.config` JSONB，同时在 `handlers/connector.go` 的 `GET /api/v1/connectors` 出口统一剥离全部密文字段并仅返回 `has_secret: true`（更新时未传新密钥自动保留原密文，不触碰 `ssh_credentials` 表）。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- 两者严格实现 `internal/connector/interface.go` 中的 `connector.Connector`（`Metadata()`、`Collect(ctx, entityType)`、`Stream(ctx, entityType)`、`Ping(ctx)`）：
  - `ssh_lldp.ReadonlyCLIExecutor` 本地薄接口（由 `*bastion.Gateway` 隐式满足）及 `ssh_lldp.NewBuilder(executor ReadonlyCLIExecutor, manualRepo repository.ManualCMDBRepository) connector.ConnectorBuilder`
    - 注册类型名：`"ssh_lldp"`，支持 `EntityTypes: ["Device", "Interface", "Link", "ISIS", "BGP"]`
  - `snmp.SNMPClient` 薄接口（用于 `gosnmp` 适配与纯内存单测 Mock）：`Connect() error`、`Close() error`、`Get(oids []string) (*gosnmp.SnmpPacket, error)`、`BulkWalkAll(rootOid string) ([]gosnmp.SnmpPDU, error)`
  - `snmp.NewBuilder(aesKey []byte, manualRepo repository.ManualCMDBRepository) connector.ConnectorBuilder`（使用 `pkg/crypto.DecryptAESGCM` 解密 `connector_configs.config` 中的 SNMP 凭据，注册类型名：`"snmp"`，支持 `EntityTypes: ["Device", "Interface", "Link"]`）
- `ssh_lldp.ParseHuaweiLLDPNeighborBrief(deviceName, rawOutput string) []LLDPNeighbor`（`display bgp peer` 与 `display isis peer` 直接复用 `spec_03` 的 `internal/bastion/parser`）
- `snmp.BuildLinkResourcesFromLLDP(localDevice string, ifMap map[int]string, neighbors []SNMPLLDPNeighbor) []connector.Resource`
- **前端 Cytoscape 边渲染 & `main.go` 装配顺序防偏约束**：
  - `SSHLLDPConnector` 与 `SNMPConnector` 产出的每条 `Link` 资源 `Properties` 必须同时包含 `source_node`、`source_tp`、`dest_node`、`dest_tp` 与 `endpoints: ["iface:...", "iface:..."]`（对齐 `controller/transform.go:216-243` 与 `TopologyGraph.tsx:340-343`，否则前端画布连线不可见）；
  - `cmd/server/main.go` 必须将 `bastionRepo`、`manualRepo` 与 `bastion.Gateway` 初始化**前移至 `factory.RegisterBuilder` 与 `connRepo.List()` 循环之前**，确保数据库已存的 `ssh_lldp`/`snmp` 连接器启动即可构造成功。

### 4.2 路由契约与 MCP 工具契约
- 在既有 `GET /api/v1/connectors`、`PUT /api/v1/connectors/:name`、`PATCH /api/v1/connectors/:name/status`、`POST /api/v1/connectors/:name/test`（`TestConnector` 失败返 5xx 前须补齐 `c.Set("skip_global_cb", true)`）基础上，**补齐**：
  - `POST /api/v1/connectors`：新增连接器配置（支持 `ssh_lldp`/`snmp`/`controller`/`mock`，写入前加密敏感字段，响应仅返回 `has_secret: true`）
  - `DELETE /api/v1/connectors/:name`：删除非内置连接器配置并从 `ConnectorRegistry` 反注册
- 前端 `web/src/pages/Settings.tsx` 补齐“新增连接器”弹窗与 `ssh_lldp`/`snmp` 类型表单模板；复用既有 `POST /api/v1/sync` 与 MCP `sync_data`。

### 4.3 错误语义
- 单台目标设备 SSH/SNMP 超时或认证失败时，**严禁中止整批 `Collect` 同步**，仅记录带设备标识的 `slog.Warn` 并在单次同步元数据中累计失败数，保证其余可达设备拓扑完整产出；
- 若全部种子设备均不可达，则 `Ping(ctx)` 返回明确不可达错误。

### 4.4 SQL 契约
- 复用既有 `connector_configs` 与 `manual_cmdb_devices` 仓储接口，无新增 SQL。

## 5. 行为语义

- **物理链路双向去重归一化（防止 A→B 与 B→A 重复建边）**：
  - LLDP 是对称双向发现的（设备 A 发现 B，设备 B 也发现 A）；
  - 统一对两端 `(deviceA, portA)` 与 `(deviceB, portB)` 按字典序排序生成唯一稳定 `link_id = fmt.Sprintf("%s_%s--%s_%s", lowDev, lowPort, highDev, highPort)`，确保同一条物理光纤在全网仅生成 1 条 `Link` 实体及对应 `ENDPOINT` 边；
- **并发度控制与设备保护**：两个连接器均通过可配 `max_concurrency`（默认 `10`）信号量限制并发采集协程数，并强制单设备单次采集超时 `15s`，防止大规模园区网同步冲垮老旧交换机控制平面；
- **SNMP 安全约束**：SNMPv3 优先支持 `authPriv`（SHA-256 + AES-128），SNMPv2c 社区字（`community`）经 `spec_01` AES-256-GCM 加密存储，严禁在日志或 API 响应中明文输出；
- **开源协议合规**：仅引入 `github.com/gosnmp/gosnmp`（**BSD-3-Clause**），零 GPL/AGPL 依赖。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 引入 `github.com/gosnmp/gosnmp` 并在 `internal/connector/ssh_lldp/parser.go` 实现华为 LLDP/接口/版本解析器与真实回显样例单测
- [ ] T2: 实现 `internal/connector/ssh_lldp/connector.go`（含双向链路字典序去重、信号量并发限流与单机容错）
- [ ] T3: 实现 `internal/connector/snmp/mib_parser.go` 与 `connector.go`（抽象可 Mock 的 `SNMPClient` 接口，实现纯单测覆盖 MIB-II 与 LLDP-MIB 解析）
- [ ] T4: 在 `cmd/server/main.go` 向 `ConnectorFactory` 注册 `"ssh_lldp"` 与 `"snmp"` Builder，验证可在完全不配置 SDN 控制器的状态下执行 `SyncService.FullSync`
- [ ] T5: 端到端回归测试：验证 `SSHLLDPConnector` / `SNMPConnector` 产出的拓扑无缝接入 `PGMemoryGraph`、`ImpactEngine` 及前端 Cytoscape 渲染

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新无控制器部署指南与 `ssh_lldp`/`snmp` 连接器配置示例
- [ ] Swagger 注解更新（新增 `POST/DELETE /api/v1/connectors`）
- [ ] `changelog/v5/spec/README.md`：`V3-1D` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 华为 `display lldp neighbor brief` 解析与端口名规范化 | `internal/connector/ssh_lldp/connector_test.go` | `100GE1/0/1`、`XGE0/0/2` 及含空格对端主机名 100% 准确解析 |
| 双向 LLDP 发现链路去重 | `internal/connector/ssh_lldp/connector_test.go` | A→B 与 B→A 合并为唯一 `Link` 实体，且 `endpoints` 包含双方正确 `iface:` URI |
| SNMPv2c/v3 MIB-II + LLDP-MIB 解析 | `internal/connector/snmp/connector_test.go` | Mock `SNMPClient` 返回标准 OID Walk 数据，准确组装 `Device`/`Interface`/`Link` |
| 单机超时容错与并发限流 | `internal/connector/ssh_lldp/connector_test.go` | 3 台设备中 1 台超时失败时，其余 2 台正常返回完整资源且 `-race` 零竞态 |
| 无控制器全链路 `FullSync` | `internal/service/sync_service_test.go` | 仅注册 `ssh_lldp` 连接器时 `FullSync` 成功建图并支持 `EvaluateBlastRadius` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/connector/... ./internal/service/... ./internal/api/handlers/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 验证在无 SDN 控制器环境下可独立完成资产发现 → 图构建 → 拓扑展示 → 爆炸半径评估闭环
- [ ] 核查 `go.mod` 新增依赖许可证均为 MIT / BSD / Apache-2.0，严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(connector): add controller-free SSH LLDP and SNMPv2c/v3 discovery connectors（spec 19，PR V3-1D）`
