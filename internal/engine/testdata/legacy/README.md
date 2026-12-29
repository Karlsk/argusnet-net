# 旧版 golden 对比（爆炸半径引擎）

本目录存放**旧版爆炸半径引擎**在真实 Neo4j 上的输出（golden），供当前引擎做回归对比，
回答“换成强类型图接口之后，爆炸半径的分析结果变没变”。

## 来源

| 项 | 值 |
|---|---|
| 采集的提交 | `d55f611`（2026-12-10，Neo4j Cypher 驱动时代） |
| 图库 | `neo4j:5.26.25` 一次性容器，`bolt://127.0.0.1:17687` |
| 采集日期 | 2026-12-24 |
| 采集次数 | 两次，内容逐项一致；入仓的是第二次 |

换提交重新采集时，必须同时改 `impact_legacy_test.go` 里的 `legacyGoldenCommit` 和本文件，不能悄悄换掉对比基线。

## 目录

```
testdata/legacy/
├── README.md
├── scenarios/<场景>.json   16 份，由 legacyScenarios（legacy_scenarios_test.go）导出
└── golden/<场景>.json      16 份，旧版引擎的输出，共 30 个请求
```

场景的唯一出处是 `legacyScenarios`，JSON 只是它的导出。`TestLegacyScenarios_ExportedFilesMatch` 校验两者一致，
所以不要手改 `scenarios/*.json`。

## 对比规则

`TestImpactEngine_LegacyGolden` 对每个请求把当前引擎的输出与 golden 逐项比较：

- **比较的**：`source_node`、`source_label`、`max_depth`、`summary`，`affected_nodes` / `affected_rels`，
  物理层、协议层、业务层的各列表（节点记成 `label:uri:distance`，关系记成 `type:from->to`），
  `spof_risks`，以及 `risk_score`、`blast_radius_level`、`suggested_actions`。
- **不比较的**：节点属性快照 `details`（属性直接来自图库，不含引擎逻辑，两个驱动返回的数值类型也不同）。
- **与顺序无关**：旧版引擎的节点与关系出自 map 遍历，顺序不稳定，所以各列表都按集合比较。
  当前引擎已在返回前统一排序（`impact_order.go`），对比规则不依赖这一点。
  golden 文件本身已排好序，只为了可读和可复现。

### 归一化

- 场景文件经 JSON 解码后，属性里的整数是 `float64`；加载时统一换成 `int64`，与两个图库读出来的类型一致。
- 关系为空的场景写成 `"relations": []`，不写 `null`。

## 预期差异

当前引擎与旧版只差 5 个请求，全部来自 SPOF 规则修订（07-1：剩余 0 条算 SPOF），差异写在场景请求的
`spof_removed` / `spof_added` 里，对比测试逐条核对来源。其余 25 个请求没有任何声明、逐项一致。

| 场景 | 请求 | 旧版 | 当前 | 差异 |
|---|---|---|---|---|
| `star_single_homed` | `device:S` 深度 2 | 25 MEDIUM | 75 CRITICAL | 新增 5 条“完全失联”（图边模型剩余 0 条） |
| `control_plane` | `device:D1` 深度 2 | 15 LOW | 25 MEDIUM | 新增 1 条“完全失联”（D2） |
| `mock_netbox`（基线为对照图） | `device:SN12346` 深度 3 | 25 MEDIUM | 45 HIGH | 新增 2 条“完全失联”（SN12345、SN12347） |
| `link_parallel` | `device:P` 深度 1 | 45 HIGH | 45 HIGH | 3 条告警由“退化为单点故障”改写为“完全失联” |
| `link_srlg` | `device:L` 深度 1 | 30 MEDIUM | 30 MEDIUM | 2 条告警由“退化为单点故障”改写为“完全失联” |

前三个请求的评分与级别变了：每条 SPOF 告警计 10 分。后两个只换措辞，条数不变。

**发现声明之外的差异时，先停下来查清楚，不要改引擎去迁就 golden，也不要改 golden 去迁就引擎。**

