package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---------------------------------------------------------------------------
// MemBastionRepository 测试
// ---------------------------------------------------------------------------

func TestMemBastionRepository_CredentialLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := NewMemBastionRepository()

	// 1. Create
	cred := &SSHCredential{
		CredName:        "huawei-ro",
		SSHPort:         22,
		Username:        "netops",
		AuthType:        "PASSWORD",
		EncryptedSecret: "enc-secret-v1",
		PrivilegeLevel:  "READ_ONLY",
		CreatedBy:       "alice",
	}
	if err := repo.CreateCredential(ctx, cred); err != nil {
		t.Fatalf("CreateCredential() error = %v", err)
	}
	if cred.ID <= 0 || !cred.HasSecret || cred.CreatedAt.IsZero() {
		t.Fatalf("unexpected created cred: %+v", cred)
	}

	// 2. Duplicate name rejected
	dup := &SSHCredential{
		CredName:        "huawei-ro",
		SSHPort:         22,
		Username:        "netops",
		AuthType:        "PASSWORD",
		EncryptedSecret: "enc-dup",
		PrivilegeLevel:  "READ_ONLY",
	}
	if err := repo.CreateCredential(ctx, dup); !errors.Is(err, ErrBastionCredentialDuplicate) {
		t.Fatalf("CreateCredential(dup) error = %v, want ErrBastionCredentialDuplicate", err)
	}

	// 3. Get & List (verify json:"-" omits EncryptedSecret)
	got, err := repo.GetCredential(ctx, cred.ID)
	if err != nil {
		t.Fatalf("GetCredential() error = %v", err)
	}
	if got.EncryptedSecret != "enc-secret-v1" || !got.HasSecret {
		t.Errorf("GetCredential() secret/has_secret mismatch: %+v", got)
	}
	rawJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(rawJSON), "enc-secret-v1") || strings.Contains(string(rawJSON), "encrypted_secret") {
		t.Errorf("serialized credential leaked secret: %s", rawJSON)
	}
	if !strings.Contains(string(rawJSON), `"has_secret":true`) {
		t.Errorf("serialized credential missing has_secret:true: %s", rawJSON)
	}

	list, err := repo.ListCredentials(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListCredentials() = (%d, %v), want (1, nil)", len(list), err)
	}

	// 4. Update with empty EncryptedSecret MUST preserve original ciphertext
	upd := &SSHCredential{
		ID:              cred.ID,
		CredName:        "huawei-ro-updated",
		SSHPort:         2222,
		Username:        "netops2",
		AuthType:        "PASSWORD",
		EncryptedSecret: "", // 空密钥 -> 保留原密文
		PrivilegeLevel:  "READ_WRITE",
	}
	if err := repo.UpdateCredential(ctx, upd); err != nil {
		t.Fatalf("UpdateCredential(empty secret) error = %v", err)
	}
	afterEmptyUpd, err := repo.GetCredential(ctx, cred.ID)
	if err != nil {
		t.Fatalf("GetCredential() after empty update error = %v", err)
	}
	if afterEmptyUpd.EncryptedSecret != "enc-secret-v1" {
		t.Errorf("empty secret update overwrote ciphertext: got %q, want enc-secret-v1", afterEmptyUpd.EncryptedSecret)
	}
	if afterEmptyUpd.SSHPort != 2222 || afterEmptyUpd.CredName != "huawei-ro-updated" || afterEmptyUpd.PrivilegeLevel != "READ_WRITE" {
		t.Errorf("updated metadata mismatch: %+v", afterEmptyUpd)
	}

	// 5. Update with new EncryptedSecret overwrites ciphertext
	upd.EncryptedSecret = "enc-secret-v2"
	if err := repo.UpdateCredential(ctx, upd); err != nil {
		t.Fatalf("UpdateCredential(new secret) error = %v", err)
	}
	afterNewUpd, err := repo.GetCredential(ctx, cred.ID)
	if err != nil {
		t.Fatalf("GetCredential() after new secret error = %v", err)
	}
	if afterNewUpd.EncryptedSecret != "enc-secret-v2" {
		t.Errorf("new secret not stored: got %q, want enc-secret-v2", afterNewUpd.EncryptedSecret)
	}

	// 6. Update / Get / Delete non-existent returns ErrBastionCredentialNotFound
	if _, err := repo.GetCredential(ctx, 9999); !errors.Is(err, ErrBastionCredentialNotFound) {
		t.Errorf("GetCredential(9999) error = %v, want ErrBastionCredentialNotFound", err)
	}
	if err := repo.UpdateCredential(ctx, &SSHCredential{ID: 9999, CredName: "x"}); !errors.Is(err, ErrBastionCredentialNotFound) {
		t.Errorf("UpdateCredential(9999) error = %v, want ErrBastionCredentialNotFound", err)
	}
	if err := repo.DeleteCredential(ctx, 9999, false); !errors.Is(err, ErrBastionCredentialNotFound) {
		t.Errorf("DeleteCredential(9999) error = %v, want ErrBastionCredentialNotFound", err)
	}
}

