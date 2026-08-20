# 网络数字孪生平台 — 外部 SOP 排障诊断服务对接规范

> **文档版本**: `v1.0.0`  
> **适用对象**: SOP 服务提供方 / 算法与自动化运维开发团队  
> **协议类型**: HTTP/1.1 or HTTP/2 POST + SSE (`text/event-stream`) / Chunked JSON

---

## 1. 对接概述与调用链路

网络数字孪生平台（Network Digital Twin Platform）在通过告警治理引擎完成告警收敛并生成聚合事件（Incident）后，会发起针对该事件的根因排查（RCA）。

排障过程采用 **SOP（Standard Operating Procedure）节点流水线** 模式。平台将事件上下文发送给 SOP 服务，SOP 服务在执行排障工作流时，**每经过并完成一个节点，均以流式（Stream）的方式实时向平台推送该节点的执行结果、指标数据与排查日志**，并在最后推送最终根因判定报告与自愈建议。

```mermaid
sequenceDiagram
    autonumber
    participant Front as 前端 Web UI (RCAModal)
    participant Twin as 数字孪生平台 (Go Server)
    participant SOP as 外部 SOP 排障服务 (您的服务)

    Front->>Twin: GET /api/v1/rca/analyze/stream?incident_id=xxx (SSE)
    Twin->>SOP: POST ${sop.endpoint} (JSON Body + Accept: text/event-stream)
    
    loop SOP 节点逐步推进
        SOP-->>Twin: data: {"event": "node_start", "node": {...}}
        Twin-->>Front: data: {"event": "node_start", "node": {...}}
        Note over SOP: 执行节点排查（如光功率探测、协议诊断）
        SOP-->>Twin: data: {"event": "node_complete", "node": {...}}
        Twin-->>Front: data: {"event": "node_complete", "node": {...}}
    end

    SOP-->>Twin: data: {"event": "rca_finished", "result": {...}}
    Twin-->>Front: data: {"event": "rca_finished", "result": {...}}
    Front->>Front: 渲染完整根因报告与自愈预案
```

---

## 2. 接口调用规范

### 2.1 请求定义

- **请求方法**: `POST`
- **请求地址**: 由平台在 `configs/config.yaml` 的 `sop.endpoint` 中配置（例如 `http://<sop-host>:<port>/api/v1/sop/analyze`）
- **请求头 (Headers)**:

| Header 名称 | 必填 | 取值示例 | 说明 |
| :--- | :---: | :--- | :--- |
| `Content-Type` | **是** | `application/json` | 请求体格式 |
| `Accept` | **是** | `text/event-stream, application/json` | 声明平台支持接收 SSE 流式响应 |
| `Authorization` | 否 | `Bearer <api_key>` | 当平台配置了 `sop.api_key` 时自动附带 |

---

### 2.2 请求体格式 (`SOPAnalyzeRequest`)

平台发起调用时传入的 JSON 报文示例：

```json
{
  "incident_id": "inc-20260819-001",
  "title": "[interface:pe-01:ge-0-0-1] 端口物理中断与 ISIS 邻居丢失故障事件",
  "severity": "critical",
  "primary_uri": "interface:pe-01:ge-0-0-1",
  "affected_uris": [
    "interface:pe-01:ge-0-0-1",
    "device:pe-router-01",
    "device:p-core-02",
    "network_slice:slice-1001"
  ],
  "alerts": [
    {
      "fingerprint": "a3f81c9...",
      "entity_uri": "interface:pe-01:ge-0-0-1",
      "entity_type": "Interface",
      "source": "controller",
      "name": "LinkDown",
      "severity": "critical",
      "started_at": "2026-08-19T10:15:30Z",
      "last_seen_at": "2026-08-19T10:18:10Z",
      "count": 5,
      "flap_count": 2,
      "labels": {
        "device": "pe-router-01",
        "interface": "ge-0-0-1",
        "region": "core-dc"
      },
      "description": "Interface GigabitEthernet0/0/1 Physical Link Down"
    },
    {
      "fingerprint": "b7e29a1...",
      "entity_uri": "device:pe-router-01",
      "entity_type": "Device",
      "source": "controller",
      "name": "ISISAdjacencyDown",
      "severity": "major",
      "started_at": "2026-08-19T10:15:32Z",
      "last_seen_at": "2026-08-19T10:15:32Z",
      "count": 1,
      "flap_count": 0,
      "labels": {
        "peer": "p-core-02",
        "area": "49.0001"
      },
      "description": "ISIS adjacency lost with neighbor p-core-02"
    }
  ],
  "window_start": "2026-08-19T10:10:00Z",
  "window_end": "2026-08-19T10:20:00Z"
}
```

#### 请求字段说明：

