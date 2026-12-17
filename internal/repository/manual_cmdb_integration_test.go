//go:build integration

package repository_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestManualCMDBMigration(t *testing.T) {
	ctx := t.Context()
	url, closePG := setupPostgresContainer(t)
	defer closePG()
	db, e := sql.Open("pgx", url)
	require.NoError(t, e)
	defer db.Close()
	driver, e := postgres.WithInstance(db, &postgres.Config{})
	require.NoError(t, e)
	src, e := iofs.New(os.DirFS("migrations"), ".")
	require.NoError(t, e)
	m, e := migrate.NewWithInstance("iofs", src, "postgres", driver)
	require.NoError(t, e)
	defer m.Close()
	for _, v := range []uint{23, 24, 23, 24} {
		require.NoError(t, m.Migrate(v))
		var n int
		require.NoError(t, db.QueryRow("SELECT count(*) FROM pg_indexes WHERE tablename='manual_cmdb_devices'").Scan(&n))
		if v == 24 {
			require.Equal(t, 5, n)
		} else {
			require.Zero(t, n)
		}
	}
	pool, e := pgxpool.New(ctx, url)
	require.NoError(t, e)
	defer pool.Close()
	r := repository.NewPGManualCMDBRepository(pool)
	d := repository.ManualCMDBDevice{SerialNumber: "SN", Hostname: "ce", ManagementIP: "192.0.2.1", CreatedBy: "ops"}
	require.NoError(t, r.Upsert(ctx, &d))
	d.CreatedBy = "other"
	i, u, e := r.BatchUpsert(ctx, []repository.ManualCMDBDevice{d, {SerialNumber: "X", Hostname: "x", ManagementIP: "192.0.2.2"}})
	require.NoError(t, e)
	require.Equal(t, 1, i)
	require.Equal(t, 1, u)
	got, e := r.GetByURI(ctx, "device:SN")
	require.NoError(t, e)
	require.Equal(t, "ops", got.CreatedBy)
	require.NotNil(t, got.LockedFields)
	bad := d
	bad.SerialNumber = "Y"
	bad.DeviceURI = ""
	bad.Hostname = string(make([]byte, 140))
	d.Hostname = "rollback"
	_, _, e = r.BatchUpsert(ctx, []repository.ManualCMDBDevice{d, bad})
	require.Error(t, e)
	rows, n, e := r.List(ctx, repository.ManualCMDBFilter{Limit: 1})
	require.NoError(t, e)
	require.Equal(t, 2, n)
	require.Equal(t, "ce", rows[0].Hostname)
	b := repository.NewPGBastionRepository(pool)
	cred := &repository.SSHCredential{CredName: "test", Username: "unit", SSHPort: 22, AuthType: "PASSWORD", EncryptedSecret: "fixture", PrivilegeLevel: "READ_ONLY", CreatedBy: "ops"}
	require.NoError(t, b.CreateCredential(ctx, cred))
	d.Ext = &repository.DeviceExtAttr{SSHCredentialID: &cred.ID, UpdatedBy: "ops", MgmtIPOverride: "192.0.2.2", OwnerTeam: "noc"}
	require.NoError(t, r.Upsert(ctx, &d))
	d.Ext = &repository.DeviceExtAttr{SSHCredentialID: &cred.ID, UpdatedBy: "ops"}
	require.NoError(t, r.Upsert(ctx, &d))
	bound, e := b.BindSyncedDeviceCredential(ctx, "SN", cred.ID)
	require.NoError(t, e)
	require.False(t, bound)
	require.NoError(t, r.Delete(ctx, "device:SN"))
	ext, e := b.GetDeviceExtAttr(ctx, "SN")
	require.NoError(t, e)
	require.Equal(t, "noc", ext.OwnerTeam)
	require.NoError(t, r.Upsert(ctx, &d))
	purge := repository.NewPGManualCMDBRepository(pool, true)
	require.NoError(t, purge.Delete(ctx, "device:SN"))
	d.Ext = nil
	require.NoError(t, r.Upsert(ctx, &d))
	_, e = b.GetDeviceExtAttr(ctx, "SN")
	require.ErrorIs(t, e, repository.ErrDeviceExtAttrNotFound)
	_, e = b.GetCredential(ctx, cred.ID)
	require.NoError(t, e)
}
