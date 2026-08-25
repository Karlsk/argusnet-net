# 智能网络排障平台 (AIOps RCA) 第三方 API 对接文档

本文档用于指导第三方系统（如告警平台、工单系统、自愈自动化运维系统等）接入智能网络故障根因分析（RCA）引擎。

---

## 1. 整体对接架构与交互流程

排障服务采用 **异步任务化 (Task-Based) + 实时流式订阅 (SSE)** 的标准架构：

```
+------------------+                    +---------------------+
|   第三方系统     |                    |   AIOps 排障服务端  |
+------------------+                    +---------------------+
         |                                         |
         |  1. POST /api/v1/xw-rca/task/submit     | (毫秒级瞬间返回)
         |---------------------------------------->| 
         |<----------------------------------------| 
         |     返回 task_id, stream_url 等         |
         |                                         | 开启后台 Agent 异步排障
         |  2. GET /api/v1/xw-rca/task/{id}/stream | (LangGraph 引擎执行)
         |---------------------------------------->| 
         |<========================================| 
         |     SSE 实时打字机式推送 step / result  |
         |                                         |
         |  3. GET /api/v1/xw-rca/task/{id}/status | (可选: 轮询/查询快照)
         |---------------------------------------->|
         |<----------------------------------------|
         |     返回最新状态、所有步骤及根因结论    |
```

---

## 2. 接口详细规范

### 2.1 提交排障任务

- **接口地址**：`POST /api/v1/xw-rca/task/submit`
- **请求格式**：`application/json`
- **响应格式**：`application/json`
- **功能说明**：提交网络告警或故障诊断请求，立刻返回分配的全局 `task_id`，并在后台无阻塞拉起 AI 排障引擎。

#### 请求 Body 参数

| 字段名 | 类型 | 必填 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| `workflow_id` | String | 否 | `nightgate_analysis` | 调用的工作流 ID，默认为智能告警排查工作流 `nightgate_analysis` |
| `alert_json` | Object | 否 | - | 结构化告警参数（推荐），格式如：`{"symptom": "...", "device": "..."}` |
| `input` | String | 否 | - | 自然语言故障描述或告警字符串（`alert_json` 为空时会自动解析 `input`） |
| `event_id` | String | 否 | - | 关联的第三方告警事件 ID |

#### cURL 调用示例
```bash
curl -X POST "http://<SERVER_IP>:7801/api/v1/xw-rca/task/submit" \
  -H "Content-Type: application/json" \
  -d '{
    "workflow_id": "nightgate_analysis",
    "alert_json": {
      "symptom": "2026-08-18 BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]",
      "device": "NJ-SCT-R01"
    }
  }'
```

#### 响应示例 (`HTTP 200`)
```json
{
  "code": 0,
  "data": {
    "task_id": "rca_1787046958_493c9aa1e3",
    "workflow_id": "nightgate_analysis",
    "status": "running",
    "create_time": "2026-08-19 10:30:00",
    "stream_url": "/api/v1/xw-rca/task/rca_1787046958_493c9aa1e3/stream",
    "status_url": "/api/v1/xw-rca/task/rca_1787046958_493c9aa1e3/status"
  },
  "msg": "排障任务已提交，请通过 stream_url 订阅实时步骤或通过 status_url 查询结果"
}
```

---

### 2.2 订阅实时步骤流 (SSE)

- **接口地址**：`GET /api/v1/xw-rca/task/{task_id}/stream`
- **协议说明**：**Server-Sent Events (SSE)**，Content-Type 为 `text/event-stream`
- **功能说明**：建立长连接订阅排障 Agent 的实时思维推导、MCP 工具下发与步骤日志。
- **特性**：**支持断线重连**。重新连接时，服务端会先自动回放所有历史已完成的步骤，再无缝推送最新步骤。

#### 数据包格式说明
每条消息格式为：`data: {"event": "<EVENT_TYPE>", "data": <PAYLOAD>}\n\n`

推送包含三种事件类型 (`event`)：

