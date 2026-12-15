# spec 04c | WebSSH 审计增强 — PTY 回显命令精准提取、.cast.gz 离线压缩与磁盘配额治理

- **状态**：`冻结待实施`
- **篇号顺序**：04c（预估工时：`0.5 ~ 1.0 人天`）
- **对应 PR**：`V1-1F`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：[AGENTS.md](../../../AGENTS.md) (`v2.0.0`) 安全脱敏、合规审计与防路径穿越红线；`P2_spec_04` WebSSH 录像与审计契约
- **前置依赖**：`P2_spec_04_webssh_terminal_and_cast_audit`（`V1-1D`，复用 `000023` `ssh_exec_audits` 与 `CastRecorder`/`WebSSHHandler`）
- **下游消费者**：`/bastion` 审计详情与录像回放、P4 变更溯源与操作审计检索

## 1. 背景与范围

在 `spec_04` 真实华为 `CE6881` (`VRPv8`) 终端交互实测中，发现两项面向生产长期运维的关键工程缺口：
1. **命令摘要仅监听 `stdin` 按键导致失真**：运维在网络设备上高频使用 **Tab 补全**（如输入 `dis<Tab>cu<Tab>`，设备回显补全为 `<hw-64>display current-configuration `）、**翻页退出**（`---- More ----` 时按 `q` 无回车，导致 `q` 粘连到下一条命令前缀变成 `qdisip interb`）以及 **`↑` 历史命令**（`stdin` 中完全无命令文本）。仅拼接客户端 `stdin` 字符会导致 `ssh_exec_audits.command_text` 与真实执行的 CLI 严重偏差；
2. **录像存储治理缺少压缩与总容量上限**：虽然单文件已有 `50MB` 上限与 `90` 天清理，但在高频排障或大集群长期运行下，未压缩的 JSONL `.cast` 文本可被 Gzip 压缩约 `85%`，同时缺乏 `cast_dir` 总磁盘配额（如 `5GB`）兜底以防极端流量打满宿主机磁盘。

本篇在不新增任何数据库迁移、不破坏前端 `asciinema-player` 兼容性的前提下，完成三项生产级增强：
1. 将命令摘要追踪器重构为独立的 **`internal/bastion/cmd_extractor.go`（`PTYCommandExtractor`）**，基于设备 `stdout` 单行虚拟行缓冲（解析 `\x1b[1D \x1b[1D` 退格、光标左右移、Tab 补全重绘、跳过 `---- More ----` 翻页行、剥离华为 `<host>`/`[host]` 与通用 `#`/`$`/`>` 提示符）在用户回车时精准提取真实执行的完整命令，同时保留 `password:`/`passphrase:` 严格屏蔽；
2. 增强 `CastRecorder`：会话结束 `Close()` 后自动将未压缩 `.cast` 原子流式压缩为 `.cast.gz` 并删除临时明文文件（失败时安全保留原 `.cast` 不丢审计）；升级 `GET /api/v1/bastion/audits/:id/cast` 透明识别 `.cast.gz` 与存量 `.cast`（自动解压输出标准 Asciinema v2 `text/plain` 文本流，前端零改动）；
3. 增强 `CleanupExpiredCasts` 与 `BastionConfig`：新增 `cast_max_total_mb`（默认 `5120` 即 5GB，支持 `BASTION_CAST_MAX_TOTAL_MB` 覆盖）与 `cast_compress_gzip`（默认 `true`），后台定时清理与配额检查按 `ModTime` 从最旧优先淘汰超额录像并记录结构化告警日志。

