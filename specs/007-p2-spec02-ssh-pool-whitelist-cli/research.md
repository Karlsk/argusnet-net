# Research & Design Decisions: P2_spec_02 (V1-1B)

## 1. 华为 VRPv8 只读白名单规则（`internal/bastion/whitelist.go`）

1. **注入与多命令硬阻断**（先于空白折叠检查）：
   - 严禁包含 `\r`、`\n`、`\x00`、`;`、`&&`、`||`、`` ` ``、`$()`、`>`、`<`。
2. **空白规范化**：
   - 将所有连续空白折叠为单空格并去除首尾空白；空串直接拒绝。
3. **全局危险关键字黑名单**（按词边界大小写不敏感匹配）：
   - `system-view`、`sys`（独立首词）、`undo`、`reset`、`reboot`、`save`、`commit`、`delete`、`format`、`shutdown`、`debugging`、`stelnet`、`telnet`、`ssh`、`ftp`、`tftp`、`sftp`、`upgrade`、`startup`、`patch`、`quit`、`return`、`screen-length`、`user-interface`、`acl`、`rollback`。
4. **管道符校验**：
   - 按 `|` 切分，主命令为第 0 段，后续每段首词必须为 `include`、`exclude`、`begin` 或 `section` 且必须带至少 1 个非空过滤参数；严禁空管道段或非法过滤动词。
5. **允许命令前缀与细化校验**：
   - **`display ...`**：
     - 至少包含子命令（不能仅 `"display"`）。
     - **大表防护**：若主命令为无过滤条件的以下全表查询（既无额外前缀/地址/`statistics`/`summary`/`peer`/`verbose` 参数，且无合法 `| include`/`| begin`/`| section` 过滤管道），一律阻断返回 `ErrCommandBlocked`：
       - `display bgp routing-table`（含 `display bgp vpnv4 all routing-table`、`display bgp ipv6 unicast routing-table` 等以 `routing-table` 结尾的 BGP 全表）
       - `display ipv6 routing-table`（无具体前缀/参数且无过滤管道）
       - `display ip routing-table`（无具体前缀/参数且无过滤管道；带具体目标 IP/掩码或 `statistics` 或管道过滤允许）
   - **`ping ...` / `tracert ...`**（`isProbeCmd = true`）：
     - 解析参数，校验：
       - `-c <n>`：必须为整数且 `1 <= n <= 5`（默认安全）；
       - `-s <n>`：必须为整数且 `1 <= n <= 1500`；
       - 拒绝未知危险选项或缺少探测目标（必须存在合法目标 IP/主机名参数）。
   - 其他非 `display` / `ping` / `tracert` 开头的命令全部拒绝。

## 2. 通用清洗与 8KB 智能头尾截断（`internal/bastion/cleaner.go`）

- 剥离 ANSI 转义序列（CSI `\x1b\[[0-9;?]*[ -/]*[@-~]` 与常见控制符 `\r`、`\x08`）。
- 统一换行符为 `\n`，按行切分：
  - 若首行等于原始命令文本或以 `<sysname> <cmd>` 开头，剥离首行回显；
  - 若尾行匹配用户视图提示符 `<...>`（或空行），剥离尾部提示符行；
  - 移除残留 `---- More ----` 标记行。
- 统计 `totalLines = len(lines)`；若清洗后字节长度 `<= maxBytes`（默认 `8192`），直接返回 `truncated = false`。
- 若超过 `maxBytes`：
  - 若 `len(lines) > 120`（`80 + 40`），拼接 `lines[:80]` + `\n... [omitted N lines, total M lines; narrow with '| include <keyword>' or inspect full raw output via audit_id] ...\n` + `lines[len(lines)-40:]`；
  - 若保留头尾行后仍超 `maxBytes`（例如单行极长），按字节安全兜底保留头部约 `maxBytes*2/3` + 省略标记 + 尾部约 `maxBytes/4`，保证输出永不超限且 `truncated = true`。

## 3. AI 专属 SSH 连接池与脏 Shell 强销毁状态机（`internal/bastion/pool.go`）

- **抽象可测接口**：
  ```go
  type SSHShell interface {
      Exec(ctx context.Context, cmd string, maxBytes int) (rawOutput string, dirty bool, err error)
      Close() error
  }
  type SSHDialer interface {
      Dial(ctx context.Context, target DialTarget) (SSHShell, error)
  }
  ```
- **真实 `DefaultSSHDialer`（`golang.org/x/crypto/ssh`）**：
  - 支持 `PASSWORD`（`ssh.Password` + `ssh.KeyboardInteractive` 兼容华为设备）与 `PRIVATE_KEY`（`ssh.ParsePrivateKey`）；
  - 拨号超时 `min(ctx deadline, 10s)`，打开 PTY (`vt100`, 200x50) 与 `session.Shell()`，等待初始用户视图提示符 `<sysname>`，发送 `screen-length 0 temporary\n` 并等待提示符就绪；
  - `Exec(ctx, cmd, maxBytes)`：
    - 写入 `cmd + "\n"`；
    - 独立读循环（受 `ctx.Done()` 驱动，超时/取消时直接关闭底层 `session`/`client` 解除阻塞读，避免 goroutine 泄漏！）；
    - 检测输出是否超过 `256KB` → 立即置 `dirty = true` 并停止；
    - 检测 `---- More ----` → 写入 `"q"` 退出分页并标记截断；
    - 检测系统视图 `[sysname]` 或交互确认 `[Y/N]` → 置 `dirty = true` 返回错误；
    - 仅当完整读到干净用户视图提示符 `<sysname>` 且无错、`!dirty` 时返回 `dirty = false, err = nil`。
- **AI 池复用纪律**：
  - 按 `deviceUID` 维护单条 `*pooledShell`（`shell SSHShell`, `credSig string`, `lastUsed time.Time`）；
  - 每次获取前检查 `credSig`（IP/Port/Username/EncryptedSecret 哈希）与空闲是否超过 `idleTTL (180s)`：变更或过期则先 `Close()` 销毁再重建；
  - 执行结束后：若 `err != nil || dirty || ctx.Err() != nil` → 立即调用 `shell.Close()` 并从池中移除，绝不复用；否则归还池并刷新 `lastUsed`。

## 4. `singleflight.DoChan` + 单设备 `1+8` 有界串行队列（`internal/bastion/gateway.go`）

- **并发流水线顺序**：
  1. 归一化 `deviceUID`、校验命令白名单（不通过直接写 `BLOCKED_WHITELIST` 审计并返回 `ErrCommandBlocked`）；
  2. 查 15s 内存 TTL 缓存（key: `deviceUID + ":" + md5(cleanCmd)`）：命中直接写 `CACHE_HIT` 审计并返回 `cached: true`（不占队列、不碰 SSH）；
  3. 解析设备定位（`device_ext_attrs` + `DeviceLocator`）与凭据（`GetCredential` + `enforce_readonly_cred` 检查 + `DecryptAESGCM`）：任何前置校验失败均记录对应状态审计并快速返回，不占队列；
  4. `g.sfGroup.DoChan(cacheKey, ...)` 合并同设备同命令并发：
     - 内部执行使用独立 `execCtx, cancel := context.WithTimeout(context.Background(), queueWaitTimeout + cmdTimeout)`（不继承 Caller A 的 `ctx`，防止 Caller A 取消连坐 Caller B！）；
     - 内部先尝试非阻塞占位 `queueGate`（`cap = 1 + perDeviceQueueSize`，默认 `9`）：满时立即返回 `ErrDeviceBusy`（`DEVICE_BUSY` 审计）；
     - 占位后等待 `execLock`（`cap = 1`），最长等待 `queueWaitTimeout (15s)`：超时返回 `ErrQueueTimeout`（映射为 `429061` + `QUEUE_TIMEOUT` 审计）；
     - 获得 `execLock` 后以 `cmdTimeout`（普通 `display` `10s`，`ping`/`tracert` `15s`）执行池内 SSH 命令、清洗/解析、写 15s 缓存并返回；
  5. 外层 `select { case <-ctx.Done(): return nil, ctx.Err() case res := <-ch: ... }`：每个调用方根据结果独立落审计并返回。

## 5. `circuitbreaker.go` `skip_global_cb` + `ReleaseHalfOpen` 修复

- 在 `circuitBreaker` 新增：
  - `stateSnapshot() CircuitState`
  - `releaseHalfOpen()`：加锁检查 `if cb.state == StateHalfOpen { cb.halfOpenPending = false }`（不改状态、不计失败，释放唯一探测槽位避免永久 503 死锁！）。
- 在 `CBManager` 暴露 `State() CircuitState` 与 `ReleaseHalfOpen()`。
- 在 `CircuitBreaker` 中间件 `c.Next()` 之后优先检查：
  ```go
  if skip, _ := c.Get("skip_global_cb"); skip == true {
      if state() == StateHalfOpen {
          releaseHalfOpen()
      }
      return
  }
  ```
- 注意：需同时核查 `circuitBreaker.allow()` 中 `StateOpen -> StateHalfOpen` 分支：`cb.state = StateHalfOpen; cb.halfOpenPending = true`（确保首次从 Open 切入 HalfOpen 时就标记 `halfOpenPending = true`，若该探测请求带 `skip_global_cb` 则被 `releaseHalfOpen()` 复位为 `false`，使下一个正常请求得以探测恢复！注意现有测试 `TestCircuitBreaker_Allow_Open_AfterTimeout` 与 `TestCircuitBreaker_Allow_HalfOpen_First` 校验 `allow()` 后再调 `allow()` 的行为，修改前须逐行核对既有单测确保零破坏！）。
  - 核查 `circuitbreaker.go:50-63`：原代码在 `StateOpen -> StateHalfOpen` 设 `halfOpenPending = false`，下一请求再进 `StateHalfOpen` 才设 `halfOpenPending = true`。因此 `releaseHalfOpen()` 复位 `halfOpenPending = false` 在两种情况下均安全且 100% 不破坏既有单测！
