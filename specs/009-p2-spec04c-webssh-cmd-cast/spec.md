# Feature Specification: WebSSH 审计增强 — PTY 回显命令精准提取、.cast.gz 离线压缩与磁盘配额治理

**Feature Branch**: `009-p2-spec04c-webssh-cmd-cast`  
**Created**: 2026-12-15  
**Status**: Draft  
**Source PR Spec**: [P2_spec_04c_webssh_cmd_parser_and_cast_storage.md](../../changelog/v5/spec/v1/P2_spec_04c_webssh_cmd_parser_and_cast_storage.md) (`V1-1F`)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 网络设备 PTY 回显精准命令提取与敏感行脱敏 (Priority: P1)

运维人员通过 WebSSH 登录华为 CE6881/NE8000 等网络设备排障时，高频使用 Tab 补全、退格修改、`---- More ----` 翻页按 `q`/空格退出以及方向键 `↑` 调出历史命令。系统必须从设备 `stdout` 虚拟单行缓冲准确还原真实执行的完整 CLI，同时对 `password:`/`passphrase:` 提示后的输入严格脱敏。

**Independent Test**: 使用真实华为 CE6881 回显抓包序列在纯单元测试中验证 `PTYCommandExtractor` 准确输出完整命令且 `-race` 下零竞争。

**Acceptance Scenarios**:

1. **Given** 设备回显包含 `dis<Tab>cu<Tab>` 补全、`\x1b[1D \x1b[1D` 退格修改与 `<hw-64>display current-configuration`，**When** 客户端发送回车，**Then** 审计摘要精确记录 `display current-configuration` 而非原始敲键碎片。
2. **Given** 设备输出 `  ---- More ----` 翻页提示，**When** 用户按空格、回车或 `q` 退出翻页并继续执行下一条 Tab 补全命令，**Then** 翻页按键不产生伪命令且绝不粘连到下一条命令前缀。
3. **Given** 用户按 `↑` 方向键（stdin 仅发 `\x1b[A\r`），**When** 设备回显 `<hw-64>display clock` 后用户回车，**Then** 审计摘要记录 `display clock`。
4. **Given** 设备提示 `Password:` 或 `Passphrase:`，**When** 用户输入密码并回车，**Then** 敏感行被完全丢弃，绝不进入审计摘要。

---

### User Story 2 - 会话结束后 `.cast.gz` 原子离线压缩与透明解压回放 (Priority: P1)

为降低长期运行的磁盘占用，WebSSH 会话进行中保持零延迟追加未压缩 `.cast`，会话结束 `Close()` 后原子流式压缩为 `.cast.gz` 并删除原明文文件；`/api/v1/bastion/audits/:id/cast` 对 `.cast.gz` 与存量 `.cast` 自动识别并透明输出标准 Asciinema v2 纯文本，前端播放器零改动。

**Independent Test**: 单元测试验证 `CastRecorder.Close()` 生成合法 `.cast.gz`、删除原 `.cast` 并更新 `RelPath()`，且 `DownloadAuditCast` 对 `.cast.gz` 与存量 `.cast` 均返回合法 Asciinema v2 `text/plain`。

**Acceptance Scenarios**:

1. **Given** 启用 `cast_compress_gzip=true`，**When** `CastRecorder.Close()` 执行完成，**Then** 生成同路径 `.cast.gz`、删除原 `.cast`、`RelPath()` 更新为 `.cast.gz`，且先 `Close()` 后更新审计记录。
2. **Given** 压缩过程失败，**When** 清理临时 `.tmp` 文件，**Then** 保留原 `.cast` 且 `RelPath()` 不变，确保审计录像零丢失。
3. **Given** 前端请求 `GET /api/v1/bastion/audits/:id/cast`，**When** 底层文件为 `.cast.gz` 或存量 `.cast`，**Then** 后端透明解压或透传输出 `text/plain; charset=utf-8`；若 `.cast.gz` 损坏则返回 `500001` 且不泄露宿主机绝对路径；路径越界仍返回 `403063`。