本篇**不包含**对象存储（S3/MinIO）远程归档，**不包含**前端页面结构变更。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 基于 `stdout` 虚拟行缓冲的命令提取器 `PTYCommandExtractor` 与真机样本单测 | `internal/bastion/cmd_extractor.go` + `internal/bastion/cmd_extractor_test.go` | 新增 |
| 2 | `CastRecorder` 离线 Gzip 压缩（`.cast.gz`）+ `CleanupExpiredCasts` 兼容 `.cast`/`.cast.gz` 与总磁盘配额 LRU 清理 | `internal/bastion/cast_recorder.go` + `internal/bastion/cast_recorder_test.go` | 修改 |
| 3 | `WebSSHHandler` 接入 `PTYCommandExtractor`、`Close()` 后终态 `RelPath()` 落库与 `DownloadAuditCast` 透明解压 `.cast.gz` | `internal/api/handlers/webssh.go` + `internal/api/handlers/webssh_test.go` | 修改 |
| 4 | `BastionConfig` 新增 `CastMaxTotalMB`/`CastCompressGzip` 配置与环境变量覆盖，及 `cmd/server/main.go` 定时配额清理接入 | `internal/config/config.go` + `configs/config.yaml` + `cmd/server/main.go` | 修改 |

## 3. 数据库设计

本篇**无新增或修改数据表**，完全复用 `000023`（`spec_02`）已建的 `ssh_exec_audits` 表：
- `ssh_exec_audits.cast_file_path` 兼容存量 `YYYY/MM/DD/<session_id>.cast` 与新落盘的 `YYYY/MM/DD/<session_id>.cast.gz`（均为相对 `cast_dir` 的安全路径）；
- `ssh_exec_audits.command_text` 继续存储按换行分隔的命令摘要（上限 `16KB`），由 `PTYCommandExtractor.Summary()` 产出。

## 4. 冻结契约

### 4.1 导出符号（Go 接口、核心结构体与防偏移伪代码）

```go
// internal/bastion/cmd_extractor.go
// PTYCommandExtractor 基于设备 stdout 虚拟单行缓冲 + stdin 回车事件精准提取 WebSSH 执行命令。
// 线程安全：ObserveOutput（SSH 读协程）与 ObserveInput（WS 读协程）并发调用。
type PTYCommandExtractor struct { ... }

func NewPTYCommandExtractor(maxSummaryBytes int) *PTYCommandExtractor
func (e *PTYCommandExtractor) ObserveOutput(chunk string)
func (e *PTYCommandExtractor) ObserveInput(data string)
func (e *PTYCommandExtractor) Summary() string
```

