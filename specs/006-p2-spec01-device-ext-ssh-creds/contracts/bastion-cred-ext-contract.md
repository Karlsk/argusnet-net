# Frozen Contract: Bastion Credentials & Device Ext Attrs (`P2_spec_01`, PR `V1-1A`)

## 1. Leaf Package Signatures (Zero Internal Imports)

```go
// pkg/crypto/aes.go
var (
	ErrInvalidAESKeyLength = errors.New("crypto: AES-256 key must be exactly 32 bytes")
	ErrInvalidCiphertext   = errors.New("crypto: invalid or corrupted ciphertext")
)

func EncryptAESGCM(aesKey []byte, plaintext string) (string, error)
func DecryptAESGCM(aesKey []byte, cipherB64 string) (string, error)

// pkg/utils/uri.go
func NormalizeDeviceUID(raw string) string
```

## 2. Repository Contract (`internal/repository/bastion_repo.go`)

```go
var (
	ErrBastionCredentialNotFound  = errors.New("repository: ssh credential not found")
	ErrBastionCredentialInUse     = errors.New("repository: ssh credential is referenced by devices")
	ErrBastionCredentialDuplicate = errors.New("repository: ssh credential name already exists")
	ErrDeviceExtAttrNotFound      = errors.New("repository: device ext attr not found")
)

type BastionRepository interface {
	CreateCredential(ctx context.Context, cred *SSHCredential) error
	UpdateCredential(ctx context.Context, cred *SSHCredential) error
	DeleteCredential(ctx context.Context, id int64, force bool) error
	GetCredential(ctx context.Context, id int64) (*SSHCredential, error)
	ListCredentials(ctx context.Context) ([]*SSHCredential, error)
	UpsertDeviceExtAttr(ctx context.Context, attr *DeviceExtAttr) error
	GetDeviceExtAttr(ctx context.Context, deviceUID string) (*DeviceExtAttr, error)
	BatchGetDeviceExtAttrs(ctx context.Context, deviceUIDs []string) (map[string]*DeviceExtAttr, error)
}
```

## 3. Config & Auth Helper Contract

```go
// internal/config/config.go
type BastionConfig struct {
	AESKey              string `mapstructure:"aes_key"`
	EnforceReadonlyCred bool   `mapstructure:"enforce_readonly_cred"`
	PerDeviceQueueSize  int    `mapstructure:"per_device_queue_size"`
	QueueWaitTimeoutSec int    `mapstructure:"queue_wait_timeout_sec"`
	IdleTTLSec          int    `mapstructure:"idle_ttl_sec"`
	CastDir             string `mapstructure:"cast_dir"`
	CastRetentionDays   int    `mapstructure:"cast_retention_days"`
	WebSSHMaxPerDevice  int    `mapstructure:"webssh_max_per_device"`
}

// internal/api/handlers/auth_helper.go
func currentUsername(c *gin.Context) string
```

## 4. Error Codes (`internal/api/response/response.go`)

| ErrorCode | 常量名 | HTTP Status | 语义 |
|---|---|---|---|
| `404061` | `CodeBastionCredentialNotFound` | `404` | SSH 凭据不存在 |
| `400062` | `CodeBastionCredentialInUse` | `400` | 凭据已被设备绑定且未传 `force=true` |
| `400001` | `CodeBadRequest` | `400` | 端口不在 `1~65535`、`auth_type`/`privilege_level` 非法、必填项缺失或名称重复 |

## 5. REST Routes

| Method | Path | Response |
|---|---|---|
| `GET` | `/api/v1/bastion/credentials` | `200` `response.OK(c, list)`（零密文/明文，仅 `has_secret`） |
| `POST` | `/api/v1/bastion/credentials` | `201` `response.Created(c, cred)` |
| `PUT` | `/api/v1/bastion/credentials/:id` | `200` `response.OK(c, cred)`（`secret == ""` 保留原密文） |
| `DELETE` | `/api/v1/bastion/credentials/:id` | `200` `response.OK(c, ...)`（`?force=true` 允许强制删，否则被绑定返回 `400062`） |
| `GET` | `/api/v1/devices/:uid/ext` | `200` `response.OK(c, attr)`（自动 `NormalizeDeviceUID`，`custom_tags` 恒为 `{}` 非 `null`） |
| `PUT` | `/api/v1/devices/:uid/ext` | `200` `response.OK(c, attr)`（Upsert，校验 `ssh_credential_id` 存在性） |

## 6. Service Integration (`internal/service/analysis_service.go`)

```go
func WithAnalysisBastionRepo(repo repository.BastionRepository) AnalysisOption
```

- `QueryTopologyPaged` 在 `label == "Device"` 且 `s.bastionRepo != nil` 时，于 `GraphLock` 释放后批量调用 `BatchGetDeviceExtAttrs` 合并 `_ext`；查询失败仅 `slog.Warn` 降级，不中断拓扑响应。
