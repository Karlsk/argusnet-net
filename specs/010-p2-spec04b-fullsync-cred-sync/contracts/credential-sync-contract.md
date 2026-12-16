# Frozen Contract: FullSync Device Credential Sync (`P2_spec_04b`, PR `V1-1E`)

## 1. Exported Go Symbols

```go
// internal/connector/interface.go
type DeviceCredentialRecord struct {
    DeviceUID      string
    ConnectorName  string
    SSHPort        int
    Username       string
    AuthType       string
    PlainSecret    string
    PrivilegeLevel string
}

type DeviceCredentialFetcher interface {
    FetchDeviceCredentials(ctx context.Context) ([]DeviceCredentialRecord, error)
}

// internal/repository/bastion_repo.go (BastionRepository additions)
UpsertSyncedCredential(ctx context.Context, cred *SSHCredential) error
BindSyncedDeviceCredential(ctx context.Context, deviceUID string, credID int64) (bound bool, err error)

// internal/service/sync_service.go
type SyncResult struct {
    NodesCreated             int
    RelationsCreated         int
    OrphanEdgesSkipped       int
    CredentialsSynced        int
    CredentialsSkippedManual int
    Warnings                 []assembler.ValidationWarning
    Duration                 time.Duration
}

func WithBastionCredentialSync(repo repository.BastionRepository, aesKey []byte) SyncOption
func WithCredentialSyncFunc(fn func() bool) SyncOption
```

## 2. Deduplication & Security Redlines
- Credential name: `fmt.Sprintf("sync:%s:%s:%s", connectorName, username, hex.EncodeToString(fp[:6]))`, where `fp = sha256(connectorName|username|authType|port|privLevel|plainSecret)`.
- Zero plaintext secrets in `Resource.Properties`, `graph_nodes.props_jsonb`, `log/slog`, `assembler.ValidationWarning`, or REST responses.
- `syncDeviceCredentials` runs AFTER `GraphLock` write lock release; any failure logs `slog.Warn` + `ValidationWarning{Type: "credential_sync_error"}` and never fails `FullSync`.
