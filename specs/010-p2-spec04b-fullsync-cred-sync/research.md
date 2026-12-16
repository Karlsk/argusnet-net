# Research & Technical Decisions: `P2_spec_04b` (`V1-1E`)

## 1. Existing Code Alignment Findings
- `pkg/crypto.EncryptAESGCM(aesKey []byte, plaintext string) (string, error)` takes `plaintext string` (note: Spec §4.1 pseudocode wrote `[]byte(rec.PlainSecret)` — implementation aligns with the real `pkg/crypto` signature directly).
- `internal/connector/controller/transform.go` (`transformDevice`) already uses an explicit field allowlist (`name`, `vendor-id`, `product-name`, `management-ip`, `connect-status`, `node-type`, `pe-alias`, `platform-id`, `pe-as`, `version`, `pop-id`), guaranteeing zero credential leakage into `Resource.Properties` or `GraphDB`.
- `cmd/server/main.go` currently initializes `syncSvc` at line 379 and `bastionRepo` at line 434. Since `bastionRepo` depends only on `pgPool` (initialized much earlier before `GraphDB`), moving `bastionRepo` creation directly ahead of `syncSvc` enables clean `service.WithBastionCredentialSync(bastionRepo, []byte(cfg.Bastion.AESKey))` injection when `len(cfg.Bastion.AESKey) == 32`.

## 2. Lock Release Semantics in `SyncService.FullSync`
- Previously `FullSync` held `s.lock.Lock()` via `defer s.lock.Unlock()` until function return.
- To prevent holding the write lock during external HTTP credential fetch, AES encryption, and PG upserts, `FullSync` uses a tracked lock guard (`lockHeld := true; defer func() { if lockHeld { s.lock.Unlock() } }()`), explicitly unlocking right after `BulkCreate` (and `snapshotMgr.SetActiveSnapshot` / `CreateFromData` which operates on captured `model.Nodes`/`model.Relations`), and THEN running `s.syncDeviceCredentials(ctx, result)` and `s.recordSyncLog(...)` outside the write lock!
- Wait: note `CreateFromData` does NOT touch `GraphLock` (it uses the in-memory `model.Nodes`/`model.Relations` slice), and `SetActiveSnapshot("")` has its own mutex, so unlocking right after `BulkCreate` (before `syncDeviceCredentials` and `recordSyncLog`) minimizes write-lock hold duration while guaranteeing full mutual exclusion between `ClearDB`+`BulkCreate` and `IncrementalSync`/`Restore`/reads!

## 3. Flexible Controller Credential Endpoint Parsing
- `FetchDeviceCredentialsRaw`:
  - If `apiPaths.DeviceCredentials != ""`: GET that path and decode flexibly supporting JSON array `[...]`, `{"pe-info": [...]}`, `{"data": [...]}`, or `{"items": [...]}`.
  - If `apiPaths.DeviceCredentials == ""`: reuse `c.FetchDevices(ctx)`.
- Default field priority in `extractDeviceCredential` (customizable via `credential_field_map`):
  - `device_uid`: custom → `name` → `device_uid` → `device-uid` → `serial_number` → `serial-number` → `hostname`
  - `username`: custom → `ssh-username` → `ssh_username` → `username` → `login-user`
  - `private_key`: custom → `ssh-private-key` → `ssh_private_key` → `private_key` → `private-key`
  - `password`: custom → `ssh-password` → `ssh_password` → `password` → `login-password`
  - `ssh_port`: custom → `ssh-port` → `ssh_port` → `port` (default 22)
  - `privilege_level`: custom → `privilege-level` → `privilege_level` (default `READ_ONLY`)
  - If `private_key` is non-empty, `AuthType = "PRIVATE_KEY"` and `PlainSecret = privateKey`; else if `password` is non-empty, `AuthType = "PASSWORD"` and `PlainSecret = password`; else skip record quietly.
