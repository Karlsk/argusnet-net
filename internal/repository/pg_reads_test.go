package repository

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/user"
)

func TestPGUserLookupAndMutations(t *testing.T) {
	c := t.Context()
	now := time.Now()
	row := resultRow("users", int64(5), "ops", "Ops", "email", "avatar", "viewer", "oauth2", "sub", "fixture", now, now, now)
	p := scriptedPool(t, row, row, row, row, resultRow("count(*)", 1), row, command("update users"), command("update users"), command("delete from users"), command("username ="), command("oauth_sub ="), command("id ="))
	r := NewPGUserRepository(p)
	u, err := r.UpsertUser(c, &user.User{Username: "ops", Role: user.RoleViewer})
	require.NoError(t, err)
	require.Equal(t, int64(5), u.ID)
	for _, read := range []func() (*user.User, error){
		func() (*user.User, error) { return r.GetByUsername(c, "ops") }, func() (*user.User, error) { return r.GetByOAuthSub(c, "sub") }, func() (*user.User, error) { return r.GetByID(c, 5) },
	} {
		v, err := read()
		require.NoError(t, err)
		require.Equal(t, u.ID, v.ID)
		require.Equal(t, user.RoleViewer, v.Role)
	}
	list, n, err := r.ListUsers(c, 5, 0)
	require.NoError(t, err)
	require.Len(t, list, n)
	require.Equal(t, 1, n)
	require.NoError(t, r.UpdateRole(c, 5, user.RoleAdmin))
	require.NoError(t, r.UpdatePassword(c, 5, "new"))
	require.NoError(t, r.DeleteUser(c, 5))
	_, err = r.GetByUsername(c, "ops")
	require.ErrorIs(t, err, ErrUserNotFound)
	_, err = r.GetByOAuthSub(c, "sub")
	require.ErrorIs(t, err, ErrUserNotFound)
	_, err = r.GetByID(c, 5)
	require.ErrorIs(t, err, ErrUserNotFound)
}
func TestPGProviderLifecycle(t *testing.T) {
	c := t.Context()
	now := time.Now()
	row := resultRow("from data_providers", "p", "source", "influxdb", "metrics", true, []byte("{}"), "HEALTHY", now, "", "", now, now)
	p := scriptedPool(t, command("insert into data_providers"), row, row, command("update data_providers"), command("update data_providers"), command("delete from data_providers"), command("from data_providers"))
	r := NewPGProviderRepository(p)
	require.NoError(t, r.Create(c, &provider.DataProvider{ID: "p", Name: "source"}))
	all, err := r.List(c)
	require.NoError(t, err)
	require.Len(t, all, 1)
	v, err := r.GetByID(c, "p")
	require.NoError(t, err)
	require.Equal(t, all[0], *v)
	v.Name = "next"
	require.NoError(t, r.Update(c, v))
	require.NoError(t, r.UpdateStatus(c, "p", "HEALTHY", &now, ""))
	require.NoError(t, r.Delete(c, "p"))
	_, err = r.GetByID(c, "p")
	require.ErrorIs(t, err, ErrProviderNotFound)
}
func TestPGDeviceConfigHistory(t *testing.T) {
	c := t.Context()
	now := time.Now()
	history := resultRow("from device_config_history", 1, "device:PE", "PE", "snap", "sync", "hash", now)
	p := scriptedPool(t, command("begin"), command("insert into device_config_blobs"), resultRow("insert into device_config_history", 1), command("commit"),
		resultRow("from device_config_blobs", "hash", "test", 4, 1, now),
		resultRow("from device_config_history", "device:PE", "PE", "snap", "sync", "hash", "test", 4, 1, now),
		history, history, history, command("from device_config_blobs"), command("from device_config_history"))
	r := NewPGDeviceConfigRepository(p)
	require.Error(t, r.SaveConfig(c, nil, nil))
	h := &DeviceConfigHistory{DeviceURI: "device:PE", ConfigHash: "hash"}
	require.NoError(t, r.SaveConfig(c, &DeviceConfigBlob{ConfigHash: "hash", Content: "test"}, h))
	require.EqualValues(t, 1, h.ID)
	b, err := r.GetConfigByHash(c, "hash")
	require.NoError(t, err)
	require.Equal(t, "test", b.Content)
	v, err := r.GetLatestConfig(c, h.DeviceURI)
	require.NoError(t, err)
	require.Equal(t, b.Content, v.Content)
	items, err := r.ListConfigHistory(c, h.DeviceURI, 0)
	require.NoError(t, err)
	require.Len(t, items, 1)
	for _, snap := range []string{"default", "snap"} {
		rows, err := r.ListSnapshotConfigs(c, snap)
		require.NoError(t, err)
		require.Equal(t, items, rows)
	}
	_, err = r.GetConfigByHash(c, "missing")
	require.ErrorIs(t, err, ErrDeviceConfigNotFound)
	_, err = r.GetLatestConfig(c, "missing")
	require.ErrorIs(t, err, ErrDeviceConfigNotFound)
}
func TestPGSettingsAndLayout(t *testing.T) {
	c := t.Context()
	row := resultRow("from system_configs", "key", []byte("{}"), time.Now())
	p := scriptedPool(t, command("from system_configs"), command("insert into system_configs"), row, row, command("from topology_layouts"), command("insert into topology_layouts"), resultRow("from topology_layouts", []byte(`{"a":{"x":1}}`)), resultRow("from topology_layouts", []byte("null")), resultRow("from topology_layouts", []byte("[]")))
	r := NewPGConfigRepository(p)
	_, err := r.Get(c, "key")
	require.ErrorIs(t, err, ErrConfigNotFound)
	require.NoError(t, r.Set(c, "key", []byte("{}")))
	rec, err := r.Get(c, "key")
	require.NoError(t, err)
	require.Equal(t, "key", rec.Key)
	list, err := r.List(c)
	require.NoError(t, err)
	require.Equal(t, []ConfigRecord{*rec}, list)
	layout := NewPGTopologyLayoutRepository(p)
	data, err := layout.GetLayout(c, "")
	require.NoError(t, err)
	require.NotNil(t, data)
	require.NoError(t, layout.SaveLayout(c, "", nil))
	data, err = layout.GetLayout(c, "view")
	require.NoError(t, err)
	require.Contains(t, data, "a")
	data, err = layout.GetLayout(c, "view")
	require.NoError(t, err)
	require.NotNil(t, data)
	_, err = layout.GetLayout(c, "invalid")
	require.Error(t, err)
}
func TestPGAuditAndSyncFilters(t *testing.T) {
	c := t.Context()
	now := time.Now()
	audit := resultRow("from audit_logs", 1, now, "create", "snap", "ops", "ok", "")
	syncRow := resultRow("from sync_logs", 1, "full", "success", 1, 1, 0, []byte("[]"), "", now, now, 1)
	p := scriptedPool(t, audit, audit, syncRow, syncRow, syncRow, syncRow)
	r := NewPGAuditLogRepository(p)
	list, err := r.List(c, 5)
	require.NoError(t, err)
	require.Len(t, list, 1)
	filtered, err := r.Query(c, AuditFilter{Action: "create", Snapshot: "snap", Since: now.Add(-time.Hour), Until: now})
	require.NoError(t, err)
	require.Equal(t, list, filtered)
	logs := NewPGSyncLogRepository(p)
	for _, limit := range []int{0, 10} {
		all, err := logs.List(c, limit)
		require.NoError(t, err)
		require.Len(t, all, 1)
		full, err := logs.ListByType(c, "full", limit)
		require.NoError(t, err)
		require.Equal(t, all, full)
	}
}

// A closed pool must not be reported as a missing device or an empty result.
func TestClosedPoolReadErrors(t *testing.T) {
	p := scriptedPool(t)
	p.Close()
	c := t.Context()
	d := NewPGDeviceConfigRepository(p)
	_, err := d.GetLatestConfig(c, "device:x")
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrDeviceConfigNotFound)
	_, err = d.ListConfigHistory(c, "device:x", 1)
	require.Error(t, err)
	_, err = NewPGAlertRepository(p).GetIncident(c, "incident")
	require.Error(t, err)
	_, _, err = NewPGRCARepository(p).GetLatestCompletedReport(c, "incident")
	require.Error(t, err)
	_, err = NewPGUserRepository(p).GetByUsername(c, "ops")
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrUserNotFound)
	_, err = NewPGConfigRepository(p).Get(c, "system.all")
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrConfigNotFound)
}