func TestMemBastionRepository_DeviceExtAttrAndDeleteProtection(t *testing.T) {
	ctx := context.Background()
	repo := NewMemBastionRepository()

	cred := &SSHCredential{
		CredName:        "core-ro",
		SSHPort:         22,
		Username:        "ro",
		AuthType:        "PASSWORD",
		EncryptedSecret: "enc-1",
		PrivilegeLevel:  "READ_ONLY",
	}
	if err := repo.CreateCredential(ctx, cred); err != nil {
		t.Fatalf("CreateCredential() error = %v", err)
	}

	credID := cred.ID
	// 带 device: 前缀写入，应自动剥离前缀并归一化 CustomTags 为 {}
	attr := &DeviceExtAttr{
		DeviceUID:       "  device:NJ-SCT-R01  ",
		SSHCredentialID: &credID,
		MgmtIPOverride:  "10.10.1.1",
		SiteLocation:    "Nanjing-DC1-A03",
		OwnerTeam:       "backbone-ops",
		CustomTags:      nil,
		UpdatedBy:       "bob",
	}
	if err := repo.UpsertDeviceExtAttr(ctx, attr); err != nil {
		t.Fatalf("UpsertDeviceExtAttr() error = %v", err)
	}
	if attr.DeviceUID != "NJ-SCT-R01" {
		t.Errorf("normalized DeviceUID = %q, want NJ-SCT-R01", attr.DeviceUID)
	}
	if attr.CustomTags == nil {
		t.Fatal("CustomTags must default to non-nil empty map")
	}

	// 不带前缀或带前缀查询均命中同一条记录
	got1, err := repo.GetDeviceExtAttr(ctx, "NJ-SCT-R01")
	if err != nil {
		t.Fatalf("GetDeviceExtAttr(plain) error = %v", err)
	}
	got2, err := repo.GetDeviceExtAttr(ctx, "device:NJ-SCT-R01")
	if err != nil {
		t.Fatalf("GetDeviceExtAttr(prefixed) error = %v", err)
	}
	if got1.SiteLocation != "Nanjing-DC1-A03" || got2.OwnerTeam != "backbone-ops" || got1.CustomTags == nil {
		t.Errorf("unexpected ext attr: got1=%+v got2=%+v", got1, got2)
	}
	// JSON 序列化 CustomTags 必须为 {} 而非 null
	rawJSON, _ := json.Marshal(got1)
	if !strings.Contains(string(rawJSON), `"custom_tags":{}`) {
		t.Errorf("CustomTags must serialize as {}, got: %s", rawJSON)
	}

	// 批量查询
	batch, err := repo.BatchGetDeviceExtAttrs(ctx, []string{"device:NJ-SCT-R01", "NJ-SCT-R01", "missing"})
	if err != nil {
		t.Fatalf("BatchGetDeviceExtAttrs() error = %v", err)
	}
	if len(batch) != 1 || batch["NJ-SCT-R01"] == nil {
		t.Errorf("unexpected batch result: %+v", batch)
	}

	// 凭据被绑定时 force=false 应拦截返回 ErrBastionCredentialInUse
	if err := repo.DeleteCredential(ctx, cred.ID, false); !errors.Is(err, ErrBastionCredentialInUse) {
		t.Fatalf("DeleteCredential(force=false) error = %v, want ErrBastionCredentialInUse", err)
	}

	// force=true 删除成功并模拟 ON DELETE SET NULL 置空关联设备外键
	if err := repo.DeleteCredential(ctx, cred.ID, true); err != nil {
		t.Fatalf("DeleteCredential(force=true) error = %v", err)
	}
	afterDel, err := repo.GetDeviceExtAttr(ctx, "NJ-SCT-R01")
	if err != nil {
		t.Fatalf("GetDeviceExtAttr() after force delete error = %v", err)
	}
	if afterDel.SSHCredentialID != nil {
		t.Errorf("SSHCredentialID should be nil after force delete, got %v", *afterDel.SSHCredentialID)
	}
}

