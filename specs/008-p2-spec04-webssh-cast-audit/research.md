# Research & Design Decisions: P2_spec_04 (V1-1D)

## 1. 独立直连交互式 PTY SSH Session（与 AI 池 100% 物理隔离）

- 为保持高可测性与物理隔离，在 `internal/bastion/webssh_dialer.go` 定义独立接口：
  ```go
  type InteractiveShell interface {
      io.ReadWriteCloser
      Resize(rows, cols int) error
  }
  type InteractiveDialer interface {
      DialInteractive(ctx context.Context, target DialTarget, cols, rows int) (InteractiveShell, error)
  }
  ```
- 真实实现 `NewDefaultInteractiveDialer()` 使用 `golang.org/x/crypto/ssh` 每次按需新建独立 `*ssh.Client` + `*ssh.Session`（`xterm-256color`, `ECHO=1` 保留人类交互回显），**完全不经过 `sshPool` 也不碰 `Gateway.queues`**；`Close()` 同步关闭 `stdin`、`session`、`client` 立即归还华为 VTY 槽位。
- 区别于 AI 只读网关：人类 WebSSH 允许使用绑定设备的任意权限凭据（`READ_ONLY` 或 `READ_WRITE`，用于 L2/L3 运维执行修复 CLI），但全程受 JWT/Ticket 鉴权、单设备并发上限（默认 3）与 `.cast` 录像审计约束。

## 2. 一次性 Ticket 安全模型

- `Issue(claims *auth.CustomClaims, deviceUID string, traceID ...string) string`：
  - 使用 `crypto/rand` 生成 32 字节随机数并编码为 64 位小写 Hex；
  - 规范化 `deviceUID := utils.NormalizeDeviceUID(deviceUID)`；
  - 存入受 `sync.Mutex` 保护的 `map[string]*TicketPayload`，默认 TTL `30s`。
- `Consume(ticket, deviceUID string) (*TicketPayload, bool)`：
  - 单把互斥锁内查表并立即检查：存在 && 未过期 && `payload.DeviceUID == utils.NormalizeDeviceUID(deviceUID)`；
  - 命中后立即 `delete(s.tickets, ticket)`（原子一次性消费，严防重放）；过期票据也顺带删除。
- 注意签名兼容：`Issue(claims *auth.CustomClaims, deviceUID string) string` 与 `IssueWithTrace(claims *auth.CustomClaims, deviceUID, traceID string) string`，既严格满足 `P2_spec_04 §4.1` 精确签名，又支持携带 `trace_id` 关联作战室审计！

## 3. Asciinema v2 `.cast` 格式与 50MB 防护

- 落盘路径：`<baseDir>/<YYYY>/<MM>/<DD>/<session_id>.cast`（相对路径 `YYYY/MM/DD/<session_id>.cast` 存入 `ssh_exec_audits.cast_file_path`）。
- Header 首行：`{"version":2,"width":120,"height":36,"timestamp":<unix_sec>,"title":"..."}\n`。
- 每帧输出：`[<elapsed_sec_float64>,"o","<json_escaped_chunk>"]\n`；通过记录 `lastElapsed` 确保单调不减（避免时钟回拨）。
- 50MB 体积硬限：每次写入前统计已写字节数，若超 `maxBytes`（默认 `50 * 1024 * 1024`），置 `capped = true`、记录一次 `slog.Warn` 并静默丢弃后续录制写入（绝不返回 error 中断人工终端）。

## 4. 命令提取与密码行屏蔽

- 在 WebSSH 代理循环中维护轻量行缓冲 `cmdLineBuf` 与最近输出尾部 `lastOutTail`：
  - 每次收到设备输出，刷新 `lastOutTail` 并检测是否处于密码提示态（包含 `password:`、`passphrase:`、`enter password` 大小写不敏感）；
  - 每次收到客户端 `input` 帧字符：退格（`\x7f`/`\b`）弹出末字符，Ctrl-C（`\x03`）清空当前行，回车（`\r`/`\n`）时若未处于密码提示态且当前行非空，追加到 `commands []string`（汇总用 ` | ` 或 `\n` 拼接入 `command_text`，由仓储自动截断 1024 字符）。

## 5. `.cast` 防路径穿越校验

- 给定审计记录的 `cast_file_path`：
  1. 拒绝空串、绝对路径（`filepath.IsAbs`）、或规范化后包含 `..` / 以 `..` 开头；
  2. 计算 `absBase, _ := filepath.Abs(castDir)` 与 `candidate := filepath.Clean(filepath.Join(absBase, relPath))`；
  3. 严格要求 `strings.HasPrefix(candidate, absBase + string(os.PathSeparator))`；不满足返回 HTTP 403 + `CodeBastionCastPathForbidden (403063)`；
  4. 检查 `os.Stat(candidate)`：不存在返回 HTTP 404 + `CodeBastionCastNotFound (404063)`；
  5. 对已存在文件执行 `filepath.EvalSymlinks` 二次校验仍在 `absBase` 之内，防符号链接逃逸！

## 6. 前端 `asciinema-player` 鉴权 Blob 回放与 Vite 代理

- `web/vite.config.ts` 中 `/api` 代理增加 `ws: true`，让开发期 `ws://localhost:5173/api/v1/webssh/...` 无缝升级代理至 `:8080`。
- 录像回放组件使用 `fetch('/api/v1/bastion/audits/' + id + '/cast', { headers: { Authorization: 'Bearer ' + token } })` 拉取文本 → `new Blob([text], { type: 'text/plain' })` → `URL.createObjectURL(blob)` → `AsciinemaPlayer.create(blobUrl, containerEl, { fit: 'width', autoPlay: true })`；在 `useEffect` cleanup 中调用 `player.dispose()` 与 `URL.revokeObjectURL(blobUrl)` 防止内存泄漏。
- 注意 `web/package.json` 依赖均为合规开源协议：`@xterm/xterm` (MIT)、`@xterm/addon-fit` (MIT)、`asciinema-player` (Apache-2.0)。