## 旧版引擎在多标签节点上的缺陷

旧版取 `labels(n)` 的最后一个元素当节点标签，而 Neo4j 不保证这个顺序。实测带继承链的节点
（`Resource` + `Device` 等）取回来都是 `Resource`：归不进任何层，也不参与 SPOF 判断和评分。
`mock_netbox` 三台设备作故障源，旧版给出的都是 0 台设备、0 分、LOW。

所以带继承链标签的场景在这份图上的 golden **不能当对比基线**，只作为缺陷证据保留。
处理办法是给它们各配一份**单标签对照图**（`*_single_label`，`ring4` 兼作 `multi_label` 的对照图）：
节点、关系、属性和请求完全相同，只把标签换成最具体的一个。对比时当前引擎读原图，旧版读对照图的 golden。

| 原场景 | 对照图（对比基线） |
|---|---|
| `multi_label` | `ring4` |
| `cross_layer` | `cross_layer_single_label` |
| `mock_netbox` | `mock_netbox_single_label` |

`TestLegacyGolden_LabelDefect` 固定这个缺陷：断言原图 golden 确实标错了节点，而对照图 golden 正常，
同时断言当前引擎在原图上按声明的最具体标签识别节点。换 Neo4j 版本重新采集后如果它失败，
说明标签的返回顺序变了，对照关系要重新评估。

## 旧版驱动的一个副作用

旧版 `BulkCreate` 按最具体标签给节点分组，组内每个节点都套用**第一个节点**的标签链。
`cross_layer` 里只有单标签的 `Core-R03` 因此被写成了 `Resource` + `Device`。
对照图里所有节点都是单标签，不受影响；场景导出时节点按 URI 排序，采集结果才可复现。

## 重新导出与重新采集

改了 `legacyScenarios` 之后：

```bash
# 1. 当前代码：重新导出场景文件
go test -tags legacycapture -run TestLegacyExport_Scenarios ./internal/engine/
```

```bash
# 2. 取旧版源码树，拷入格式定义、采集测试和场景文件（只测 engine 包，不需要前端构建产物）
git archive <提交> | tar -x -C <旧版目录>
cp internal/engine/legacy_format_test.go internal/engine/impact_legacy_capture_test.go <旧版目录>/internal/engine/
mkdir -p <旧版目录>/internal/engine/testdata/legacy
cp -R internal/engine/testdata/legacy/scenarios <旧版目录>/internal/engine/testdata/legacy/
```

```bash
# 3. 起一次性 Neo4j（密码自行生成，只经环境变量传入，不要写进文件或提交）
docker run --rm -d --name ndt-legacy-neo4j -p 127.0.0.1:17687:7687 -e NEO4J_AUTH=neo4j/<密码> neo4j:5.26.25
```

```bash
# 4. 在旧版目录里采集
NDT_LEGACY_NEO4J_URI=bolt://127.0.0.1:17687 NDT_LEGACY_NEO4J_PASSWORD=<密码> NDT_LEGACY_CAPTURE_COMMIT=<提交> \
go test -tags legacycapture -run TestLegacyCapture_Golden ./internal/engine/
```

```bash
# 5. 把 golden 拷回当前代码，停掉并删除容器
docker stop ndt-legacy-neo4j
```

采集测试没设环境变量时直接跳过，常规测试不会连 Neo4j。

## 相关测试

| 测试 | 作用 |
|---|---|
| `TestLegacyScenarios_ExportedFilesMatch` | 场景文件与内存定义一致 |
| `TestLegacyGolden_LabelDefect` | 固定旧版的多标签缺陷 |
| `TestImpactEngine_LegacyGolden` | 当前引擎与旧版 golden 逐项对比 |
| `TestLegacyExport_Scenarios`（`legacycapture` 标签） | 导出场景文件 |
| `TestLegacyCapture_Golden`（`legacycapture` 标签） | 在被采集的源码树里采集 golden |
