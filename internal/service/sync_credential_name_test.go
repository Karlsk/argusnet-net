package service

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// testSyncAESKey 是自动同步凭据测试用的 32 字节 AES 密钥（仅测试夹具，非真实密钥）。
var testSyncAESKey = []byte("0123456789abcdef0123456789abcdef")

func TestSyncedCredentialName_FitsColumnAndKeepsShape(t *testing.T) {
	cases := []struct {
		name     string
		connName string
		username string
	}{
		{"short", "ctrl-prod", "netops"},
		{"long_connector", strings.Repeat("c", 200), "netops"},
		{"long_username", "ctrl-prod", strings.Repeat("u", 200)},
		{"both_long", strings.Repeat("c", 200), strings.Repeat("u", 200)},
		{"multibyte", "控制器-生产环境", "运维-网络"},
		{"both_long_multibyte", strings.Repeat("控", 200), strings.Repeat("运", 200)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, err := syncedCredentialName(testSyncAESKey, tc.connName, tc.username, "PASSWORD", 22, "READ_ONLY", "pw")
			if err != nil {
				t.Fatalf("syncedCredentialName() error = %v", err)
			}
			if n := utf8.RuneCountInString(name); n > syncedCredNameMaxRunes {
				t.Errorf("cred_name has %d chars, must fit VARCHAR(64): %q", n, name)
			}
			if !strings.HasPrefix(name, "sync:") {
				t.Errorf("cred_name must start with sync:, got %q", name)
			}
			if suffix := name[len(name)-syncedCredNameHexLen:]; strings.Trim(suffix, "0123456789abcdef") != "" {
				t.Errorf("cred_name must end with 12 lowercase hex chars, got %q", name)
			}
			if !utf8.ValidString(name) {
				t.Errorf("cred_name must not split a multibyte rune: %q", name)
			}
		})
	}
}

func TestSyncedCredentialName_TruncationKeepsMeaningfulPrefix(t *testing.T) {
	conn := strings.Repeat("c", 200)
	name, err := syncedCredentialName(testSyncAESKey, conn, "netops", "PASSWORD", 22, "READ_ONLY", "pw")
	if err != nil {
		t.Fatalf("syncedCredentialName() error = %v", err)
	}
	// 固定开销 19 字符：连接器名分到一半预算，用户名拿到剩余全部
	if !strings.Contains(name, strings.Repeat("c", 22)+":netops:") {
		t.Errorf("short username must get all the budget left by the connector segment, got %q", name)
	}
}

func TestSyncedCredentialName_KeyedAndCoversAllFields(t *testing.T) {
	base := func() (string, error) {
		return syncedCredentialName(testSyncAESKey, "ctrl-prod", "netops", "PASSWORD", 22, "READ_ONLY", "pw")
	}
	want, err := base()
	if err != nil {
		t.Fatalf("syncedCredentialName() error = %v", err)
	}
	same, err := base()
	if err != nil || same != want {
		t.Errorf("must be deterministic: (%q, %v) vs %q", same, err, want)
	}

	variants := map[string]func() (string, error){
		"key": func() (string, error) {
			return syncedCredentialName([]byte("ffffffffffffffffffffffffffffffff"), "ctrl-prod", "netops", "PASSWORD", 22, "READ_ONLY", "pw")
		},
		"secret": func() (string, error) {
			return syncedCredentialName(testSyncAESKey, "ctrl-prod", "netops", "PASSWORD", 22, "READ_ONLY", "other")
		},
		"port": func() (string, error) {
			return syncedCredentialName(testSyncAESKey, "ctrl-prod", "netops", "PASSWORD", 2222, "READ_ONLY", "pw")
		},
		"auth_type": func() (string, error) {
			return syncedCredentialName(testSyncAESKey, "ctrl-prod", "netops", "PRIVATE_KEY", 22, "READ_ONLY", "pw")
		},
		"priv_level": func() (string, error) {
			return syncedCredentialName(testSyncAESKey, "ctrl-prod", "netops", "PASSWORD", 22, "READ_WRITE", "pw")
		},
		"username": func() (string, error) {
			return syncedCredentialName(testSyncAESKey, "ctrl-prod", "ops", "PASSWORD", 22, "READ_ONLY", "pw")
		},
		"conn_trunc": func() (string, error) {
			return syncedCredentialName(testSyncAESKey, strings.Repeat("c", 200), "netops", "PASSWORD", 22, "READ_ONLY", "pw")
		},
		"conn_beyond": func() (string, error) {
			return syncedCredentialName(testSyncAESKey, strings.Repeat("c", 200)+"Z", "netops", "PASSWORD", 22, "READ_ONLY", "pw")
		},
	}
	for field, fn := range variants {
		got, err := fn()
		if err != nil {
			t.Fatalf("%s: error = %v", field, err)
		}
		if got == want {
			t.Errorf("changing %s must change the credential name", field)
		}
	}
}