1. **`event: step`**：每完成一个排障节点（分诊、SOP 规划、设备 CLI 下发等）时推送。
   ```json
   data: {
     "event": "step",
     "data": {
       "node_name": "controller_work",
       "node_type": "controller_work",
       "exec_type": "mcp",
       "mcp_tool": "sdn_bgp_nbr",
       "llm_model": "deepseek-v4-flash",
       "elapsed_ms": 15897,
       "step_result": "获取BGP NBR信息: {\"local_ip\": \"192.168.169.1\", \"peer_device\": [{\"node_name\": \"NJ-SCT-R02\"}]}",
       "next_step": "获取本端BGP邻居状态",
       "error": null
     }
   }
   ```

2. **`event: result`**：全流程排障完成时推送，包含最终诊断报告与根因分析结论。
   ```json
   data: {
     "event": "result",
     "data": {
       "task_id": "rca_1787046958_493c9aa1e3",
       "final_conclusion": "经过双端 BGP 配置与状态对比，发现设备 NJ-SCT-R01 与 NJ-SCT-R02 的 BGP 邻居配置正常，会话处于 Established 状态...",
       "total_circles": 1,
       "steps": [ ...全量步骤历史... ]
     }
   }
   ```

3. **`event: error`**：排障异常终止时推送。
   ```json
   data: {
     "event": "error",
     "message": "连接设备控制器超时"
   }
   ```

#### JavaScript (Web / Node.js) 对接代码示例
```javascript
const taskId = "rca_1787046958_493c9aa1e3";
const eventSource = new EventSource(`/api/v1/xw-rca/task/${taskId}/stream`);

eventSource.onmessage = (event) => {
  const payload = JSON.parse(event.data);
  if (payload.event === 'step') {
    console.log("收到实时排障步骤:", payload.data.node_name, payload.data.step_result);
  } else if (payload.event === 'result') {
    console.log("排障完成，最终根因:", payload.data.final_conclusion);
    eventSource.close(); // 结束订阅
  } else if (payload.event === 'error') {
    console.error("排障失败:", payload.message);
    eventSource.close();
  }
};
```

---

### 2.3 查询任务状态与最终结果 (快照轮询)

- **接口地址**：`GET /api/v1/xw-rca/task/{task_id}/status`
- **请求格式**：`HTTP GET`
- **响应格式**：`application/json`
- **功能说明**：一次性拉取指定任务当前的执行状态、全量步骤历史及最终根因结论（适合后台轮询、大盘展示或历史回顾）。

#### URL 参数

| 参数名 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `task_id` | String | 是 | 提交任务时获取到的任务 ID |

#### cURL 调用示例
```bash
curl -X GET "http://<SERVER_IP>:7801/api/v1/xw-rca/task/rca_1787046958_493c9aa1e3/status"
```

#### 响应示例 (`HTTP 200`)
```json
{
  "code": 0,
  "data": {
    "task_id": "rca_1787046958_493c9aa1e3",
    "workflow_id": "nightgate_analysis",
    "status": "completed",
    "create_time": "2026-08-19 10:30:00",
    "step_count": 10,
    "steps": [
      {
        "node_name": "triage",
        "node_type": "triage",
        "elapsed_ms": 10231,
        "step_result": "分诊类型: single..."
      },
      {
        "node_name": "device_work",
        "node_type": "device_work",
        "elapsed_ms": 25874,
        "step_result": "[设备 NJ-SCT-R01] 执行 display current-configuration..."
      }
    ],
    "result": {
      "task_id": "rca_1787046958_493c9aa1e3",
      "final_conclusion": "两端 BGP 会话处于 Established 状态，网络无故障。",
      "total_circles": 1
    },
    "error": null
  },
  "msg": null
}
```

---

## 3. 常见状态码 (`status`) 说明

| 状态码 | 说明 |
| :--- | :--- |
| `running` | 任务已创建，排障 Agent 正在后台并发执行中 |
| `completed` | 排障任务已顺利完成，`result` 字段中有完整的诊断报告与根因 |
| `failed` | 排障任务执行异常（如设备不可达、网关报错等），`error` 字段中有错误详情 |
å# 智能排障平台 (XW-RCA) 任务接口文档