| 字段 | 类型 | 说明 |
| :--- | :--- | :--- |
| `incident_id` | `string` | 聚合事件唯一 ID |
| `title` | `string` | 聚合事件标题 |
| `severity` | `string` | 事件最高严重等级（`critical` / `major` / `minor` / `warning` / `info`） |
| `primary_uri` | `string` | 归一化推导出的**首要故障源实体 URI**（如接口、设备或链路） |
| `affected_uris` | `string[]` | 受影响波及的所有实体 URI 列表 |
| `alerts` | `NormalizedAlert[]` | 本次聚合事件收敛的所有归一化原始告警明细列表 |
| `alerts[].fingerprint` | `string` | 告警 SHA256 唯一指纹 |
| `alerts[].count` | `number` | 该告警在窗口内重复发生的次数 |
| `alerts[].flap_count` | `number` | 告警 Flap 状态震荡翻转次数 |
| `window_start` | `string (ISO8601)` | 告警归并滑动时间窗口起点 |
| `window_end` | `string (ISO8601)` | 告警归并滑动时间窗口终点 |

---

## 3. 流式响应规范 (SOP Stream Protocol)

### 3.1 响应头要求
SOP 服务在接收到请求后，**应立即返回 HTTP 200/202**，并设置以下 Headers 保持长连接流式输出：
```http
HTTP/1.1 200 OK
Content-Type: text/event-stream; charset=utf-8
Cache-Control: no-cache
Connection: keep-alive
X-Accel-Buffering: no
```

> **注意**：每个推送事件格式为标准 SSE 规范：`data: <JSON>\n\n`。

---

### 3.2 节点执行事件类型 (`event`)

SOP 推进过程中，主要有以下 4 种事件：

| 事件类型 (`event`) | 触发时机 | 核心载荷 |
| :--- | :--- | :--- |
| `node_start` | SOP 某个排查节点**开始执行**时发送 | `node` 对象（`status: "running"`） |
| `node_complete` | 该排查节点**执行完毕**时发送 | `node` 对象（`status: "success"` / `"failed"`, 包含结果指标） |
| `rca_finished` | 全部 SOP 节点完成，输出**最终根因报告** | `result` 对象 |
| `error` | 排障过程中发生严重不可恢复异常时 | `error` 字符串 |

---

### 3.3 事件报文详细定义与示例

#### ① 节点开始执行 (`node_start`)
```sse
data: {"event":"node_start","node":{"id":"node-optics-probe","name":"光模块接收功率与误码探测","category":"telemetry","status":"running","summary":"正在通过遥测/SNMP采集端口光衰与误码流...","logs":["[10:20:01] 建立 Telemetry 连接, 目标端口 interface:pe-01:ge-0-0-1"]},"timestamp_ms":1771381201000}

```

#### ② 节点执行完成 (`node_complete`)
```sse
data: {"event":"node_complete","node":{"id":"node-optics-probe","name":"光模块接收功率与误码探测","category":"telemetry","status":"success","duration_ms":240,"summary":"检测到接收光功率断崖式突降 (-34.2 dBm < 阈值 -28.0 dBm)","details":{"rx_power":"-34.2 dBm (严重告警)","tx_power":"-2.1 dBm (正常)","crc_errors":"4892 pkts/s","loss_rate":"100%"},"logs":["[10:20:01] 建立 Telemetry 连接...","[10:20:01] 采集完成: Rx 光功率为 -34.2dBm, 触发阈值越限判定"]},"timestamp_ms":1771381201240}

```

#### ③ 最终根因判定报告 (`rca_finished`)
```sse
data: {"event":"rca_finished","result":{"incident_id":"inc-20260819-001","root_cause_uri":"interface:pe-01:ge-0-0-1","root_cause_type":"Physical_Optical_Fiber_Fault","title":"[根因判定] interface:pe-01:ge-0-0-1 光纤物理中断 / 光衰劣化","description":"SOP 引擎综合 5 个诊断节点判定：interface:pe-01:ge-0-0-1 出现光功率断崖式下跌 (-34.2dBm)，底层光纤损坏引发后续 ISIS 邻居丢失与业务切片震荡。","confidence":96,"impact_scope":["network_slice:slice-1001","device:pe-router-01","device:p-core-02"],"mitigation_action":"下发 SRv6 Policy 动态切流指令，将受损业务切片流量旁路至备用链路 Path-B，并生成光缆抢修工单","completed_at":"2026-08-19T10:20:03Z"},"timestamp_ms":1771381203000}

```

---

## 4. 数据结构字段详细约束

### 4.1 `RCASOPNode` 结构体

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :---: | :--- |
| `id` | `string` | **是** | 节点唯一标识（如 `node-topo-loc`, `node-bgp-check`） |
| `name` | `string` | **是** | 节点显示名称（前端步骤条展示，如 `拓扑实体与影响邻域回溯`） |
| `category` | `string` | 否 | 节点分类：`topology` (拓扑) / `telemetry` (遥测) / `protocol` (协议) / `change` (变更) / `ai_decision` (决策) |
| `status` | `string` | **是** | 节点状态：`waiting` (等待中) / `running` (执行中) / `success` (成功) / `failed` (失败) |
| `duration_ms` | `number` | 否 | 节点执行耗时（毫秒） |
| `summary` | `string` | **是** | 节点执行结果摘要（1-2 句话） |
| `details` | `object` | 否 | 结构化关键指标/字段（**前端会自动将其渲染为键值对表格展示**，可放光功率、丢包率、协议状态等） |
| `logs` | `string[]` | 否 | 该节点的排障调试日志列表（前端提供折叠查看） |

