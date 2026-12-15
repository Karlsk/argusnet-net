# Frozen Contract: WebSSH Terminal & Asciinema Cast Audit (`P2_spec_04`, PR `V1-1D`)

## 1. Go Exported Symbols (`internal/bastion`)

```go
func NewTicketStore(ttl time.Duration) *TicketStore
func (s *TicketStore) Issue(claims *auth.CustomClaims, deviceUID string) string
func (s *TicketStore) IssueWithTrace(claims *auth.CustomClaims, deviceUID, traceID string) string
func (s *TicketStore) Consume(ticket, deviceUID string) (*TicketPayload, bool)
func (s *TicketStore) Close()

func NewCastRecorder(baseDir, sessionID string, cols, rows int, title string, maxBytes int64) (*CastRecorder, error)
func (r *CastRecorder) WriteOutput(chunk string)
func (r *CastRecorder) RelPath() string
func (r *CastRecorder) Capped() bool
func (r *CastRecorder) Close() error
func CleanupExpiredCasts(baseDir string, retentionDays int) (int, error)
```

## 2. Error Codes (`internal/api/response/response.go`, `MM=06`)

| Code | 常量名 | HTTP | 语义 |
|---|---|---|---|
| `401061` | `CodeBastionTicketInvalid` | `401` | WebSSH Ticket 缺失、过期、已消费或与设备不匹配 |
| `429062` | `CodeBastionWebSSHLimitExceeded` | `429` | 单设备并发 WebSSH 会话数达到上限（默认 `3`） |
| `403063` | `CodeBastionCastPathForbidden` | `403` | `.cast` 路径越界穿越防护触发 |
| `404063` | `CodeBastionCastNotFound` | `404` | `.cast` 录像文件不存在或已过期清理 |

## 3. REST & WebSocket Routes

| Method | Path | Auth | Behavior |
|---|---|---|---|
| `POST` | `/api/v1/webssh/tickets` | JWT / API Key (`middleware.Auth`) | 签发 30s 一次性 Ticket，返回 `{"ticket":"<64-hex>","expires_in_sec":30}` |
| `GET` | `/api/v1/webssh/:device_uid?ticket=...&cols=120&rows=36` | `middleware.Auth` 放行 GET，Handler 原子核销 Ticket | 独立直连 `*ssh.Client` + PTY，双工代理 `input`/`resize` + `.cast` 录制 + 15m 空闲断连 |
| `GET` | `/api/v1/bastion/audits/:id/cast` | JWT / API Key (`middleware.Auth`) | 防路径穿越校验后流式返回 `text/plain; charset=utf-8` `.cast` 文件 |

## 4. Frontend Contracts

- Shared Drawer Props (`web/src/components/Bastion/WebSSHTerminalDrawer.tsx`):
  ```ts
  export interface WebSSHTerminalDrawerProps {
    deviceUid: string;
    hostname: string;
    open: boolean;
    presetCli?: string;
    onClose: () => void;
  }
  ```
- Page route: `/bastion` (`web/src/pages/BastionAudit.tsx`, registered in `web/src/App.tsx` & `web/src/components/Layout/AppLayout.tsx`).
- Cast playback: `fetch('/api/v1/bastion/audits/:id/cast', { headers: { Authorization } })` → `URL.createObjectURL(blob)` → `asciinema-player` → `URL.revokeObjectURL` on unmount/close.