本文档供第三方系统对接 **XW-RCA 排障任务实时流 (SSE)** 与 **任务状态查询 (Status)** 接口。

---

## 1. 核心改造与对接规则说明

### 1.1 双阶段状态推送（思考过程展示）
每个工作流节点在执行生命周期中会触发 **2 次** 步骤事件（`event: step`）：
1. **开始阶段 (`status: "running"`)**：节点刚触发时发送。`elapsed_ms` 为 0，`step_result` 为 `"正在思考/执行中..."`，第三方前端可据此渲染“正在思考中”的动画或图标。
2. **结束阶段 (`status: "completed"` 或 `"failed"`)**：节点执行完成后发送。包含节点实际执行耗时（`elapsed_ms`）、节点输出数据（`output_data`）、提炼结论（`step_result`）或报错信息（`error`）。

### 1.2 步骤唯一标识 (`step_id`) 与原位更新规则
- 每个节点单次执行拥有全局唯一的字符串 ID `step_id`（格式为 `step_xxxxxxxxxxxx`）。
- 同一个节点在 `running` 和 `completed` 阶段发送的事件拥有 **完全相同的 `step_id`**。
- **第三方处理规则**：
  - 当收到 `event: step` 数据包时，请根据 `step_id` 匹配本地保存的步骤列表。
  - 若已存在相同 `step_id` 的记录，请对该条记录进行 **原位属性更新 (In-place Update / Object.assign)**；
  - 若不存在，则将该 step 追加到本地列表末尾。

---

## 2. 接口定义

### 2.1 订阅排障任务实时步骤流 (SSE)

- **HTTP 请求**：`GET /api/v1/xw-rca/task/{task_id}/stream`
- **请求头**：`Accept: text/event-stream`
- **响应头**：`Content-Type: text/event-stream`

#### 数据帧事件类型说明

流数据采用标准的 Server-Sent Events 格式（`data: { "event": "...", "data": ... }\n\n`）。

##### Event A: `event: "step"` (步骤节点状态)

单次事件的数据结构：

```json
{
  "event": "step",
  "data": {
    "step_id": "step_00c9c8d8e600",
    "status": "running",                  // running | completed | failed
    "node_name": "triage",                // 节点名称
    "node_type": "triage",                // 节点类型标识 (纯小写: triage, plan, llm_reflection, controller_work, device_work 等)
    "exec_type": "llm",                  // 执行类型: llm (大模型驱动) | mcp (工具/设备指令调用) | other (流程路由/节点调度)
    "mcp_tool": "sdn_device_by_name",     // 关联的 MCP 工具名称（若无则为 null）
    "llm_model": "deepseek-v4-flash",     // 关联的大模型名称（若无则为 null）
    "elapsed_ms": 0,                      // 节点执行耗时（毫秒，running 时为 0）
    "step_result": "正在思考/执行中...",    // 提炼的状态结论/提示
    "input_data": {                       // 节点输入数据字典
      "symptom": "2026-08-11 BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]"
    },
    "output_data": null,                  // 节点输出数据字典（running 时为 null，completed 时有值）
    "next_step": null,                    // 条件路由下一步计划节点
    "error": null                         // 异常报错信息（仅 status="failed" 时有值）
  }
}
```

**状态变更推送对比示例：**

1. **节点开始推送 (`status: running`)**：
```json
data: {"event": "step", "data": {"step_id": "step_00c9c8d8e600", "status": "running", "node_name": "triage", "node_type": "triage", "exec_type": "llm", "mcp_tool": "sdn_device_by_name", "llm_model": "deepseek-v4-flash", "elapsed_ms": 0, "step_result": "正在思考/执行中...", "input_data": {"symptom": "..."}, "output_data": null, "next_step": null, "error": null}}
```