---

### 4.2 `RCAResult` 最终报告结构体

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :---: | :--- |
| `incident_id` | `string` | **是** | 关联的 Incident ID |
| `root_cause_uri` | `string` | **是** | 最终判定的根因实体 URI（如 `interface:pe-01:ge-0-0-1`） |
| `root_cause_type` | `string` | **是** | 故障类型分类标识（如 `Physical_Fiber_Fault`, `BGP_Flapping_Storm`） |
| `title` | `string` | **是** | 报告主标题 |
| `description` | `string` | **是** | 根因结论详细分析说明 |
| `confidence` | `number` | **是** | 置信度评分（**0 ~ 100 整数**，前端会渲染环形进度图） |
| `impact_scope` | `string[]` | 否 | 波及的切片/业务/设备 URI 列表（前端自动渲染为标签） |
| `mitigation_action`| `string` | **是** | 推荐的可执行自愈/处置预案说明（如“下发 SRv6 算路切流至备用链路”） |
| `completed_at` | `string` | **是** | 完成时间（ISO8601 格式） |

---

## 5. 推荐的 Python / Go / FastAPI 实现模版

### 5.1 Python FastAPI 参考实现

```python
import json
import asyncio
from fastapi import FastAPI, Request
from fastapi.responses import StreamingResponse

app = FastAPI()

@app.post("/api/v1/sop/analyze")
async def analyze_incident_stream(request: Request):
    req_data = await request.json()
    incident_id = req_data.get("incident_id")
    primary_uri = req_data.get("primary_uri")

    async def event_generator():
        # 1. 节点 1: 遥测探测
        node1_start = {
            "event": "node_start",
            "node": {"id": "node-1", "name": "光模块遥测指标探测", "status": "running", "logs": ["开始采集光模块指标..."]}
        }
        yield f"data: {json.dumps(node1_start)}\n\n"
        await asyncio.sleep(0.5)

        node1_complete = {
            "event": "node_complete",
            "node": {
                "id": "node-1",
                "name": "光模块遥测指标探测",
                "status": "success",
                "duration_ms": 180,
                "summary": "Rx 光功率为 -34.2 dBm (严重超限)",
                "details": {"rx_power": "-34.2 dBm", "crc_errors": "4892 pkts/s"},
                "logs": ["采集完毕: 判定为物理收发光衰异常"]
            }
        }
        yield f"data: {json.dumps(node1_complete)}\n\n"
        await asyncio.sleep(0.5)

        # 2. 节点 2: 协议诊断
        node2_start = {
            "event": "node_start",
            "node": {"id": "node-2", "name": "ISIS/BGP 控制面状态核查", "status": "running", "logs": ["检查协议会话状态..."]}
        }
        yield f"data: {json.dumps(node2_start)}\n\n"
        await asyncio.sleep(0.5)

        node2_complete = {
            "event": "node_complete",
            "node": {
                "id": "node-2",
                "name": "ISIS/BGP 控制面状态核查",
                "status": "success",
                "duration_ms": 150,
                "summary": "物理 Down 导致邻接丢失，次生告警已收敛",
                "details": {"isis_state": "DOWN", "bgp_session": "IDLE"},
                "logs": ["确认协议震荡由底层物理中断引发"]
            }
        }
        yield f"data: {json.dumps(node2_complete)}\n\n"
        await asyncio.sleep(0.5)

        # 3. 输出最终根因报告
        final_result = {
            "event": "rca_finished",
            "result": {
                "incident_id": incident_id,
                "root_cause_uri": primary_uri,
                "root_cause_type": "Physical_Fiber_Fault",
                "title": f"[根因判定] {primary_uri} 光纤劣化 / 物理中断",
                "description": f"经 SOP 流水线判定，{primary_uri} 发生光功率异常中断，引发控制面衍生告警。",
                "confidence": 96,
                "impact_scope": req_data.get("affected_uris", []),
                "mitigation_action": "下发 SRv6 Policy 动态切流至备用链路 Path-B",
                "completed_at": "2026-08-19T10:20:00Z"
            }
        }
        yield f"data: {json.dumps(final_result)}\n\n"

    return StreamingResponse(event_generator(), media_type="text/event-stream")
```

---

## 6. 联调注意事项

1. **Flush 与缓冲设置**：
   - 如果 SOP 服务使用了 Nginx / 网关反向代理，请务必在网关配置 `proxy_buffering off;`，避免网关缓存流式输出导致前端无法按步骤实时刷新。
2. **容错机制 (Fallback)**：
   - 当 SOP 服务未就绪或发生 5xx 错误时，数字孪生平台会自动降级到本地内置的确定性规则引擎，不会导致前端报错崩溃。
3. **超时时间**：
   - 平台默认配置的 SOP 请求超时时间为 `30秒`（可在 `configs/config.yaml` 的 `sop.timeout_seconds` 中调大）。
