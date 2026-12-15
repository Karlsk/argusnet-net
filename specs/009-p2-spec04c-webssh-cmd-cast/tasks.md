# Tasks: WebSSH 审计增强 — PTY 回显命令精准提取、.cast.gz 离线压缩与磁盘配额治理

**Input**: Design documents from `/specs/009-p2-spec04c-webssh-cmd-cast/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/webssh-audit-contract.md](./contracts/webssh-audit-contract.md)  
**Source PR Spec**: [P2_spec_04c_webssh_cmd_parser_and_cast_storage.md](../../changelog/v5/spec/v1/P2_spec_04c_webssh_cmd_parser_and_cast_storage.md) (`V1-1F`)

**Tests**: 严格遵循 TDD（红→绿→重构），覆盖率目标 `≥ 85%`，全量 `-race` 通过。

---

## Phase 1: `PTYCommandExtractor` — PTY 回显虚拟单行缓冲与命令提取 (Priority: P1) 🎯 MVP

**Goal**: 实现线程安全的 `PTYCommandExtractor`，精准解析华为 VRPv8 及通用设备回显中的 Tab 补全、退格、翻页、历史命令与密码脱敏。

**Independent Test**: `go test -race -cover -run TestPTYCommandExtractor ./internal/bastion/...`

- [X] T001 [US1] 编写 `internal/bastion/cmd_extractor_test.go`（TDD RED，对应原 Spec T1 & §8）：
  - 华为 CE6881 真实回显：Tab 补全（`dis<Tab>cu<Tab>`）+ `\x1b[1D \x1b[1D` 退格修改 + `---- More ----` 按空格/回车/`q` 退出 + 下一条 Tab 补全命令，精确输出 `display current-configuration\ndisplay ip interface brief`，零 `discu`/`qdisip interb` 残留；
  - 方向键 `↑` 调出历史命令（stdin 仅 `\x1b[A\r`、stdout 回显 `<hw-64>display clock`）与光标左右移插入修改、空回车不产生记录、Cisco/Linux `#`/`$`/`>` 提示符与无提示符非回显回退；
  - 跨 chunk 拆分的 CSI/SGR/OSC 转义序列；
  - `Password:` / `Passphrase:` / `Enter old password:` / `New password:` 严格脱敏 + 并发 `ObserveOutput`/`ObserveInput` `-race` 零竞态 + 16KB 摘要上限截断保护。
- [X] T002 [US1] 实现 `internal/bastion/cmd_extractor.go`（`NewPTYCommandExtractor`、`ObserveOutput`、`ObserveInput`、`Summary`），使 T001 转绿。

---

## Phase 2: `CastRecorder` 离线 Gzip 压缩与磁盘配额 LRU 清理 (Priority: P1) 🎯 MVP

**Goal**: 升级 `CastRecorder` 支持 `Close()` 原子 Gzip 压缩（失败回退不丢录像）、`CleanupExpiredCasts` 双后缀兼容与 `EnforceCastDiskQuota` 按 `ModTime ASC` 淘汰。

**Independent Test**: `go test -race -cover -run 'TestCastRecorder|TestCleanupExpiredCasts|TestEnforceCastDiskQuota' ./internal/bastion/...`

- [X] T003 [US2] 在 `internal/bastion/cast_recorder_test.go` 补充 TDD RED 用例（对应原 Spec T2 & §8）：
  - `EnableGzipOnClose(true)` 后 `Close()` 生成 `.cast.gz`、删除原 `.cast`、`RelPath()` 以 `.cast.gz` 结尾、体积明显缩小且 Gzip 解压后与原 Asciinema v2 内容 100% 一致；
  - `CleanupExpiredCasts` 同时清理过期 `.cast` 与 `.cast.gz` 并保留期内文件；
  - `EnforceCastDiskQuota` 写入 3 个不同 `ModTime` 的 `.cast`/`.cast.gz` 超配额时按最旧优先精准删除直至 `<= maxTotalBytes` 并清理空目录，以及 `maxTotalBytes <= 0` 不淘汰。
- [X] T004 [US2] 改造 `internal/bastion/cast_recorder.go` 新增 `EnableGzipOnClose`、`Close()` 原子流式 `.cast.gz.tmp` → `os.Rename` 压缩与失败回退、更新 `CleanupExpiredCasts` 支持 `.cast.gz`、新增 `EnforceCastDiskQuota`，使 T003 转绿。

---

## Phase 3: 配置扩展、后台定时配额清理与 `WebSSHHandler` 集成 (Priority: P1)

**Goal**: 扩展 `BastionConfig` 与 `configs/config.yaml`，改造 `WebSSHHandler` 与 `cmd/server/main.go` 打通端到端精准审计、`.cast.gz` 落库与透明解压下载。

**Independent Test**: `go test -race -cover ./internal/config/... ./internal/api/handlers/...`

- [X] T005 [P] [US3] 更新 `internal/config/config.go`（新增 `CastCompressGzip` 默认 `true`、`CastMaxTotalMB` 默认 `5120` 与 `BASTION_CAST_MAX_TOTAL_MB` 环境变量覆盖）、`configs/config.yaml` 补充配置注释，并在 `internal/config/config_test.go` 补充默认值与环境变量覆盖单测（对应原 Spec T3）。
- [X] T006 [US2] 在 `internal/api/handlers/webssh_test.go` 补充 TDD RED 用例（对应原 Spec T4 & §8）：
  - 启用 `CastCompressGzip: true` 时，WebSSH 断连后审计表 `cast_file_path` 为 `.cast.gz`，`GET /api/v1/bastion/audits/:id/cast` 透明解压返回 HTTP 200 `text/plain` 合法 Asciinema v2 JSONL；
  - 华为 Tab 补全 + `---- More ----` 按 `q` 场景端到端落库 `command_text` 精准无残留；
  - 兼容存量未压缩 `.cast` 文件下载；损坏 `.cast.gz` 返回 HTTP 500 + `500001` 且不泄露绝对路径；路径穿越 `../../etc/passwd` 仍返 `403063`。
- [X] T007 [US2] 改造 `internal/api/handlers/webssh.go`（替换私有 `cmdSummaryTracker` 为 `bastion.NewPTYCommandExtractor`、按 `cfg.CastCompressGzip` 启用压缩、强制 `recorder.Close()` 后落库终态 `RelPath()`、会话结束单并发 `atomic.Bool` 防抖触发 `EnforceCastDiskQuota`、`DownloadAuditCast` 透明识别 `.cast.gz`/Gzip 魔数解压）并更新 `cmd/server/main.go` 定时任务先 `CleanupExpiredCasts` 再 `EnforceCastDiskQuota`，使 T006 转绿。

---

## Phase 4: 文档同步与全量验收门禁 (Priority: P2)

- [X] T008 [P] 同步文档（对应原 Spec §7）：
  - 更新 `AGENTS.md` & `CLAUDE.md`（逐字节一致）：补充 `PTYCommandExtractor` 命令提取、`.cast.gz` 离线压缩与磁盘配额治理说明；
  - 更新 `changelog/v5/spec/README.md`：`V1-1F`（篇号 04c）状态由 `[ ]` 更新为 `[x]`。
- [X] T009 运行全量验收门禁（对应原 Spec §9）：
  - `gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -race -cover ./internal/bastion/... ./internal/api/handlers/... ./internal/config/...`（核验新增代码覆盖率 `≥ 85%`）、`go test -race -short ./...`、`golangci-lint run --new-from-rev=main --timeout=5m`、`diff -q AGENTS.md CLAUDE.md`、零业务 Cypher `grep`；
  - 输出 Spec 级验收报告与分拆 commit 计划（代码按模块拆分，文档独立提交）。
