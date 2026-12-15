# Implementation Plan: WebSSH 审计增强 — PTY 回显命令精准提取、.cast.gz 离线压缩与磁盘配额治理

**Branch**: `009-p2-spec04c-webssh-cmd-cast` | **Date**: 2026-12-15 | **Spec**: [spec.md](./spec.md)  
**Source PR Spec**: [P2_spec_04c_webssh_cmd_parser_and_cast_storage.md](../../changelog/v5/spec/v1/P2_spec_04c_webssh_cmd_parser_and_cast_storage.md) (`V1-1F`)

## Summary

本篇在不新增数据库迁移、不修改前端页面的前提下，在 `internal/bastion`、`internal/config`、`internal/api/handlers` 与 `cmd/server` 落地三项生产级审计与存储治理能力：
1. 新增 `PTYCommandExtractor`（`internal/bastion/cmd_extractor.go`），通过维护设备 `stdout` 单行虚拟行缓冲与跨帧 ANSI 状态机精准提取真实执行的完整 CLI，彻底解决 Tab 补全、退格重绘、`---- More ----` 翻页及 `↑` 历史命令导致的审计失真，并严格屏蔽密码输入行；
2. 升级 `CastRecorder` 支持 `EnableGzipOnClose`（原子 `.cast.gz.tmp` → `os.Rename` → 删除原 `.cast` → 更新 `RelPath()`，失败回退保留原 `.cast`），并扩展 `CleanupExpiredCasts` 与新增 `EnforceCastDiskQuota` 实现按 `ModTime ASC` 淘汰超额录像；
3. 扩展 `BastionConfig`（`cast_compress_gzip`、`cast_max_total_mb` / `BASTION_CAST_MAX_TOTAL_MB`）并改造 `WebSSHHandler` 与 `cmd/server/main.go`，确保 `recorder.Close()` 后再落库终态 `RelPath()`、`DownloadAuditCast` 透明解压 `.cast.gz` 与存量 `.cast`、以及会话结束防抖配额检查与后台每日配额清理。

## Technical Context

- **Language/Version**: Go 1.26.1（module `gitlab.com/pml/network-digital-twin`，`CGO_ENABLED=0` 静态编译）
- **Dependencies**: 零新增第三方依赖（全部基于 Go 标准库 `compress/gzip`、`bufio`、`io`、`os`、`path/filepath`、`regexp`、`sync/atomic`）
- **Storage**: 复用 `000023_ssh_exec_audits`（0 新迁移）；本地磁盘 `cast_dir` 支持 `.cast` 与 `.cast.gz` 双格式
- **Testing**: 表驱动纯单测 + `-race` 并发验证 + 覆盖率门禁 `≥ 85%`（`internal/bastion`、`internal/api/handlers`、`internal/config`）

## Constitution Check

- **Principle I (Layered IR)**: 不涉及图/Schema 层，严格遵守分层边界，零业务 Cypher。
- **Principle II (Interface-First & DI)**: 无全局变量、无 `init()`；`WebSSHHandler` 通过 `config.BastionConfig` 注入压缩与配额参数。
- **Principle IV (TDD)**: 严格按 `RED → GREEN → REFACTOR` 实施，目标新增代码覆盖率 `≥ 85%`，全量 `-race` 通过。
- **Principle VI (Error Handling & API Envelope)**: 复用既有 `403063`/`404063`/`500001` 错误码，Gzip 解压失败不泄露宿主机绝对路径。
- **Principle VII (Security & License)**: 密码提示行严格脱敏；`resolveSafeCastPath` 路径穿越与符号链接防线保持不变；零新增第三方依赖，零 GPL/AGPL。

## Project Structure (Deliverables Mapping)

```text
internal/bastion/
├── cmd_extractor.go           # [NEW] PTYCommandExtractor (stdout 虚拟单行缓冲 + ANSI 跨帧状态机 + 提示符剥离)
├── cmd_extractor_test.go      # [NEW] 华为 CE6881 真实抓包回显/Tab/退格/More/历史/密码/跨帧/-race 单测
├── cast_recorder.go           # [MOD] EnableGzipOnClose + Close() 原子压缩 + CleanupExpiredCasts(.cast.gz) + EnforceCastDiskQuota
└── cast_recorder_test.go      # [MOD] Gzip 压缩还原、回退保留、过期 .cast.gz 清理与磁盘配额 LRU 单测

internal/config/
├── config.go                  # [MOD] BastionConfig 新增 CastCompressGzip / CastMaxTotalMB + BASTION_CAST_MAX_TOTAL_MB
└── config_test.go             # [MOD] 新增默认值与 BASTION_CAST_MAX_TOTAL_MB 覆盖单测

configs/
└── config.yaml                # [MOD] bastion 段补充 cast_compress_gzip 与 cast_max_total_mb

internal/api/handlers/
├── webssh.go                  # [MOD] 接入 PTYCommandExtractor、Close 后落终态 RelPath、防抖配额触发、DownloadAuditCast 透明解压
└── webssh_test.go             # [MOD] .cast.gz 自动压缩落库与透明下载、存量 .cast 兼容、损坏 .cast.gz 500001 与路径穿越 403063

cmd/server/
└── main.go                    # [MOD] 每日定时清理在 CleanupExpiredCasts 后执行 EnforceCastDiskQuota
```
