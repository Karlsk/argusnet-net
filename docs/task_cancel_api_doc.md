# 📘 中途取消排障任务 API 接口文档

## 1. 接口基本信息

- **接口名称**：中途取消排障任务 (Cancel Running RCA Task)
- **请求路径**：`/api/v1/xw-rca/task/{task_id}/cancel`
- **HTTP 请求方法**：`POST`
- **Content-Type**：`application/json`

---

## 2. 路径参数 (Path Parameters)

| 参数名 | 类型 | 必填 | 说明 | 示例 |
| :--- | :--- | :--- | :--- | :--- |
| `task_id` | `string` | **是** | 提交任务时返回的唯一任务 ID | `rca_1724659200_a1b2c3d4e5` |

---

## 3. 请求示例 (Request Examples)

### cURL
```bash
curl -X POST "http://localhost:8000/api/v1/xw-rca/task/rca_1724659200_a1b2c3d4e5/cancel" \
  -H "Content-Type: application/json"
```

### JavaScript / Fetch
```javascript
const taskId = "rca_1724659200_a1b2c3d4e5";
const response = await fetch(`/api/v1/xw-rca/task/${taskId}/cancel`, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' }
});
const result = await response.json();
console.log(result);
```

### Python / Requests
```python
import requests

task_id = "rca_1724659200_a1b2c3d4e5"
url = f"http://localhost:8000/api/v1/xw-rca/task/{task_id}/cancel"
response = requests.post(url)
print(response.json())
```

---

## 4. 响应参数与状态码 (Responses)

### 🟢 200 OK（成功取消）

当任务正在运行且被成功中途取消时返回：

```json
{
  "code": 0,
  "data": {
    "task_id": "rca_1724659200_a1b2c3d4e5",
    "status": "canceled"
  },
  "msg": "任务 rca_1724659200_a1b2c3d4e5 已成功中途取消"
}
```

---

### 🟡 400 Bad Request（取消失败/任务已结束）

当任务已经处于终态（如已完成 `completed`、已失败 `failed` 或已经被取消 `canceled`）时返回：

```json
{
  "code": 400,
  "data": {
    "task_id": "rca_1724659200_a1b2c3d4e5",
    "status": "completed"
  },
  "msg": "任务 rca_1724659200_a1b2c3d4e5 取消失败或已处于终态 (completed)"
}
```

---

### 🔴 404 Not Found（任务不存在）

当传入的 `task_id` 在系统中未查到时返回：

```json
{
  "detail": "任务 rca_invalid_id 不存在"
}
```

---

## 5. 对 SSE 实时流 (`stream_url`) 的广播影响

调用取消接口后，系统会自动向所有当前监听该任务 `/stream` 的前端推送一条取消事件：

```sse
data: {"event": "step", "data": {"step_id": "cancel_1724659205", "node_name": "cancel", "node_type": "cancel", "status": "canceled", "title": "🛑 排障任务已被用户中途取消", "output_data": {"error": "用户主动终止了当前排障流程"}, "elapsed_ms": 0}}

[SENTINEL - 流自动关闭]
```