- **真实华为 VRPv8 回显解析防偏移骨架**（对齐真实 `CE6881` `.cast` 抓包特征）：
  ```go
  // 真实华为 CE6881 回显样例：
  //   Tab 补全：   "\t\r\n<hw-64>display current-configuration "
  //   退格删除：   "\x1b[1D \x1b[1D"  （光标左移1 + 空格覆盖 + 光标左移1）
  //   分页暂停：   "  ---- More ----" -> 用户按 'q' -> 回显 "\x1b[42D...\r\n<hw-64>"
  //   回车执行：   stdin 收到 '\r' 或 '\n'
  //
  // 虚拟单行缓冲规则（stdout）：
  // 1. 维护 lineBuf []rune 与 cursor int（单行上限 2048 rune）：
  //    - 收到 '\r'：cursor = 0（不立即清空 lineBuf，因设备可能紧接着覆写或换行）
  //    - 收到 '\n'：lineBuf 清空、cursor = 0（进入新行）
  //    - 收到 '\b' (0x08)：若 cursor > 0 则 cursor--
  //    - 收到 CSI '\x1b[<n>D'（Cursor Left）：cursor = max(0, cursor - n)
  //    - 收到 CSI '\x1b[<n>C'（Cursor Right）：cursor = min(len(lineBuf), cursor + n)
  //    - 收到 CSI '\x1b[K' 或 '\x1b[0K'（Erase to EOL）：lineBuf = lineBuf[:cursor]
  //    - 收到 CSI '\x1b[2K'（Erase entire line）：lineBuf = lineBuf[:0]; cursor = 0
  //    - 其他 CSI / SGR 颜色码（如 '\x1b[32m'）/ OSC 序列直接剥离不入 lineBuf
  //    - 可打印字符（r >= 0x20）：在 lineBuf[cursor] 位置覆写（若 cursor == len 则 append），cursor++
  // 2. 敏感行与分页行识别：
  //    - 若当前 lineBuf 小写包含 "password:" / "passphrase:" / "enter old password" / "new password"：
  //      置 maskNextLine = true
  //    - 若当前 lineBuf 包含 "---- more ----"（不区分大小写）或 "--more--"：
  //      置 inPager = true（忽略翻页期间的 'q' / 空格 / 回车）
  // 3. 回车提交（ObserveInput 收到 '\r' 或 '\n'）：
  //    - 若 maskNextLine == true：丢弃本次提交并重置 maskNextLine = false，绝不记录密码
  //    - 若 inPager == true：视为翻页单行步进，忽略不记录命令
  //    - 否则先检查 stdout 当前行（strings.TrimSpace(string(lineBuf))）：
  //      尝试用提示符剥离函数 stripCLIPrompt(stdoutLine) 提取提示符后的完整命令行：
  //        - 华为用户视图 / 系统视图：^<[^\s<>]{1,64}>\s*(.+)$  或  ^\[[^\s\[\]]{1,64}\]\s*(.+)$
  //        - Cisco/H3C/Linux 常见提示符：^[^\s]{1,64}[#\$>]\s*(.+)$
  //      若提取到非空命令 -> 记入 lines；
  //      若当前 stdout 行本身仅为提示符无命令（空回车）-> 不记录；
  //      仅当 stdout 行不含已知提示符（如非回显/特殊程序交互）时，才回退使用清洗后的 stdin 缓冲。
  ```

- **`CastRecorder` 离线 Gzip 压缩与磁盘配额契约**（`internal/bastion/cast_recorder.go`）：
  - 新增配置字段（`internal/config/config.go` `BastionConfig`）：
    - `CastCompressGzip bool`（`mapstructure:"cast_compress_gzip"`，默认 `true`）
    - `CastMaxTotalMB int`（`mapstructure:"cast_max_total_mb"`，默认 `5120`，支持 `BASTION_CAST_MAX_TOTAL_MB` 环境变量覆盖；`<= 0` 表示不限制总配额）
  - 新增选项/方法：
    - `(*CastRecorder).EnableGzipOnClose(enabled bool)`（默认由 `WebSSHHandler` 按 `cfg.CastCompressGzip` 启用；保持既有 `NewCastRecorder` 签名 100% 向后兼容）
    - `Close()` 在刷盘关闭 `.cast` 后，若启用 Gzip 压缩：流式写入同目录临时文件 `<sessionID>.cast.gz.tmp` → `gzip.Writer.Close()` → `os.Rename` 原子替换成 `<sessionID>.cast.gz` → 删除原 `.cast` → 将 `r.relPath` 更新为 `YYYY/MM/DD/<sessionID>.cast.gz`；若压缩失败则清理 `.tmp` 并保留原 `.cast`（`r.relPath` 不变），绝不丢录像；
    - **落库顺序红线（`handlers/webssh.go`）**：必须在 `recorder.Close()` 完成**之后**再调用 `recorder.RelPath()` 写入 `finalizeAudit(..., recorder.RelPath())`，确保数据库记录的是最终 `.cast.gz` 路径！
  - 新增磁盘配额清理函数：
    - `EnforceCastDiskQuota(baseDir string, maxTotalBytes int64) (removed int, freedBytes int64, err error)`
    - 扫描 `baseDir` 下全部 `.cast` 与 `.cast.gz` 文件，统计总字节数；若 `totalBytes > maxTotalBytes`，按 `ModTime ASC`（最旧优先）依次删除直至 `totalBytes <= maxTotalBytes`，并清理空日期目录；
    - 同步更新 `CleanupExpiredCasts` 同时识别 `.cast` 与 `.cast.gz` 后缀。

