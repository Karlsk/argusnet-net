# 📡 AIOps 智能排障任务 API 接口文档 (RESTful & SSE)

本文档面向第三方平台与上层运维系统，详细说明 AIOps 智能排障任务的 4 个核心对接接口规范：**任务执行提交**、**SSE 实时流式订阅 (重点详述)**、**任务状态与结果查询**、以及**中途取消任务**，并基于系统实际运行日志 `output.log` 提供端到端的真实报文全链路解析。

---

## 目录
- [1. 接口概览与时序](#1-接口概览与时序)
  - [1.1 核心 API 清单](#11-核心-api-清单)
  - [1.2 全流程交互时序图](#12-全流程交互时序图)
- [2. 四大核心接口定义](#2-四大核心接口定义)
  - [2.1 任务执行：POST /api/v1/xw-rca/task/submit](#21-任务执行post-apiv1xw-rcatasksubmit)
  - [2.2 实时订阅：GET /api/v1/xw-rca/task/{task_id}/stream (重点·完整数据结构)](#22-实时订阅get-apiv1xw-rcatasktask_idstream-重点完整数据结构)
  - [2.3 状态查询：GET /api/v1/xw-rca/task/{task_id}/status](#23-状态查询get-apiv1xw-rcatasktask_idstatus)
  - [2.4 任务取消：POST /api/v1/xw-rca/task/{task_id}/cancel](#24-任务取消post-apiv1xw-rcatasktask_idcancel)
- [3. 真实排障全链路报文实录 (基于 output.log 真实日志)](#3-真实排障全链路报文实录-基于-outputlog-真实日志)
  - [3.1 阶段一：任务启动与多故障智能分诊 (`task_start` + `triage_alert`)](#31-阶段一任务启动与多故障智能分诊)
  - [3.2 阶段二：并发子工作流执行与设备 CLI 下发 (BGP 与 IS-IS 并行排障)](#32-阶段二并发子工作流执行与设备-cli-下发)
  - [3.3 阶段三：全局汇总与终极 RCA 报告 (`aggregate_summary` + `result`)](#33-阶段三全局汇总与终极-rca-报告)

---

## 1. 接口概览与时序

### 1.1 核心 API 清单

| 序号 | 功能模块 | 接口路径 | 请求方式 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| **1** | **任务执行** | `/api/v1/xw-rca/task/submit` | `POST` | 异步提交排障任务，生成 `task_id`，立即返回订阅与查询 URL |
| **2** | **实时订阅** | `/api/v1/xw-rca/task/{task_id}/stream` | `GET` | **核心接口 (SSE)**：实时接收节点推导、设备下发、思考链及最终 RCA 报告 |
| **3** | **状态查询** | `/api/v1/xw-rca/task/{task_id}/status` | `GET` | 轮询查询任务状态、累计步骤与终态诊断结果（适合不支持 SSE 的场景） |
| **4** | **任务取消** | `/api/v1/xw-rca/task/{task_id}/cancel` | `POST` | 中途中断正在运行的排障任务，停止后续节点执行并广播取消事件 |

### 1.2 全流程交互时序图

```mermaid
sequenceDiagram
    autonumber
    actor Client as 第三方运维平台
    participant Gateway as AIOps API 网关
    participant Engine as 排障引擎 (LLM + SOP + MCP)

    Client->>Gateway: 1. POST /api/v1/xw-rca/task/submit (提交复合告警)
    Gateway-->>Client: 返回 200 OK (含 task_id, stream_url, status_url)
    
    par 核心通道：SSE 实时流式订阅
        Client->>Gateway: 2. GET /api/v1/xw-rca/task/{task_id}/stream
        Gateway-->>Client: event: step (task_start 系统启动)
        Engine->>Gateway: 告警分诊完成 (拆解为 BGP 与 IS-IS 并行子任务)
        Gateway-->>Client: event: step (triage_alert 分诊大模型推导)
        
        par 子任务1: BGP排障
            Engine->>Gateway: 控制器查询 + 设备CLI下发
            Gateway-->>Client: event: step (sub_workflow_id: bgp_peer_down_xxx)
        and 子任务2: ISIS排障
            Engine->>Gateway: SOP规划 + 端口状态核查
            Gateway-->>Client: event: step (sub_workflow_id: isis_neighbor_down_xxx)
        end

        Engine->>Gateway: 全局汇总闭环
        Gateway-->>Client: event: step (aggregate_summary 汇总推导)
        Gateway-->>Client: event: result (推送完整 Markdown RCA 报告并关闭连接)
    and 轮询通道：HTTP Status (备用)
        loop 轮询
            Client->>Gateway: 3. GET /api/v1/xw-rca/task/{task_id}/status
            Gateway-->>Client: 返回 running / completed 状态与累计步骤
        end
    and 异常/主动终止通道
        Client->>Gateway: 4. POST /api/v1/xw-rca/task/{task_id}/cancel
        Gateway->>Engine: 取消正在运行的后台协程
        Gateway-->>Client: event: error (任务已被用户中途取消)
    end
```

---

## 2. 四大核心接口定义

### 2.1 任务执行：`POST /api/v1/xw-rca/task/submit`

提交原始故障告警文本或结构化 JSON，触发异步排障工作流引擎。系统将在后台创建任务并分配协程执行，立即返回任务凭据及后续操作 URL。

- **接口路径**: `POST /api/v1/xw-rca/task/submit` *(别名路径：`POST /api/v1/xw-rca/task`)*
- **请求类型**: `application/json`
- **响应类型**: `application/json`

#### 1. 请求参数 (Request Body)

```typescript
interface XwRcaRequest {
  workflow_id: string;                      // 工作流模板 ID (必填)
  input: string;                            // 通用故障描述或告警文本 (必填)
  alert_json?: Record<string, any> | null;  // 标准化告警 JSON (可选，作为分诊直接输入)
  event_id?: number | null;                 // 多圈次故障事件 ID (可选，特定工作流使用)
  landing_star_event?: Record<string, any> | null; // 扩展故障详情 (可选)
}
```

```json
{
  "workflow_id": "nightgate_analysis",
  "input": "2026-09-09 设备NJ-SCT-R01发生故障： BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]； ISIS邻居Down [NJ-SCT-R01, Instance: , CircuitId: , IfIndex: 586, LspId: 17:20:16:01:10:04:00:00]",
  "alert_json": {
    "device": "NJ-SCT-R01",
    "symptom": "2026-09-09 设备NJ-SCT-R01发生故障： BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]； ISIS邻居Down [NJ-SCT-R01, Instance: , CircuitId: , IfIndex: 586, LspId: 17:20:16:01:10:04:00:00]"
  },
  "event_id": null,
  "landing_star_event": null
}
```

| 字段名 | 类型 | 必填 | 说明 | 示例 |
| :--- | :--- | :--- | :--- | :--- |
| `workflow_id` | `string` | **是** | 排障工作流模板 ID（主流程通常为 `nightgate_analysis`） | `nightgate_analysis` |
| `input` | `string` | **是** | 告警日志原文或故障现象文本描述 | `2026-09-09 设备NJ-SCT-R01发生故障...` |
| `alert_json` | `object` | 否 | 结构化告警 JSON 字典（不传则自动从 `input` 中语义解析提取） | `{"device": "NJ-SCT-R01", ...}` |
| `event_id` | `integer` | 否 | 关联的特定故障事件 ID | `1001` |
| `landing_star_event`| `object` | 否 | 扩展故障事件详情字典 | `null` |

#### 2. 响应参数 (Response 200 OK)

```json
{
  "code": 0,
  "data": {
    "task_id": "rca_1789611838_a1b5322e30",
    "workflow_id": "nightgate_analysis",
    "status": "running",
    "create_time": "2026-09-17 02:23:58",
    "stream_url": "/api/v1/xw-rca/task/rca_1789611838_a1b5322e30/stream",
    "status_url": "/api/v1/xw-rca/task/rca_1789611838_a1b5322e30/status",
    "cancel_url": "/api/v1/xw-rca/task/rca_1789611838_a1b5322e30/cancel"
  },
  "msg": "排障任务已提交，请通过 stream_url 订阅实时步骤或通过 status_url 查询结果"
}
```

| 字段名 | 类型 | 说明 |
| :--- | :--- | :--- |
| `code` | `integer` | 业务状态码，`0` 表示成功提交 |
| `data.task_id` | `string` | 本次排障任务的全局唯一标识（格式：`rca_{时间戳}_{10位hash}`） |
| `data.workflow_id`| `string` | 执行的工作流模板 ID |
| `data.status` | `string` | 任务当前状态（初始状态固定为 `"running"`） |
| `data.create_time`| `string` | 任务创建时间（格式：`YYYY-MM-DD HH:MM:SS`） |
| `data.stream_url` | `string` | SSE 实时流式订阅相对路径 |
| `data.status_url` | `string` | 任务全貌状态与结果轮询查询相对路径 |
| `data.cancel_url` | `string` | 任务中途取消操作相对路径 |
| `msg` | `string` | 业务提示信息 |

#### 3. 错误响应 (HTTP 404)
若传入的 `workflow_id` 未在引擎注册，返回：
```json
{
  "detail": "工作流 'unknown_flow' 未注册，请先通过 /workflows 查询或上传"
}
```

---

### 2.2 实时订阅：`GET /api/v1/xw-rca/task/{task_id}/stream` (重点·完整数据结构)

基于 **Server-Sent Events (SSE)** 协议，建立长连接实时接收排障节点的执行步骤、LLM 思考推理、设备 CLI 命令下发回显以及最终 RCA 根因分析报告。

- **接口路径**: `GET /api/v1/xw-rca/task/{task_id}/stream`
- **协议类型**: `HTTP / Server-Sent Events (SSE)`
- **响应头 Content-Type**: `text/event-stream; charset=utf-8`
- **断线重连机制**: 支持。客户端重连后，服务端会自动按序回放该任务之前已产生的所有历史步骤，随后无缝衔接后续实时推送。

#### 1. 请求参数

##### 路径参数 (Path Parameters)
| 参数名 | 类型 | 必填 | 说明 | 示例 |
| :--- | :--- | :--- | :--- | :--- |
| `task_id` | `string` | 是 | 排障任务 ID | `rca_1789611838_a1b5322e30` |

##### 查询参数 (Query Parameters)
| 参数名 | 类型 | 必填 | 默认值 | 可选值 | 说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `level` | `string` | 否 | `business` | `business` \| `all` | **步骤过滤级别**：<br>• `business`（推荐）：仅推送业务与大模型思考核心步骤（自动过滤 `is_internal=true` 的内部上下文整形节点）<br>• `all`：推送全量底层调试节点明细 |

---

#### 2. 响应报文规范与完整数据结构

SSE 每次推送均为一条标准行文本：`data: <JSON字符串>\n\n`。

##### 2.1 外层消息信封结构 (Envelope)

```typescript
interface SSEResponseEnvelope {
  event: "step" | "result" | "error"; // 事件标识
  data?: StepEventData | ResultEventData; // 业务数据载荷（step 或 result 事件时存在）
  message?: string; // 错误描述文本（error 事件时存在）
}
```

| 字段名 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `event` | `string` | 是 | 事件类型，枚举值：<br>• `step`：排障单步执行事件（节点启动/完成/失败/下发命令）<br>• `result`：全流程排障闭环，推送最终 RCA 报告，推送后服务端主动断开连接<br>• `error`：任务异常终止或被用户中途取消，推送后连接断开 |
| `data` | `object` | 否 | 当 `event` 为 `step` 或 `result` 时的完整数据载荷对象 |
| `message` | `string` | 否 | 当 `event` 为 `error` 时的错误提示文本（如 `"用户主动取消任务"`） |

---

##### 2.2 `event: step` 完整字段结构 (`StepEventData`)

在排障流程中，每个节点执行进入（`running`）及执行完成（`completed`/`failed`/`canceled`）时推送此事件。

```typescript
interface StepEventData {
  step_id: string;                      // 步骤唯一ID
  node_name: string;                    // 工作流节点名称
  node_type: "llm" | "mcp" | "system" | "plan" | "python" | "workflow" | "cancel"; // 节点类型
  status: "running" | "completed" | "failed" | "canceled"; // 执行状态
  stage: "triage" | "diagnosis" | "summary";               // 所属排障阶段
  title: string;                        // 步骤展示标题
  elapsed_ms: number;                   // 单步耗时 (ms)
  sub_workflow_id: string | null;       // 子任务标识 (主流程为 null，并发子流程为具体ID)
  is_internal: boolean;                 // 是否为内部中间节点 (business 级别下自动过滤)
  input_data: Record<string, any> | null;  // 节点入参字典
  output_data: Record<string, any> | null; // 节点出参字典
  mcp_tool: string | null;              // MCP 工具名称 (仅 mcp 节点有效)
  llm_model: string | null;             // 调用的大模型名称 (仅 llm 节点有效)
  execution_details: {                  // 执行元数据汇总
    llm_model?: string | null;
    mcp_tool?: string | null;
    sub_workflow_id?: string | null;
    stage?: string;
  };
  error: string | null;                 // 异常信息 (成功时为 null)
}
```

##### `StepEventData` 字段详述表：

| 字段名 | 类型 | 必填 | 说明 | 示例 |
| :--- | :--- | :--- | :--- | :--- |
| `step_id` | `string` | 是 | 单步执行唯一 ID | `step_2_reflection_scheduler`、`start_1789611838028` |
| `node_name` | `string` | 是 | 当前执行的工作流节点名称 | `task_start`, `triage_alert`, `reflection_scheduler`, `execute_device_cli`, `aggregate_summary`, `task_finish`, `cancel` |
| `node_type` | `string` | 是 | 节点技术类型：<br>• `system`: 系统生命周期节点 (`task_start`, `task_finish`)<br>• `llm`: 大模型语义推理/分诊/反思/总结<br>• `mcp`: 网络设备 CLI 命令下发或控制器工具直调<br>• `plan`: SOP 图数据库图谱查询与路径推导<br>• `workflow`: 扇出子工作流容器<br>• `cancel`: 用户中途取消动作 | `llm` |
| `status` | `string` | 是 | 节点执行状态：<br>• `running`: 节点正在执行中<br>• `completed`: 节点执行成功<br>• `failed`: 节点执行失败<br>• `canceled`: 节点被中途取消 | `completed` |
| `stage` | `string` | 是 | 所属宏观排障阶段：<br>• `triage`: 告警语义理解与多故障分诊<br>• `diagnosis`: SOP 路径探索、反思与证据链采集<br>• `summary`: 全局多故障根因推导与报告汇总 | `diagnosis` |
| `sub_workflow_id`| `string \| null` | 否 | **多子任务并发排障核心分组字段**：<br>• `null`: 属于全局主干流程（如分诊、终极汇总）<br>• 字符串（如 `bgp_peer_down_5b43ac35`）: 属于该特定子故障排查分支 | `bgp_peer_down_5b43ac35` |
| `is_internal` | `boolean` | 是 | 是否为系统内部上下文格式转换节点。当请求参数 `level=business` 时，此类节点不会下发 | `false` |
| `title` | `string` | 是 | 节点可读的简明展示标题 | `节点完成: reflection_scheduler` |
| `elapsed_ms` | `number` | 是 | 当前节点执行耗时（毫秒） | `7645` |
| `input_data` | `object \| null` | 否 | 节点入参对象。详见下文[常见节点的 input_data/output_data 结构](#221-常见节点的-input_data--output_data-内部结构展开) | `{ "device": "NJ-SCT-R01", ... }` |
| `output_data`| `object \| null` | 否 | 节点出参对象。包含大模型思考内容、命令回显、子任务分诊结果等 | `{ "thought": "...", "result": "..." }` |
| `mcp_tool` | `string \| null` | 否 | （当 `node_type=mcp` 时）调用的底层工具名，否则为 `null` | `sdn_run_command`, `sdn_bgp_nbr` |
| `llm_model` | `string \| null` | 否 | （当 `node_type=llm` 时）调用的大模型名称，否则为 `null` | `MiniMax-M2.5`, `qwen-plus` |
| `execution_details` | `object` | 是 | 执行上下文元数据对象，聚合 `llm_model`、`mcp_tool`、`sub_workflow_id`、`stage` | `{"llm_model": "MiniMax-M2.5", ...}` |
| `error` | `string \| null` | 否 | 节点失败时的错误原因信息，成功时固定为 `null` | `null` |

---

##### 2.2.1 常见节点的 `input_data` / `output_data` 内部结构展开

根据节点类型的不同，`output_data` 会返回特定结构：

1. **告警分诊节点 (`node_name = "triage_alert"`)**:
   - `output_data.sub_problems`: 子问题数组，每个对象包含：
     - `runbook_id` (`string`): 子排障流程标识（如 `bgp_peer_down`, `isis_neighbor_down`）
     - `database` (`string`): 关联的知识图谱数据库名（如 `ngdb_bgp`, `ngdb_isis`）
     - `device` (`string`): 目标主体设备名称
     - `symptom` (`string`): 提取出的单故障现象文本
     - `fault_type` (`string`): 故障分类名称
     - `params` (`object`): 提取的专属排障参数（如 `peer_ip`, `interface`）
     - `missing_params` (`string[]`): 缺失需后续补齐的必填参数列表

2. **大模型调度反思节点 (`node_name = "reflection_scheduler"`)**:
   - `output_data.thought` (`string`): 大模型思维链路分析（为什么执行该动作）
   - `output_data.action` (`string`): 下一步调用的动作或工具指令
   - `output_data.target_type` (`string`): 目标类型（`"device"` 或 `"controller"`）
   - `output_data.target_device` (`string`): 执行的目标设备名称

3. **网络命令下发节点 (`node_name = "execute_device_cli"`)**:
   - `input_data.target_device` (`string`): 执行命令的目标网络设备
   - `input_data.final_command` (`string`): 实际下发的 CLI 命令（如 `display bgp peer 192.168.169.1 verbose`）
   - `output_data.result` (`string`): 网络设备返回的真实 CLI 回显文本内容

---

##### 2.3 `event: result` 完整字段结构 (`ResultEventData`)

排障全流程完全闭环后推送此事件，推送完毕后服务端主动关闭 SSE 连接。

```typescript
interface ResultEventData {
  task_id: string;                      // 排障任务全局 ID
  workflow_id: string;                  // 执行的主工作流 ID (如 nightgate_analysis)
  final_conclusion: string;             // 终极 RCA 诊断报告 (标准 Markdown 文本)
  status_boards: string[];              // 各子任务对比看板数组 (Markdown 表格文本数组)
  steps: StepEventData[];               // 全流程所有已执行步骤归档明细列表
  error: string | null;                 // 全局异常信息 (无则为 null)
  output: Record<string, any>;          // 工作流原始上下文出参对象
}
```

| 字段名 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `task_id` | `string` | 是 | 排障任务 ID |
| `workflow_id` | `string` | 是 | 执行的主工作流 ID（如 `nightgate_analysis`） |
| `final_conclusion` | `string` | 是 | **终极 RCA 诊断报告（标准 Markdown 格式）**，包含：核心诊断摘要、全链路关键证据综合看板、主要根因深度分析、各设备具体可执行的 CLI 修复命令与验证命令 |
| `status_boards` | `string[]` | 是 | 各子任务生成的综合对比看板表格数组（Markdown 表格字符串） |
| `steps` | `StepEventData[]` | 是 | 全流程所有已执行步骤归档列表（结构完全同 2.2 小节） |
| `error` | `string \| null` | 否 | 全局错误信息（成功完成时为 `null`） |
| `output` | `object` | 是 | 工作流引擎原始汇聚结果字典，包含 `aggregate_summary_result` 等原始出参 |

---

##### 2.4 `event: error` 载荷定义

当后台任务发生未捕获异常、底层连接断开或被用户通过 `/cancel` 接口主动取消时下发，推送后服务端主动断开连接。

```json
data: {
  "event": "error",
  "message": "用户主动取消任务"
}
```

| 字段名 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `event` | `string` | 是 | 固定值 `"error"` |
| `message`| `string` | 是 | 错误或终止原因描述文本 |

---

### 2.3 状态查询：`GET /api/v1/xw-rca/task/{task_id}/status`

用于非 SSE 场景轮询或断线后拉取任务当前全貌数据。返回任务元数据、累计步骤数组 `steps` 以及终态报告 `result`。

- **接口路径**: `GET /api/v1/xw-rca/task/{task_id}/status`
- **请求类型**: HTTP GET
- **响应类型**: `application/json`

#### 1. 路径参数 (Path Parameters)
| 参数名 | 类型 | 必填 | 说明 | 示例 |
| :--- | :--- | :--- | :--- | :--- |
| `task_id` | `string` | 是 | 排障任务 ID | `rca_1789611838_a1b5322e30` |

#### 2. 响应数据结构 (TypeScript 契约)

```typescript
interface TaskStatusResponse {
  code: number;
  data: {
    task_id: string;                    // 任务ID
    workflow_id: string;                // 工作流模板ID
    status: "pending" | "running" | "completed" | "failed" | "canceled"; // 任务状态
    create_time: string;                // 任务创建时间
    step_count: number;                 // 当前已累计产生的步骤总数
    steps: StepEventData[];             // 累计已产生的所有步骤数组 (结构同 SSE step)
    result: ResultEventData | null;     // 最终排障报告与归档数据 (仅 completed 态存在)
    error: string | null;               // 错误信息 (仅 failed 态存在)
  };
  msg: string | null;
}
```

#### 3. 响应示例 (Response 200 OK)

```json
{
  "code": 0,
  "data": {
    "task_id": "rca_1789611838_a1b5322e30",
    "workflow_id": "nightgate_analysis",
    "status": "completed",
    "create_time": "2026-09-17 02:23:58",
    "step_count": 77,
    "steps": [
      {
        "step_id": "start_1789611838028",
        "node_name": "task_start",
        "node_type": "system",
        "status": "completed",
        "stage": "triage",
        "sub_workflow_id": null,
        "title": "排障任务已启动: nightgate_analysis",
        "elapsed_ms": 0,
        "is_internal": false,
        "input_data": { "input": "2026-09-09 设备NJ-SCT-R01发生故障..." },
        "output_data": { "message": "任务已创建并开始执行排障工作流 [nightgate_analysis]" },
        "error": null
      }
    ],
    "result": {
      "task_id": "rca_1789611838_a1b5322e30",
      "workflow_id": "nightgate_analysis",
      "final_conclusion": "# 终极RCA诊断报告\n\n## 1. 核心诊断摘要\n...",
      "status_boards": [
        "## BGP 排障看板\n| 检查项 | 本端 | 对端 | 结果 |\n|---|---|---|---|\n| 认证 | MD5 | 无 | ❌ 不一致 |"
      ],
      "error": null,
      "steps": [ ... ],
      "output": { ... }
    },
    "error": null
  },
  "msg": null
}
```

| 字段名 | 类型 | 说明 |
| :--- | :--- | :--- |
| `code` | `integer` | 业务状态码，`0` 表示查询成功 |
| `data.task_id` | `string` | 任务 ID |
| `data.workflow_id`| `string` | 工作流模板 ID |
| `data.status` | `string` | **任务生命周期状态**：<br>• `pending`: 等待执行<br>• `running`: 正在排障推理与命令下发中<br>• `completed`: 排障顺利完成，`result` 字段已包含完整 RCA 诊断报告<br>• `failed`: 排障失败，`error` 字段包含错误原因<br>• `canceled`: 任务已被用户主动取消 |
| `data.create_time`| `string` | 创建时间（格式：`YYYY-MM-DD HH:MM:SS`） |
| `data.step_count` | `integer` | 当前已记录的步骤总数（对应 `steps` 数组长度） |
| `data.steps` | `array` | 累计产生的步骤数组（每个元素结构同 `2.2` 小节的 `StepEventData`） |
| `data.result` | `object \| null` | 最终结果对象（结构同 `2.2` 小节的 `ResultEventData`），未完成时为 `null` |
| `data.error` | `string \| null` | 任务失败时的错误信息，正常完成为 `null` |
| `msg` | `string \| null` | 补充消息文本 |

#### 4. 错误响应 (HTTP 404)
若任务不存在或超过服务端保留时间 (TTL 1小时) 已被清理：
```json
{
  "detail": "任务 'rca_not_exist' 不存在"
}
```

---

### 2.4 任务取消：`POST /api/v1/xw-rca/task/{task_id}/cancel`

在用户主动停止排障、超时或发现误触发时，调用此接口立即中断后台正在执行的大模型与设备 CLI 交互协程，释放资源，并向所有活跃的 SSE 连接广播取消事件。

- **接口路径**: `POST /api/v1/xw-rca/task/{task_id}/cancel`
- **请求类型**: HTTP POST (无需 Request Body)
- **响应类型**: `application/json`

#### 1. 路径参数 (Path Parameters)
| 参数名 | 类型 | 必填 | 说明 | 示例 |
| :--- | :--- | :--- | :--- | :--- |
| `task_id` | `string` | 是 | 待取消的排障任务 ID | `rca_1789611838_a1b5322e30` |

#### 2. 响应数据结构 (TypeScript 契约)

```typescript
interface TaskCancelResponse {
  code: number; // 0 表示成功取消，400 表示无法取消或已处于终态
  data: {
    task_id: string;
    status: "canceled" | "completed" | "failed";
  };
  msg: string;
}
```

#### 3. 响应示例 (成功取消 200 OK)

```json
{
  "code": 0,
  "data": {
    "task_id": "rca_1789611838_a1b5322e30",
    "status": "canceled"
  },
  "msg": "任务 rca_1789611838_a1b5322e30 已成功中途取消"
}
```

#### 4. 响应示例 (无法取消 / 任务已是终态 400 Bad Request)
若任务已经执行完毕或已被取消，不可重复取消：
```json
{
  "code": 400,
  "data": {
    "task_id": "rca_1789611838_a1b5322e30",
    "status": "completed"
  },
  "msg": "任务 rca_1789611838_a1b5322e30 取消失败或已处于终态 (completed)"
}
```

#### 5. 错误响应 (HTTP 404)
若指定 `task_id` 不存在：
```json
{
  "detail": "任务 rca_not_exist 不存在"
}
```

---

## 3. 真实排障全链路报文实录 (基于 output.log 真实日志)

在 AIOps 系统实际排障过程中，一个复合告警通常包含多个子故障，系统通过 **扇出 (Fan-Out) -> 并发排障 -> 汇总 (Fan-In)** 完成诊断。

以下报文样例均直接取自系统真实运行日志 **`output.log`**（任务 ID：`rca_1789611838_a1b5322e30`）。

### 3.1 阶段一：任务启动与多故障智能分诊

#### 1. 任务启动事件 (`task_start`)

```json
data: {
  "event": "step",
  "data": {
    "step_id": "start_1789611838028",
    "node_name": "task_start",
    "node_type": "system",
    "status": "completed",
    "stage": "triage",
    "sub_workflow_id": null,
    "title": "排障任务已启动: nightgate_analysis",
    "elapsed_ms": 0,
    "is_internal": false,
    "input_data": {
      "workflow_id": "nightgate_analysis",
      "input": "2026-09-09 设备NJ-SCT-R01发生故障： BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]； ISIS邻居Down [NJ-SCT-R01, Instance: , CircuitId: , IfIndex: 586, LspId: 17:20:16:01:10:04:00:00]"
    },
    "output_data": {
      "message": "任务已创建并开始执行排障工作流 [nightgate_analysis]"
    },
    "mcp_tool": null,
    "llm_model": null,
    "execution_details": {
      "llm_model": null,
      "mcp_tool": null,
      "sub_workflow_id": null,
      "stage": "triage"
    },
    "error": null
  }
}
```

#### 2. 大模型语义分诊完成 (`triage_alert`)
大模型理解告警后，识别出包含 **2 个独立故障**，并拆解出专属参数：
- 子故障 1: `bgp_peer_down` (BGP 协议异常，对端 `192.168.169.2`)
- 子故障 2: `isis_neighbor_down` (IS-IS 协议异常，接口索引 `586`)

```json
data: {
  "event": "step",
  "data": {
    "step_id": "step_1_triage_alert",
    "node_name": "triage_alert",
    "node_type": "llm",
    "status": "completed",
    "stage": "triage",
    "sub_workflow_id": null,
    "title": "节点完成: triage_alert",
    "elapsed_ms": 11915,
    "is_internal": false,
    "input_data": {
      "input": "2026-09-09 设备NJ-SCT-R01发生故障： BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]； ISIS邻居Down [NJ-SCT-R01, Instance: , CircuitId: , IfIndex: 586, LspId: 17:20:16:01:10:04:00:00]"
    },
    "output_data": {
      "sub_problems": [
        {
          "runbook_id": "bgp_peer_down",
          "database": "ngdb_bgp",
          "device": "NJ-SCT-R01",
          "symptom": "BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]",
          "fault_type": "BGP协议异常",
          "params": {
            "device": "NJ-SCT-R01",
            "peer_ip": "192.168.169.2",
            "peer_device": null
          },
          "missing_params": []
        },
        {
          "runbook_id": "isis_neighbor_down",
          "database": "ngdb_isis",
          "device": "NJ-SCT-R01",
          "symptom": "ISIS邻居Down [NJ-SCT-R01, Instance: , CircuitId: , IfIndex: 586, LspId: 17:20:16:01:10:04:00:00]",
          "fault_type": "ISIS协议异常",
          "params": {
            "device": "NJ-SCT-R01",
            "interface": 586
          },
          "missing_params": []
        }
      ]
    },
    "mcp_tool": null,
    "llm_model": "MiniMax-M2.5",
    "execution_details": {
      "llm_model": "MiniMax-M2.5",
      "mcp_tool": null,
      "sub_workflow_id": null,
      "stage": "triage"
    },
    "error": null
  }
}
```

---

### 3.2 阶段二：并发子工作流执行与设备 CLI 下发

系统自动为两个子问题生成专属 `sub_workflow_id`（如 `bgp_peer_down_5b43ac35` 和 `isis_neighbor_down_2f2cfa17`），并在后台并行执行。

#### 1. 子任务调度推导 (`reflection_scheduler` - LLM 节点)

```json
data: {
  "event": "step",
  "data": {
    "step_id": "step_2_reflection_scheduler",
    "node_name": "reflection_scheduler",
    "node_type": "llm",
    "status": "completed",
    "stage": "diagnosis",
    "sub_workflow_id": "bgp_peer_down_5b43ac35",
    "title": "节点完成: reflection_scheduler",
    "elapsed_ms": 7645,
    "is_internal": false,
    "input_data": {
      "sub_workflow_id": "bgp_peer_down_5b43ac35",
      "device": "NJ-SCT-R01",
      "symptom": "BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]"
    },
    "output_data": {
      "target_type": "controller",
      "target_device": "controller",
      "action": "sdn_bgp_nbr",
      "node_name": "获取BGP NBR信息",
      "thought": "首先通过控制器接口查询本端设备与对端的拓扑互联信息，确定对端设备名称 NJ-SCT-R02 及双端接口。"
    },
    "mcp_tool": null,
    "llm_model": "MiniMax-M2.5",
    "execution_details": {
      "llm_model": "MiniMax-M2.5",
      "mcp_tool": null,
      "sub_workflow_id": "bgp_peer_down_5b43ac35",
      "stage": "diagnosis"
    },
    "error": null
  }
}
```

#### 2. 设备真实 CLI 命令下发与回显 (`execute_device_cli` - MCP 节点)

```json
data: {
  "event": "step",
  "data": {
    "step_id": "step_5_execute_device_cli",
    "node_name": "execute_device_cli",
    "node_type": "mcp",
    "status": "completed",
    "stage": "diagnosis",
    "sub_workflow_id": "bgp_peer_down_5b43ac35",
    "title": "节点完成: execute_device_cli",
    "elapsed_ms": 3362,
    "is_internal": false,
    "input_data": {
      "target_device": "NJ-SCT-R02",
      "final_command": "display bgp peer 192.168.169.1 verbose"
    },
    "output_data": {
      "result": "display bgp peer 192.168.169.1 verbose\r\n\r\n         BGP Peer is 192.168.169.1,  remote AS 137749\r\n         Type: IBGP link\r\n         BGP current state: Connect\r\n         BGP current event: CRTimerExpired\r\n         Authentication type configured: None\r\n<NJ-SCT-R02>"
    },
    "mcp_tool": "sdn_run_command",
    "llm_model": null,
    "execution_details": {
      "llm_model": null,
      "mcp_tool": "sdn_run_command",
      "sub_workflow_id": "bgp_peer_down_5b43ac35",
      "stage": "diagnosis"
    },
    "error": null
  }
}
```

---

### 3.3 阶段三：全局汇总与终极 RCA 报告

所有子任务排障闭环后，触发全局汇总 `aggregate_summary`，随后下发 `event: result`。

#### 1. 汇总推导步骤 (`aggregate_summary`)

```json
data: {
  "event": "step",
  "data": {
    "step_id": "step_76_aggregate_summary",
    "node_name": "aggregate_summary",
    "node_type": "llm",
    "status": "completed",
    "stage": "summary",
    "sub_workflow_id": null,
    "title": "节点完成: aggregate_summary",
    "elapsed_ms": 10775,
    "is_internal": false,
    "input_data": {
      "total_sub_workflows": 2,
      "symptom": "2026-09-09 设备NJ-SCT-R01发生故障： BGP邻居Down； ISIS邻居Down"
    },
    "output_data": {
      "summary_preview": "双协议邻居同时中断（BGP & IS-IS），根因为NJ-SCT-R01侧接口IS-IS未使能且BGP认证单边配置。"
    },
    "mcp_tool": null,
    "llm_model": "MiniMax-M2.5",
    "execution_details": {
      "llm_model": "MiniMax-M2.5",
      "mcp_tool": null,
      "sub_workflow_id": null,
      "stage": "summary"
    },
    "error": null
  }
}
```

#### 2. 全流程闭环事件 (`event: result`)

推送包含结构化 Markdown 的终极诊断报告，推送完毕后服务端主动关闭 SSE 连接：

```json
data: {
  "event": "result",
  "data": {
    "task_id": "rca_1789611838_a1b5322e30",
    "workflow_id": "nightgate_analysis",
    "final_conclusion": "# 终极RCA诊断报告\n\n## 1. 核心诊断摘要\n- **故障类型**: 双协议邻居同时中断（BGP & IS-IS）\n- **影响对象**: NJ-SCT-R01（192.168.169.1）与 NJ-SCT-R02（192.168.169.2）之间的链路\n\n---\n\n## 2. 全链路关键证据与状态综合看板\n| 协议 | 检查项 | 本端 (NJ-SCT-R01) | 对端 (NJ-SCT-R02) | 校验结果 |\n|---|---|---|---|---|\n| **BGP** | 邻居IP | 192.168.169.2 | 192.168.169.1 | 一致 |\n| | 认证配置 | MD5密码已配置 | 无认证 | ❌ **不一致** |\n| | ipv4 unicast地址族 | 未使能 | 已使能 | ❌ **未使能** |\n| | 邻居状态 | Peers don't exist | Connect(CRTimerExpired) | ❌ **异常** |\n| **IS-IS** | 接口使能 | **未使能** (无 isis enable) | 已使能 | ❌ **缺失** |\n| | 电路类型 | 默认 Broadcast | P2P | ❌ **不一致** |\n\n---\n\n## 3. 根本原因分析\n**主要根因：NJ-SCT-R01 侧接口配置严重缺失，导致双协议邻居建立双重阻断**\n1. **BGP 层面**：本端配置了 MD5 认证，对端未配置，TCP 179 握手失败，邻居停留在 Connect 状态；且本端未在 IPv4 单播地址族下使能 peer。\n2. **IS-IS 层面**：本端 Ten-GigabitEthernet3/1/10 接口未使能 IS-IS 进程，导致物理邻居根本无法建立。\n\n---\n\n## 4. 处置建议与修复方案\n\n### 修复命令 (在 NJ-SCT-R01 上执行)\n```bash\n# 1. 修正 BGP 配置\nbgp 137749\n  peer 192.168.169.2 as-number 137749\n  peer 192.168.169.2 enable\n  undo peer 192.168.169.2 password\n\n# 2. 修正 IS-IS 接口配置\ninterface Ten-GigabitEthernet3/1/10\n  isis enable 10\n  isis circuit-type p2p\n```\n\n### 验证命令\n```bash\ndisplay bgp peer ipv4 verbose\ndisplay isis peer\n```\n",
    "status_boards": [
      "## BGP 排障看板\n| 检查项 | 本端 | 对端 | 结果 |\n|---|---|---|---|\n| 认证 | MD5 | 无 | ❌ 不一致 |",
      "## IS-IS 排障看板\n| 检查项 | 本端 | 对端 | 结果 |\n|---|---|---|---|\n| 接口使能 | 未使能 | 已使能 | ❌ 缺失 |"
    ],
    "steps": [ ... ],
    "error": null,
    "output": { ... }
  }
}
```