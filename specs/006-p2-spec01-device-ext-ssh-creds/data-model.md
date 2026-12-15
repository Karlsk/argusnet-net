# Data Model: Bastion 凭据与设备人工扩展属性 (`P2_spec_01`)

## 1. PostgreSQL 17 Schema (`000022_device_ext_and_ssh_creds.{up,down}.sql`)

### `ssh_credentials`

```sql
CREATE TABLE IF NOT EXISTS ssh_credentials (
    id               BIGSERIAL PRIMARY KEY,
    cred_name        VARCHAR(64) NOT NULL UNIQUE,
    ssh_port         INT NOT NULL DEFAULT 22,
    username         VARCHAR(64) NOT NULL,
    auth_type        VARCHAR(16) NOT NULL DEFAULT 'PASSWORD',
    encrypted_secret TEXT NOT NULL,
    privilege_level  VARCHAR(16) NOT NULL DEFAULT 'READ_ONLY',
    created_by       VARCHAR(64) NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    updated_at       TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
);
```

### `device_ext_attrs`

```sql
CREATE TABLE IF NOT EXISTS device_ext_attrs (
    device_uid        VARCHAR(128) PRIMARY KEY,
    ssh_credential_id BIGINT REFERENCES ssh_credentials(id) ON DELETE SET NULL,
    mgmt_ip_override  VARCHAR(64) NOT NULL DEFAULT '',
    site_location     VARCHAR(128) NOT NULL DEFAULT '',
    owner_team        VARCHAR(64) NOT NULL DEFAULT '',
    custom_tags_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by        VARCHAR(64) NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    updated_at        TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
);

CREATE INDEX IF NOT EXISTS idx_dev_ext_cred ON device_ext_attrs (ssh_credential_id);
CREATE INDEX IF NOT EXISTS idx_dev_ext_tags_gin ON device_ext_attrs USING GIN (custom_tags_jsonb);
```

### Down Migration (`000022_device_ext_and_ssh_creds.down.sql`)

```sql
DROP INDEX IF EXISTS idx_dev_ext_tags_gin;
DROP INDEX IF EXISTS idx_dev_ext_cred;
DROP TABLE IF EXISTS device_ext_attrs;
DROP TABLE IF EXISTS ssh_credentials;
```

## 2. Go Domain Structs (`internal/repository/bastion_repo.go`)

```go
type SSHCredential struct {
	ID              int64     `json:"id"`
	CredName        string    `json:"cred_name"`
	SSHPort         int       `json:"ssh_port"`
	Username        string    `json:"username"`
	AuthType        string    `json:"auth_type"`
	EncryptedSecret string    `json:"-"` // 强制脱敏，绝不序列化输出
	HasSecret       bool      `json:"has_secret"`
	PrivilegeLevel  string    `json:"privilege_level"`
	CreatedBy       string    `json:"created_by"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type DeviceExtAttr struct {
	DeviceUID       string         `json:"device_uid"`
	SSHCredentialID *int64         `json:"ssh_credential_id,omitempty"`
	MgmtIPOverride  string         `json:"mgmt_ip_override"`
	SiteLocation    string         `json:"site_location"`
	OwnerTeam       string         `json:"owner_team"`
	CustomTags      map[string]any `json:"custom_tags"` // 出口始终为非 nil map ({})
	UpdatedBy       string         `json:"updated_by"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}
```