### 4.2 路由契约与 MCP 工具契约

- 复用既有 `GET /api/v1/bastion/audits/:id/cast` 路由，**无需前端任何改动**：
  - 当 `safePath` 以 `.cast.gz` 结尾（或文件头魔数命中 `0x1f 0x8b`）时，后端用 `gzip.NewReader` 透明解压后以 `Content-Type: text/plain; charset=utf-8` 流式返回标准 Asciinema v2 纯文本；
  - 当 `safePath` 为存量未压缩 `.cast` 时，直接 `io.Copy` 透传；
  - 保留 `resolveSafeCastPath` 严格路径穿越与符号链接校验（越界仍返 `403063`，缺失仍返 `404063`）。

### 4.3 错误语义

- 沿用 `spec_04` 错误码，不新增新错误码：
  - `403063` (`CodeBastionCastPathForbidden`)：`.cast`/`.cast.gz` 路径越界拦截
  - `404063` (`CodeBastionCastNotFound`)：录像文件不存在或已被过期/配额清理
  - 若 `.cast.gz` 文件损坏导致 `gzip.NewReader` 失败，返回 `500001` 并记录 `slog.Warn`（不泄露服务器绝对路径）。

### 4.4 SQL 契约

- 本篇无新增或修改 SQL 语句，复用 `BastionRepository.UpdateAudit` / `GetAuditByID`。

## 5. 行为语义

- **网络设备交互命令 100% 精准审计**：
  1. `dis<Tab>cu<Tab><Enter>`（含中途打错字 `\x1b[1D \x1b[1D` 退格修改）准确记录为 `display current-configuration`；
  2. `---- More ----` 翻页状态下按空格、`Enter` 或 `q` 退出，均**不**产生伪命令，且退出后再输入下一条命令（如 `dis<Tab>ip inter<Tab>b<Tab><Enter>`）准确记录为 `display ip interface brief`（绝不出现 `qdisip interb`）；
  3. 按方向键 `↑`/`↓` 调出历史命令直接回车，准确记录设备回显出的完整历史命令；
  4. 遇到 `password:` / `passphrase:` / `enter old password:` / `new password:` 提示时严格屏蔽下一行输入，绝不落库明文密码；
  5. 并发与锁安全：`ObserveOutput` 与 `ObserveInput` 内部使用互斥锁保护共享状态，`-race` 下零数据竞争。
- **离线透明压缩与双格式兼容**：
  1. 会话进行中仍实时追加写入未压缩 `.cast`（零缓冲延迟、进程异常崩溃时已写入帧不丢失）；
  2. 会话正常/超时/断连退出 `Close()` 时原地流式 Gzip 压缩为 `.cast.gz` 并原子替换，典型 13KB 华为会话压缩后仅约 `2KB`；
  3. `DownloadAuditCast` 对 `.cast.gz` 自动解压返回纯文本，浏览器 `asciinema-player` 零感知直接播放。
- **磁盘配额兜底保护**：
  1. 后台每日定时任务先执行 `CleanupExpiredCasts`（按保留天数），再执行 `EnforceCastDiskQuota`（按 `cast_max_total_mb`）；
  2. 单次 WebSSH 会话 `Close()` 完成后，可异步触发轻量配额检查（通过单并发 `atomic.Bool` 防抖，避免并发风暴），在磁盘接近上限时及时按最旧优先回收，并打印 `slog.Warn`。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 实现 `internal/bastion/cmd_extractor.go` 及 `cmd_extractor_test.go`（直接内嵌华为 `CE6881` 真实 Tab 补全 + 退格 + `---- More ----` 按 `q` + `↑` 历史命令 + 密码屏蔽 + 跨帧拆分 + `-race` 并发测试）