func TestMemBastionRepository_ConcurrentSafe(t *testing.T) {
	ctx := context.Background()
	repo := NewMemBastionRepository()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			uid := "device:DEV-RACE"
			_ = repo.UpsertDeviceExtAttr(ctx, &DeviceExtAttr{
				DeviceUID:  uid,
				OwnerTeam:  "team",
				CustomTags: map[string]any{"worker": id},
			})
			_, _ = repo.GetDeviceExtAttr(ctx, uid)
			_, _ = repo.BatchGetDeviceExtAttrs(ctx, []string{uid})
		}(i)
	}
	wg.Wait()
}

// ---------------------------------------------------------------------------
// PGBastionRepository Mock 单元测试（覆盖 SQL 参数化、空密文保留与行扫描）
// ---------------------------------------------------------------------------

type bastionMockRow struct {
	vals []any
	err  error
}

func (r *bastionMockRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.vals) {
		return errors.New("bastionMockRow: column count mismatch")
	}
	for i, v := range r.vals {
		switch d := dest[i].(type) {
		case *int64:
			*d = v.(int64)
		case **int64:
			if v == nil {
				*d = nil
			} else {
				n := v.(int64)
				*d = &n
			}
		case *int:
			*d = v.(int)
		case *string:
			*d = v.(string)
		case *bool:
			*d = v.(bool)
		case *time.Time:
			*d = v.(time.Time)
		case *[]byte:
			if v == nil {
				*d = nil
			} else {
				*d = v.([]byte)
			}
		}
	}
	return nil
}

type bastionMockRows struct {
	data [][]any
	idx  int
	err  error
}

func (r *bastionMockRows) Close()                                       {}
func (r *bastionMockRows) Err() error                                   { return r.err }
func (r *bastionMockRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *bastionMockRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *bastionMockRows) Conn() *pgx.Conn                              { return nil }
func (r *bastionMockRows) RawValues() [][]byte                          { return nil }
func (r *bastionMockRows) Values() ([]any, error)                       { return nil, nil }
func (r *bastionMockRows) Next() bool {
	r.idx++
	return r.idx <= len(r.data)
}
func (r *bastionMockRows) Scan(dest ...any) error {
	row := &bastionMockRow{vals: r.data[r.idx-1]}
	return row.Scan(dest...)
}

type bastionMockPG struct {
	queryRowFn func(sql string, args ...any) pgx.Row
	queryFn    func(sql string, args ...any) (pgx.Rows, error)
	execFn     func(sql string, args ...any) (pgconn.CommandTag, error)
}

func (m *bastionMockPG) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	return m.queryRowFn(sql, args...)
}
func (m *bastionMockPG) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	return m.queryFn(sql, args...)
}
func (m *bastionMockPG) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return m.execFn(sql, args...)
}

