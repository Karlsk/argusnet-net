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