- [ ] T2: 升级 `internal/bastion/cast_recorder.go` 支持 `EnableGzipOnClose` 原子压缩、`.cast.gz` 过期清理与 `EnforceCastDiskQuota` LRU 淘汰，并补充 `cast_recorder_test.go` 单测
- [ ] T3: 更新 `internal/config/config.go`、`configs/config.yaml` 与 `cmd/server/main.go`（新增 `cast_compress_gzip`、`cast_max_total_mb`、`BASTION_CAST_MAX_TOTAL_MB` 与后台配额清理）
- [ ] T4: 改造 `internal/api/handlers/webssh.go` 接入 `PTYCommandExtractor`、在 `recorder.Close()` 后落盘终态 `RelPath()`、在 `DownloadAuditCast` 支持 `.cast.gz` 透明解压，并补齐 `webssh_test.go`
- [ ] T5: 全量运行 `gofmt` / `go vet` / `go test -race ./...` / `golangci-lint`，并复测真实浏览器 `asciinema-player` 回放 `.cast.gz` 录像

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 WebSSH `PTYCommandExtractor` 命令提取、`.cast.gz` 离线压缩与磁盘配额治理说明
- [ ] `configs/config.yaml`：补充 `bastion.cast_compress_gzip` 与 `bastion.cast_max_total_mb` 配置及注释
- [ ] `changelog/v5/spec/README.md`：`V1-1F` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 华为真实回显：Tab 补全 + `\x1b[1D \x1b[1D` 退格 + `---- More ----` 按 `q` | `internal/bastion/cmd_extractor_test.go` | 精确输出 `display current-configuration\ndisplay ip interface brief`，零 `discu`/`qdisip interb` 残留 |
| 方向键 `↑` 调出历史命令 & 光标左右插入修改 | `internal/bastion/cmd_extractor_test.go` | `stdin` 仅发 `\x1b[A\r`、`stdout` 回显 `<hw-64>display clock` 时，摘要准确记录 `display clock` |
| 密码提示行严格脱敏 + 并发读写 `-race` | `internal/bastion/cmd_extractor_test.go` | `Password:` / `Passphrase:` 后的输入绝不进入 `Summary()`；并发 `ObserveOutput`/`ObserveInput` 零竞态 |
| `.cast` 关闭自动压缩为 `.cast.gz` 与解压还原一致性 | `internal/bastion/cast_recorder_test.go` | `Close()` 后原 `.cast` 被清理、`.cast.gz` 存在且体积明显缩小，`RelPath()` 以 `.cast.gz` 结尾，Gzip 解压后与原 Asciinema v2 内容 100% 一致 |
| `EnforceCastDiskQuota` LRU 最旧优先淘汰与空目录清理 | `internal/bastion/cast_recorder_test.go` | 写入 3 个不同 `ModTime` 的 `.cast`/`.cast.gz` 超配额时，精准删除最旧文件保留最新文件，总大小 `<= maxTotalBytes` |
| `DownloadAuditCast` 透明支持 `.cast.gz` 与存量 `.cast` + 路径穿越 `403063` | `internal/api/handlers/webssh_test.go` | 下载 `.cast.gz` 返回 HTTP 200 `text/plain` 解压后的合法 Asciinema v2 JSONL；恶意 `../` 仍返 `403063` |

## 9. 验收门

- [ ] `gofmt -l .` 零输出，`go vet ./...` 零告警
- [ ] `go build ./... && go test -race ./internal/bastion/... ./internal/api/handlers/... ./internal/config/...` 全绿
- [ ] `PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增代码单测覆盖率 `≥ 85%`
- [ ] 真实华为设备 WebSSH 实测验证：`dis<Tab>cu<Tab>` → `---- More ----` 按 `q` → `dis<Tab>ip inter<Tab>b<Tab>` 的审计详情精准显示完整命令，且 `.cast.gz` 可在浏览器 `asciinema-player` 正常回放
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(webssh): add stdout PTY command extractor, gzip cast compression and disk quota cleanup（spec 04c，PR V1-1F）`