func TestPGBastionRepository_SQLPaths(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	t.Run("CreateCredential_and_Duplicate", func(t *testing.T) {
		var capturedSQL string
		pg := &bastionMockPG{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				capturedSQL = sql
				return &bastionMockRow{vals: []any{int64(7), now, now}}
			},
		}
		repo := &pgBastionRepo{db: pg}
		c := &SSHCredential{CredName: "c1", SSHPort: 22, Username: "u1", AuthType: "PASSWORD", EncryptedSecret: "enc", PrivilegeLevel: "READ_ONLY"}
		if err := repo.CreateCredential(ctx, c); err != nil {
			t.Fatalf("CreateCredential() error = %v", err)
		}
		if c.ID != 7 || !c.HasSecret || !strings.Contains(capturedSQL, "INSERT INTO ssh_credentials") {
			t.Errorf("unexpected create result: id=%d hasSecret=%v sql=%s", c.ID, c.HasSecret, capturedSQL)
		}

		pg.queryRowFn = func(_ string, _ ...any) pgx.Row {
			return &bastionMockRow{err: &pgconn.PgError{Code: "23505"}}
		}
		if err := repo.CreateCredential(ctx, c); !errors.Is(err, ErrBastionCredentialDuplicate) {
			t.Errorf("expected ErrBastionCredentialDuplicate, got: %v", err)
		}
	})

	t.Run("UpdateCredential_EmptySecretSkipsColumn", func(t *testing.T) {
		var capturedSQL string
		pg := &bastionMockPG{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				capturedSQL = sql
				return &bastionMockRow{vals: []any{"alice", now, now, true}}
			},
		}
		repo := &pgBastionRepo{db: pg}
		c := &SSHCredential{ID: 7, CredName: "c1", SSHPort: 22, Username: "u1", AuthType: "PASSWORD", EncryptedSecret: "", PrivilegeLevel: "READ_ONLY"}
		if err := repo.UpdateCredential(ctx, c); err != nil {
			t.Fatalf("UpdateCredential(empty) error = %v", err)
		}
		if strings.Contains(capturedSQL, "encrypted_secret =") {
			t.Errorf("empty secret SQL must not update encrypted_secret column: %s", capturedSQL)
		}
		if !c.HasSecret {
			t.Errorf("expected HasSecret=true preserved")
		}

		// 非空 secret 应更新 encrypted_secret
		pg.queryRowFn = func(sql string, _ ...any) pgx.Row {
			capturedSQL = sql
			return &bastionMockRow{vals: []any{"alice", now, now}}
		}
		c.EncryptedSecret = "new-enc"
		if err := repo.UpdateCredential(ctx, c); err != nil {
			t.Fatalf("UpdateCredential(non-empty) error = %v", err)
		}
		if !strings.Contains(capturedSQL, "encrypted_secret =") {
			t.Errorf("non-empty secret SQL must update encrypted_secret column: %s", capturedSQL)
		}
	})

	t.Run("DeleteCredential_ProtectionAndForce", func(t *testing.T) {
		pg := &bastionMockPG{
			queryRowFn: func(_ string, _ ...any) pgx.Row {
				return &bastionMockRow{vals: []any{int64(2)}}
			},
		}
		repo := &pgBastionRepo{db: pg}
		if err := repo.DeleteCredential(ctx, 7, false); !errors.Is(err, ErrBastionCredentialInUse) {
			t.Fatalf("expected ErrBastionCredentialInUse, got: %v", err)
		}

		pg.execFn = func(_ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("DELETE 1"), nil
		}
		if err := repo.DeleteCredential(ctx, 7, true); err != nil {
			t.Fatalf("DeleteCredential(force=true) error = %v", err)
		}

		pg.execFn = func(_ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("DELETE 0"), nil
		}
		if err := repo.DeleteCredential(ctx, 99, true); !errors.Is(err, ErrBastionCredentialNotFound) {
			t.Fatalf("expected ErrBastionCredentialNotFound, got: %v", err)
		}
	})

	t.Run("GetAndListCredentials", func(t *testing.T) {
		pg := &bastionMockPG{
			queryRowFn: func(_ string, _ ...any) pgx.Row {
				return &bastionMockRow{vals: []any{int64(1), "c1", 22, "u1", "PASSWORD", "enc", "READ_ONLY", "alice", now, now}}
			},
			queryFn: func(_ string, _ ...any) (pgx.Rows, error) {
				return &bastionMockRows{data: [][]any{
					{int64(1), "c1", 22, "u1", "PASSWORD", "enc", "READ_ONLY", "alice", now, now},
				}}, nil
			},
		}
		repo := &pgBastionRepo{db: pg}
		c, err := repo.GetCredential(ctx, 1)
		if err != nil || c.ID != 1 || !c.HasSecret {
			t.Fatalf("GetCredential() = (%+v, %v)", c, err)
		}
		list, err := repo.ListCredentials(ctx)
		if err != nil || len(list) != 1 || !list[0].HasSecret {
			t.Fatalf("ListCredentials() = (%+v, %v)", list, err)
		}
	})

	t.Run("DeviceExtAttr_UpsertGetBatch", func(t *testing.T) {
		var upsertSQL string
		pg := &bastionMockPG{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "INSERT INTO device_ext_attrs") {
					upsertSQL = sql
					return &bastionMockRow{vals: []any{now, now}}
				}
				return &bastionMockRow{vals: []any{"R1", int64(5), "10.0.0.1", "DC1", "ops", []byte(`{"tier":"core"}`), "alice", now, now}}
			},
			queryFn: func(_ string, _ ...any) (pgx.Rows, error) {
				return &bastionMockRows{data: [][]any{
					{"R1", nil, "", "DC1", "ops", []byte(`{}`), "alice", now, now},
				}}, nil
			},
		}
		repo := &pgBastionRepo{db: pg}
		attr := &DeviceExtAttr{DeviceUID: "device:R1", SiteLocation: "DC1"}
		if err := repo.UpsertDeviceExtAttr(ctx, attr); err != nil {
			t.Fatalf("UpsertDeviceExtAttr() error = %v", err)
		}
		if !strings.Contains(upsertSQL, "ON CONFLICT (device_uid) DO UPDATE") || attr.DeviceUID != "R1" {
			t.Errorf("unexpected upsert: uid=%q sql=%s", attr.DeviceUID, upsertSQL)
		}
		got, err := repo.GetDeviceExtAttr(ctx, "device:R1")
		if err != nil || got.SSHCredentialID == nil || *got.SSHCredentialID != 5 || got.CustomTags["tier"] != "core" {
			t.Fatalf("GetDeviceExtAttr() = (%+v, %v)", got, err)
		}
		batch, err := repo.BatchGetDeviceExtAttrs(ctx, []string{"device:R1"})
		if err != nil || len(batch) != 1 || batch["R1"].CustomTags == nil {
			t.Fatalf("BatchGetDeviceExtAttrs() = (%+v, %v)", batch, err)
		}
	})

	t.Run("ErrorAndEdgePaths", func(t *testing.T) {
		if r := NewPGBastionRepository(nil); r == nil {
			t.Fatal("NewPGBastionRepository(nil) returned nil")
		}
		dbErr := errors.New("db err")
		pg := &bastionMockPG{
			queryRowFn: func(_ string, _ ...any) pgx.Row { return &bastionMockRow{err: pgx.ErrNoRows} },
			queryFn:    func(_ string, _ ...any) (pgx.Rows, error) { return nil, dbErr },
			execFn:     func(_ string, _ ...any) (pgconn.CommandTag, error) { return pgconn.CommandTag{}, dbErr },
		}
		repo := &pgBastionRepo{db: pg}
		if _, err := repo.GetCredential(ctx, 1); !errors.Is(err, ErrBastionCredentialNotFound) {
			t.Errorf("GetCredential(no rows) = %v", err)
		}
		if err := repo.UpdateCredential(ctx, &SSHCredential{ID: 1}); !errors.Is(err, ErrBastionCredentialNotFound) {
			t.Errorf("UpdateCredential(no rows) = %v", err)
		}
		if _, err := repo.GetDeviceExtAttr(ctx, "R1"); !errors.Is(err, ErrDeviceExtAttrNotFound) {
			t.Errorf("GetDeviceExtAttr(no rows) = %v", err)
		}
		if _, err := repo.GetDeviceExtAttr(ctx, ""); !errors.Is(err, ErrDeviceExtAttrNotFound) {
			t.Errorf("GetDeviceExtAttr(empty) = %v", err)
		}
		if _, err := repo.ListCredentials(ctx); !errors.Is(err, dbErr) {
			t.Errorf("ListCredentials(err) = %v", err)
		}
		if _, err := repo.BatchGetDeviceExtAttrs(ctx, nil); err != nil {
			t.Errorf("BatchGetDeviceExtAttrs(empty) = %v", err)
		}
		if _, err := repo.BatchGetDeviceExtAttrs(ctx, []string{"R1"}); !errors.Is(err, dbErr) {
			t.Errorf("BatchGetDeviceExtAttrs(err) = %v", err)
		}
		if err := repo.DeleteCredential(ctx, 1, true); !errors.Is(err, dbErr) {
			t.Errorf("DeleteCredential(exec err) = %v", err)
		}
		if err := repo.UpsertDeviceExtAttr(ctx, &DeviceExtAttr{DeviceUID: ""}); err == nil {
			t.Errorf("UpsertDeviceExtAttr(empty uid) should fail")
		}
	})
}
