# spec 03 | 华为 VRPv8 解析器 — 8 条核心 display 回显转结构化 JSON 与二元纯文本降级引擎

- **状态**：`冻结待实施`
- **篇号顺序**：03（预估工时：`1.0 人天`）
- **对应 PR**：`V1-1C`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/03_内嵌SSH受控网关与WebSSH终端详细设计.md` §3.3；`P2_PRD` §3.1
- **前置依赖**：`P2_spec_02_ssh_pool_whitelist_and_readonly_cli`
- **下游消费者**：P4 `CortexOps` 细粒度 WorkerAgent（SRv6/光模块/ISIS/BGP/BFD 专家消费结构化 JSON）

## 1. 背景与范围

华为 NE8000 (VRPv8) 的原始 `display` 回显往往包含几十至数百行不规则对齐文本，直接喂给大模型既浪费 Token 又容易看错列（例如把光模块告警阈值错当成当前收光功率）。本篇实现 `internal/bastion/parser/`，内置华为骨干网排障最高频的 **8 条核心 `display` 命令解析器**，接入 `spec_02` 预留的 `OutputParser` 接口。

**核心工程原则（简洁可靠的二元降级）**：
- **能完整解析的 8 条高频 `display` 命令**：返回 `complete = true` 与标准结构化 JSON（由网关以 `output_format: "json"` 输出给 MCP，省 Token）；
- **非高频命令（如 `ping`/`tracert`/其他 `display`）或遇到 VRP 补丁差异导致核心字段无法完整提取**：直接返回 `complete = false, structured = nil`，由 `spec_02` 网关无缝降级为清洗后的纯文本 `output_format: "text"`（不硬凑半残 JSON 误导大模型）。

本篇**不包含**园区网交换机（VRPv5 STP/DHCP/PoE）命令解析（留给后续园区扩展）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 解析器调度路由接口 (`Registry`，实现 `bastion.OutputParser`) | `internal/bastion/parser/registry.go` | 新增 |
| 2 | SRv6 TE Policy & Locator/Local-SID 解析器 | `internal/bastion/parser/srv6.go` | 新增 |
| 3 | 接口详情与光模块 `transceiver verbose` 解析器 | `internal/bastion/parser/interface.go` | 新增 |
| 4 | IS-IS Peer、BGP Peer、BFD Session、路由表解析器 | `internal/bastion/parser/routing.go` | 新增 |
| 5 | 8 份华为 NE8000 真实格式 Golden 回显测试夹具 | `testdata/huawei_cli/*.txt` | 新增 |
| 6 | 将 `parser.NewDefaultRegistry()` 注入 `bastion.Gateway` | `cmd/server/main.go` | 修改 |

## 3. 数据库设计

本篇无新增或修改数据表（仅在 `complete == true` 时将结构化结果写入 `spec_02` 已建的 `ssh_exec_audits.parsed_jsonb` 列；降级为纯文本时 `parsed_jsonb` 保持 `NULL`）。

## 4. 冻结契约

### 4.1 导出符号
- `parser.NewDefaultRegistry() bastion.OutputParser`（实现 `Parse(command string, cleanedOutput string) (structured map[string]any, complete bool)`）
- 8 个独立解析函数导出：`ParseSRv6TePolicy`、`ParseSRv6LocatorAndSid`、`ParseTransceiverVerbose`、`ParseInterfaceDetail`、`ParseIsisPeer`、`ParseBgpPeer`、`ParseBfdSession`、`ParseRoutingEntry`

### 4.2 JSON 输出字段与二元降级契约（8 个解析器必填字段全冻结）
- `ParseTransceiverVerbose`：`interface`、`rx_power_dbm`、`tx_power_dbm`、`health_state`（`NORMAL`/`WARN`/`ALARM`）、`alarm_flags[]`（选填：`transceiver_type`、`rx_low_alarm_dbm`、`rx_low_warn_dbm`、`temperature_c`；当 `rx_low_alarm_dbm` 存在且 `rx_power_dbm <= rx_low_alarm_dbm` 时置 `ALARM`，当 `rx_low_warn_dbm` 存在且 `<= rx_low_warn_dbm` 时置 `WARN`，缺失告警阈值时回退默认阈值 `ALARM <= -20.0 dBm` / `WARN <= -16.0 dBm`）；
- `ParseSRv6TePolicy`：`policy_name`、`endpoint`、`oper_status`、`candidate_paths[]`（含 `preference`、`bfd_state`、`segment_list[]`、`down_reason`）；
- `ParseSRv6LocatorAndSid`：`locators[]`（含 `name`、`prefix`、`sids[]` 每项含 `sid`、`opcode`、`flavor`）；
- `ParseInterfaceDetail`：`interface`、`phy_state`、`proto_state`、`mtu`、`in_errors`、`out_errors`、`crc_errors`、`in_bps`、`out_bps`；
- `ParseIsisPeer`：`peers[]`（含 `process_id`、`system_id`、`interface`、`state`、`level`、`hold_time`）；
- `ParseBgpPeer`：`local_as`、`router_id`、`peers[]`（含 `peer_ip`、`remote_as`、`state`、`up_down`、`pref_rcvd`）；
- `ParseBfdSession`：`sessions[]`（含 `discriminator`、`peer_ip`、`interface`、`state`、`type`、`diagnostic`）；
- `ParseRoutingEntry`：`destination`、`vpn_instance`、`routes[]`（含 `prefix`、`protocol`、`preference`、`cost`、`next_hop`、`interface`）；
- **二元降级铁律**：
  - 未匹配到任何内置 8 条模板的合法命令（含 `ping`/`tracert`/非常用 `display`），直接返回 `(nil, false)`；
  - 虽命中模板但回显非空且核心必填字段提取失败（例如 VRP 补丁改了表头导致解析条目数为 0 而原文有有效数据行），也必须返回 `(nil, false)`，强制触发网关降级返回清洗后的纯文本 `output_format: "text"`，**严禁返回残缺或全空假 JSON**；
  - 明确识别到合法无数据提示（如 `Info: No BGP peer exists`、`Info: The specified interface does not exist`）视为完整解析（`complete = true`），返回空数组 `[]` 与 `empty_reason`。

### 4.3 错误语义
- 解析函数签名不向外抛 `error` 且严禁 `panic`；任何不可预期文本格式异常均通过 `recover` 或边界守卫降级为 `(nil, false)` 并记录 `slog.Debug`。

### 4.4 SQL 契约
- 无新增 SQL（沿用 `ssh_exec_audits.parsed_jsonb` JSONB 存储）。

## 5. 行为语义

- **华为简写命令归一化匹配**：支持华为简写命令（如 `dis int 100GE0/1/0 trans verb`、`dis sr ipv6 te-policy`、`dis bgp evpn peer`）自动展开匹配到对应解析器；
- **带管道过滤命令自动降级**：若命令包含 `| include` / `| exclude` / `| begin` 等人工过滤管道（可能裁掉了原表头导致列对齐失效），默认直接返回 `(nil, false)` 走纯文本返回，避免误解析；
- **光功率异常自动打标**：当 `rx_power_dbm <= rx_low_alarm_dbm` 时自动在 JSON 中置 `health_state = "ALARM"` 并填入 `RX_POWER_LOW_ALARM`，方便上游 AI 毫秒级定位灰故障；
- **空数组规范**：所有切片字段无记录时输出 `[]` 而非 `null`。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 准备 8 份华为 NE8000 VRPv8 标准输出夹具文件落位于 `testdata/huawei_cli/`
- [ ] T2: 实现 `registry.go`（含华为简写命令展开与带管道过滤直降文本策略）及 `srv6.go`、`interface.go`、`routing.go`
- [ ] T3: 为全部 8 个解析器编写 Golden 单元测试（覆盖正常、故障告警、合法空结果、畸形截断回显触发降级 `(nil, false)` 4 类场景）
- [ ] T4: 在 `cmd/server/main.go` 将默认解析器注册表注入 `bastion.Gateway`
- [ ] T5: 运行 `go test -race -cover ./internal/bastion/parser/...`

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：列出支持的 8 条华为 VRPv8 结构化解析命令清单与二元纯文本降级规则
- [ ] `changelog/v5/spec/README.md`：`V1-1C` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 光衰告警回显解析 | `internal/bastion/parser/interface_test.go` | `complete==true`, `rx_power_dbm==-19.2`, `health_state=="ALARM"` |
| SRv6 TE Policy 主备路径与 Down 原因解析 | `internal/bastion/parser/srv6_test.go` | `complete==true`，准确提取 `segment_list` SID 数组与 `down_reason` |
| ISIS/BGP/BFD/路由表与简写命令匹配 | `internal/bastion/parser/routing_test.go` | 简写 `dis bgp evpn peer` 准确路由；合法无邻居提示输出 `[]` 且 `complete==true` |
| 非高频命令、管道过滤与畸形截断文本降级 | `internal/bastion/parser/registry_test.go` | `ping -c 5`、`dis int \| inc up` 及乱码截断文本均不 panic 且返回 `(nil, false)` 触发纯文本降级 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./...` 全绿
- [ ] `internal/bastion/parser` 单测覆盖率 `≥ 85%`
- [ ] 8 条命令 Golden 测试与纯文本降级用例全部通过
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(bastion-parser): add Huawei VRPv8 JSON parsers with clean text fallback（spec 03，PR V1-1C）`