---

### User Story 3 - 录像目录总磁盘配额 LRU 淘汰与配置治理 (Priority: P2)

当集群长期运行产生大量录像时，除按 `cast_retention_days` 清理过期录像外，还需按 `cast_max_total_mb`（默认 5120MB，支持 `BASTION_CAST_MAX_TOTAL_MB` 覆盖）对 `cast_dir` 执行最旧优先（`ModTime ASC`）LRU 淘汰，并在每日定时任务与单次会话结束时防抖触发。

**Independent Test**: 单元测试写入多个不同 `ModTime` 的 `.cast`/`.cast.gz` 文件超过配额后调用 `EnforceCastDiskQuota`，验证最旧文件被优先删除、最新文件保留且空目录被清理。

**Acceptance Scenarios**:

1. **Given** `cast_dir` 下多个 `.cast` 与 `.cast.gz` 总大小超过 `maxTotalBytes`，**When** 调用 `EnforceCastDiskQuota`，**Then** 按 `ModTime` 从旧到新删除直至总大小 `<= maxTotalBytes` 并清理空日期目录。
2. **Given** 环境变量 `BASTION_CAST_MAX_TOTAL_MB` 被设置，**When** 加载配置，**Then** 覆盖 `BastionConfig.CastMaxTotalMB`；`<= 0` 表示不限制总配额。

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: 新增 `internal/bastion/cmd_extractor.go`（`PTYCommandExtractor`），基于 `stdout` 虚拟单行缓冲（2048 rune 上限）处理 `\r`、`\n`、`\b`、CSI 光标左/右移、行清除（`K`/`0K`/`2K`）、SGR/OSC 剥离（支持跨帧拆分），配合 `stdin` 回车触发提示符剥离提取真实命令并屏蔽密码行与翻页行。
- **FR-002**: `CastRecorder` 新增 `EnableGzipOnClose(enabled bool)`，保持既有 `NewCastRecorder` 签名不变；`Close()` 时流式原子压缩为 `.cast.gz` 并在成功替换后删除原 `.cast` 与更新 `RelPath()`，失败时回退保留原 `.cast`。
- **FR-003**: `CleanupExpiredCasts` 兼容 `.cast` 与 `.cast.gz` 后缀；新增 `EnforceCastDiskQuota(baseDir string, maxTotalBytes int64) (removed int, freedBytes int64, err error)` 实现按 `ModTime ASC` 淘汰超额录像与空目录清理。
- **FR-004**: `BastionConfig` 新增 `CastCompressGzip`（默认 `true`）与 `CastMaxTotalMB`（默认 `5120`，支持 `BASTION_CAST_MAX_TOTAL_MB` 覆盖），同步更新 `configs/config.yaml` 与 `cmd/server/main.go` 定时任务（先过期清理再配额淘汰）。
- **FR-005**: `WebSSHHandler` 接入 `PTYCommandExtractor`，强制在 `recorder.Close()` 后将终态 `RelPath()` 写入审计表，并按单并发 `atomic.Bool` 防抖异步触发配额检查；`DownloadAuditCast` 自动识别 `.cast.gz`/Gzip 魔数透明解压，损坏返回 `500001`（不泄绝对路径），越界仍返回 `403063`。

### Non-Goals (Out of Scope)

- 不包含 S3/MinIO 等远端对象存储归档。
- 不包含任何前端页面或组件改动，也不新增数据库迁移。

## Success Criteria *(mandatory)*

- **SC-001**: `gofmt -l .` 零输出、`go vet ./...`、`go build ./...`、`go test -race ./...` 与 `golangci-lint run --new-from-rev=main --timeout=5m` 全绿。
- **SC-002**: 本篇新增与修改代码测试覆盖率 `≥ 85%`，严格覆盖 Spec §8 全部 6 项核心回归断言。
- **SC-003**: 零新增第三方依赖（纯 Go 标准库 `compress/gzip` 等），零 GPL/AGPL 风险。