```2. **节点完成推送 (`status: completed`)**：
```json
data: {"event": "step", "data": {"step_id": "step_00c9c8d8e600", "status": "completed", "node_name": "triage", "node_type": "triage", "exec_type": "llm", "mcp_tool": "sdn_device_by_name", "llm_model": "deepseek-v4-flash", "elapsed_ms": 7417, "step_result": "完成分诊，拆解1个子问题: bgp_peer_down (NJ-SCT-R01)", "input_data": {"symptom": "..."}, "output_data": {"sub_problems": [...]}, "next_step": null, "error": null}}

##### Event B: `event: "result"` (整体任务成功完成)

```json
data: {
  "event": "result",
  "data": {
    "final_conclusion": "故障原因：NJ-SCT-R01 设备的 BGP 邻居配置错误...",
    "aggregate_result": {
      "root_cause": "NJ-SCT-R01 BGP Peer 状态异常",
      "confidence": 0.95
    },
    "total_circles": 1
  }
}
```

##### Event C: `event: "error"` (任务全局执行异常)

```json
data: {
  "event": "error",
  "message": "工作流执行异常: 连接 MCP Server 超时"
}
```

---

### 2.2 查询排障任务状态与完整结果 (Status 轮询接口)

- **HTTP 请求**：`GET /api/v1/xw-rca/task/{task_id}/status`
- **响应格式**：`application/json`

#### 响应示例 (JSON)

```json
{
  "code": 0,
  "data": {
    "task_id": "rca_1724548600_ab12cd34ef",
    "workflow_id": "nightgate_analysis",
    "status": "completed",                // pending | running | completed | failed
    "create_time": "2026-08-25 09:30:00",
    "step_count": 4,                      // 当前步骤数量（相同 step_id 已合并）
    "steps": [                            // 完整步骤列表（按 step_id 原位合并后的最新快照）
      {
        "step_id": "step_00c9c8d8e600",
        "status": "completed",
        "node_name": "triage",
        "node_type": "triage",
        "exec_type": "llm",
        "mcp_tool": "sdn_device_by_name",
        "llm_model": "deepseek-v4-flash",
        "elapsed_ms": 7417,
        "step_result": "完成分诊，拆解1个子问题: bgp_peer_down (NJ-SCT-R01)",
        "input_data": { ... },
        "output_data": { ... },
        "error": null
      }
    ],
    "result": {                           // 仅在 status 为 completed 时有值
      "final_conclusion": "...",
      "aggregate_result": { ... }
    },
    "error": null                         // 仅在 status 为 failed 时有值
  },
  "msg": null
}
```

---

## 3. 第三方客户端对接示例代码 (JavaScript / ES6)

```javascript
// 示例：在前端通过 Fetch API 订阅 SSE 流并实时更新 UI 步骤卡片
async function subscribeRcaStream(taskId) {
  const stepsList = []; // 本地保存的步骤列表

  const response = await fetch(`/api/v1/xw-rca/task/${taskId}/stream`, {
    headers: { 'Accept': 'text/event-stream' }
  });

  const reader = response.body.getReader();
  const decoder = new TextDecoder('utf-8');
  let buffer = '';

  while (true) {
    const { value, done } = await reader.read();
    if (done) break;

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split('\n');
    buffer = lines.pop() || '';

    for (const line of lines) {
      const cleaned = line.trim();
      if (cleaned.startsWith('data: ')) {
        const rawJson = cleaned.substring(6);
        const parsed = JSON.parse(rawJson);

        if (parsed.event === 'step') {
          const stepData = parsed.data;

          // 核心：基于 step_id 查找本地已知节点并原位更新
          const existingIdx = stepsList.findIndex(s => s.step_id === stepData.step_id);
          if (existingIdx >= 0) {
            // 原位更新已有卡片（将 status 由 running 变为 completed，更新 elapsed_ms 和 output_data）
            Object.assign(stepsList[existingIdx], stepData);
          } else {
            // 追加新节点卡片
            stepsList.push(stepData);
          }

          // 触发 UI 界面刷新渲染
          renderTimeline(stepsList);

        } else if (parsed.event === 'result') {
          console.log('排障成功完成，最终结论：', parsed.data);
        } else if (parsed.event === 'error') {
          console.error('排障任务异常：', parsed.message);
        }
      }
    }
  }
}
```
