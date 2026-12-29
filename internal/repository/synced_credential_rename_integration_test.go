//go:build integration

package repository_test

import (
	"database/sql"
	"os"
	"strconv"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// credNameRow 是 ssh_credentials 中参与改名迁移的一行。
type credNameRow struct {
	id        int64
	credName  string
	createdBy string
}

// insertCredential 直插一行凭据（密文为占位串，迁移只关心 cred_name 与 created_by）。
func insertCredential(t *testing.T, db *sql.DB, credName, createdBy string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(
		`INSERT INTO ssh_credentials (cred_name, username, encrypted_secret, created_by)
		 VALUES ($1, 'u', 'cipher', $2) RETURNING id`, credName, createdBy).Scan(&id))
	return id
}

// listCredentialNames 返回全部凭据的 (id, cred_name, created_by)，按 id 升序。
func listCredentialNames(t *testing.T, db *sql.DB) []credNameRow {
	t.Helper()
	rows, err := db.Query(`SELECT id, cred_name, created_by FROM ssh_credentials ORDER BY id`)
	require.NoError(t, err)
	defer rows.Close()
	var res []credNameRow
	for rows.Next() {
		var r credNameRow
		require.NoError(t, rows.Scan(&r.id, &r.credName, &r.createdBy))
		res = append(res, r)
	}
	require.NoError(t, rows.Err())
	return res
}

// TestRenameLegacySyncedCredentialsMigration 覆盖 04b 凭据改名：000026 只把 controller_sync
// 且以 sync: 开头的旧凭据改名为 sync-legacy:<id>，人工凭据与其它来源不受影响，设备绑定保持不变；
// 回退脚本是文档化 no-op，再次升级幂等。
func TestRenameLegacySyncedCredentialsMigration(t *testing.T) {
	url, closePG := setupPostgresContainer(t)
	defer closePG()

	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	defer db.Close()
	driver, err := postgres.WithInstance(db, &postgres.Config{})
	require.NoError(t, err)
	src, err := iofs.New(os.DirFS("migrations"), ".")
	require.NoError(t, err)
	m, err := migrate.NewWithInstance("iofs", src, "postgres", driver)
	require.NoError(t, err)
	defer m.Close()

	// 每一步都按显式版本号走：之后再加迁移，“升级一步”也不会指到别的迁移上。
	const (
		versionBeforeRename = 25
		versionRename       = versionBeforeRename + 1
	)

	// 1. 迁移到 000025（000026 之前），构造旧版本会写入的凭据行
	require.NoError(t, m.Migrate(versionBeforeRename))
	legacyID := insertCredential(t, db, "sync:ctrl-prod:netops:0123456789ab", "controller_sync")
	longID := insertCredential(t, db, "sync:conn-with-a-very-long-name:netops-user:0123456789ab", "controller_sync")
	manualID := insertCredential(t, db, "sync-looking-manual", "ops-alice")
	manualSyncPrefixID := insertCredential(t, db, "sync:bound-by-hand", "ops-alice")
	otherSyncID := insertCredential(t, db, "controller-auto", "controller_sync")
	// 自动同步写入、但不带 sync: 前缀的名称（前缀判断必须带上冒号）
	syncNoColonID := insertCredential(t, db, "synced-without-colon", "controller_sync")
	// 一台设备绑定到旧同步凭据（自动绑定）
	_, err = db.Exec(`INSERT INTO device_ext_attrs (device_uid, ssh_credential_id, updated_by)
	 VALUES ('NJ-PE-01', $1, 'controller_sync')`, legacyID)
	require.NoError(t, err)

	// 2. 升级到 000026：仅 controller_sync 且 sync: 前缀的行被改名
	require.NoError(t, m.Migrate(versionRename))
	want := []credNameRow{
		{id: legacyID, credName: "sync-legacy:" + strconv.FormatInt(legacyID, 10), createdBy: "controller_sync"},
		{id: longID, credName: "sync-legacy:" + strconv.FormatInt(longID, 10), createdBy: "controller_sync"},
		{id: manualID, credName: "sync-looking-manual", createdBy: "ops-alice"},
		{id: manualSyncPrefixID, credName: "sync:bound-by-hand", createdBy: "ops-alice"},
		{id: otherSyncID, credName: "controller-auto", createdBy: "controller_sync"},
		{id: syncNoColonID, credName: "synced-without-colon", createdBy: "controller_sync"},
	}
	assert.Equal(t, want, listCredentialNames(t, db))

	// 3. 设备绑定不受影响：改名不触碰 device_ext_attrs.ssh_credential_id
	var boundID int64
	require.NoError(t, db.QueryRow(
		`SELECT ssh_credential_id FROM device_ext_attrs WHERE device_uid = 'NJ-PE-01'`).Scan(&boundID))
	assert.Equal(t, legacyID, boundID)

	// 4. 回退：文档化 no-op，名称保持 sync-legacy:<id>
	require.NoError(t, m.Migrate(versionBeforeRename))
	assert.Equal(t, want, listCredentialNames(t, db))

	// 5. 再次升级：幂等，已是 sync-legacy 的行不再匹配 sync:%
	require.NoError(t, m.Migrate(versionRename))
	assert.Equal(t, want, listCredentialNames(t, db))
}