// runCredentialSync 以给定的凭据记录跑一次 FullSync，返回自动同步产生的凭据列表。
func runCredentialSync(t *testing.T, records []connector.DeviceCredentialRecord) []*repository.SSHCredential {
	t.Helper()

	bastionRepo := repository.NewMemBastionRepository()
	credConn := &mockCredConnector{
		mockConnector: &mockConnector{
			name:        "ctrl-prod",
			entityTypes: []string{"Device"},
		},
		creds: records,
	}
	registry := connector.NewConnectorRegistry()
	registry.Register(credConn)
	reg := loadTestOntology(t)

	svc := NewSyncService(
		registry,
		normalizer.NewNormalizer(reg),
		assembler.NewGraphAssembler(reg),
		&mockGraphDB{},
		snapshot.NewGraphLock(),
		nopEventBus{},
		nopEventBus{},
		WithBastionCredentialSync(bastionRepo, testSyncAESKey),
	)

	if _, err := svc.FullSync(context.Background()); err != nil {
		t.Fatalf("FullSync() error = %v", err)
	}
	creds, err := bastionRepo.ListCredentials(context.Background())
	if err != nil {
		t.Fatalf("ListCredentials failed: %v", err)
	}
	return creds
}

func TestFullSync_CredentialSync_NameFitsColumnAndDedups(t *testing.T) {
	long := strings.Repeat("x", 200)
	record := func(uid, secret string) connector.DeviceCredentialRecord {
		return connector.DeviceCredentialRecord{
			DeviceUID:     uid,
			ConnectorName: long,
			Username:      long,
			PlainSecret:   secret,
		}
	}
	// 同一 (连接器, 用户, 密码) 的三台设备去重为一条；密码不同则是另一条
	records := []connector.DeviceCredentialRecord{
		record("NJ-PE-01", "SharedPass#2026"),
		record("NJ-PE-02", "SharedPass#2026"),
		record("NJ-PE-03", "SharedPass#2026"),
		record("NJ-PE-04", "RotatedPass#2027"),
	}

	creds := runCredentialSync(t, records)
	if len(creds) != 2 {
		t.Fatalf("expected 2 deduplicated synced credentials, got %d", len(creds))
	}
	for _, c := range creds {
		if n := utf8.RuneCountInString(c.CredName); n > syncedCredNameMaxRunes {
			t.Errorf("synced cred_name has %d chars, must fit VARCHAR(64): %q", n, c.CredName)
		}
		if !strings.HasPrefix(c.CredName, "sync:") {
			t.Errorf("synced cred_name must start with sync:, got %q", c.CredName)
		}
	}
}

func TestFullSync_CredentialSync_WhitespaceOnlyPasswordIsSynced(t *testing.T) {
	records := []connector.DeviceCredentialRecord{{
		DeviceUID:     "NJ-PE-01",
		ConnectorName: "ctrl-prod",
		Username:      "netops",
		PlainSecret:   "   ",
	}}

	creds := runCredentialSync(t, records)
	if len(creds) != 1 {
		t.Fatalf("whitespace-only password is a valid password and must be synced, got %d credentials", len(creds))
	}
	if strings.TrimSpace(creds[0].CredName) == "" {
		t.Error("cred_name must not be empty")
	}
}
