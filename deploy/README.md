# 平台服务器一键部署指南

本工程采用 **单二进制一体化架构（Single Binary Container）**：
- 前端 React/Vite 静态产物通过 Go `embed.FS` 编译打包进后端二进制中；
- 全系统仅暴露 `:8080` 端口，同时提供 Web UI 界面与后端 REST API / MCP 工具服务；
- 零 Nginx 依赖、零跨域问题、极小镜像体积（约 45MB）。

---

## 快速启动

### 1. 将工程代码上传到目标服务器
```bash
git clone <repository_url> network-digital-twin
cd network-digital-twin
```

### 2. 执行一键构建并启动服务
```bash
cd deploy
docker compose up -d --build
```

系统将自动依次执行：
1. **Node 22 阶段**：自动安装前端依赖并执行 `npm run build` 打包；
2. **Go 1.24 阶段**：将前端产物注入 `embed.FS` 并编译为单个静态二进制 `/server`；
3. **服务编排启动**：
   - 启动 `neo4j` (带 APOC 插件与健康检查)；
   - 启动 `postgres` (带健康检查)；
   - 启动 `kafka`；
   - 启动 `app` (一体化镜像)。

### 3. 验证并访问平台
启动完成后，直接在浏览器中打开：
```
http://<服务器IP>:8080
```
- **默认管理员账号**：`admin`
- **默认初始密码**：`admin123`

---

## 常用运维命令

* **查看服务状态与健康检查**：
  ```bash
  docker compose ps
  ```
* **查看实时日志**：
  ```bash
  docker compose logs -f app
  ```
* **停止服务**：
  ```bash
  docker compose down
  ```
* **彻底清除数据重新初始化**：
  ```bash
  docker compose down -v
  ```
