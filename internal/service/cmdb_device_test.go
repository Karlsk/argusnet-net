package service

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

type ledgerStub struct {
	cmdbTestRepo
	failWrite bool
	writes    int
}

func (r *ledgerStub) Upsert(_ context.Context, d *manualDevice) error {
	if r.failWrite {
		return errors.New("ledger unavailable")
	}
	r.writes++
	for i, row := range r.rows {
		if row.DeviceURI == d.DeviceURI {
			r.rows[i] = *d
			return nil
		}
	}
	r.rows = append(r.rows, *d)
	return nil
}
func (r *ledgerStub) Delete(_ context.Context, uri string) error {
	if r.failWrite {
		return errors.New("failed delete")
	}
	for i, d := range r.rows {
		if d.DeviceURI == uri {
			r.rows = append(r.rows[:i], r.rows[i+1:]...)
			return nil
		}
	}
	return fs.ErrNotExist
}
func TestCMDBLifecycle(t *testing.T) {
	ctx := t.Context()
	r := &ledgerStub{}
	purge := &ledgerStub{}
	s := cmdbSyncFixture(t, &cmdbConnector{}, &r.cmdbTestRepo)
	svc := NewCMDBImportService(s, r, purge, repository.NewMemBastionRepository())
	_, e := s.FullSync(ctx)
	require.NoError(t, e)
	d := manualDevice{SerialNumber: "PE1", Hostname: "mine", ManagementIP: "192.0.2.5", LockedFields: []string{"management_ip"}}
	_, e = svc.Save(ctx, d, "", "ops", false)
	require.ErrorIs(t, e, fs.ErrExist)
	_, e = svc.Save(ctx, d, "", "ops", true)
	require.NoError(t, e)
	list, total, e := svc.List(ctx, repository.ManualCMDBFilter{SourceMode: "MANUAL", Limit: 1})
	require.NoError(t, e)
	require.Equal(t, 1, total)
	require.Len(t, list, 1)
	node, e := s.graph.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, e)
	require.Equal(t, "192.0.2.5", node.Props["management_ip"])
	require.NoError(t, svc.Delete(ctx, "PE1"))
	node, e = s.graph.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, e)
	require.Equal(t, "192.0.2.1", node.Props["management_ip"])
	require.ErrorIs(t, svc.Delete(ctx, "PE2"), fs.ErrNotExist)
	d.SerialNumber = "CE"
	r.failWrite = true
	_, e = svc.Save(ctx, d, "", "ops", false)
	require.Error(t, e)
	node, e = s.graph.GetNodeByURI(ctx, "default", "device:CE")
	require.NoError(t, e)
	require.Nil(t, node)
	r.failWrite = false
	svc.purge = r
	_, e = svc.Save(ctx, d, "", "ops", false)
	require.NoError(t, e)
	d.Hostname = "new"
	_, e = svc.Save(ctx, d, "CE", "ops", false)
	require.NoError(t, e)
	node, e = s.graph.GetNodeByURI(ctx, "default", "device:CE")
	require.NoError(t, e)
	require.Equal(t, "new", node.Props["hostname"])
	r.failWrite = true
	require.Error(t, svc.Delete(ctx, "CE"))
	node, e = s.graph.GetNodeByURI(ctx, "default", "device:CE")
	require.NoError(t, e)
	require.NotNil(t, node)
	r.failWrite = false
	require.NoError(t, svc.Delete(ctx, "CE"))
	require.Empty(t, r.rows)
}

func TestCMDBCredentialAndIdentityValidation(t *testing.T) {
	ctx := t.Context()
	r := &ledgerStub{}
	b := repository.NewMemBastionRepository()
	svc := NewCMDBImportService(cmdbSyncFixture(t, nil, &r.cmdbTestRepo), r, r, b)
	cred := &repository.SSHCredential{CredName: "ops", Username: "operator", EncryptedSecret: "encrypted-fixture"}
	require.NoError(t, b.CreateCredential(ctx, cred))
	ext := &repository.DeviceExtAttr{SSHCredentialID: &cred.ID, OwnerTeam: "noc", MgmtIPOverride: "192.0.2.55"}
	d := manualDevice{Hostname: "ce", SerialNumber: "S1", ManagementIP: "192.0.2.1", Ext: ext}
	saved, e := svc.Save(ctx, d, "", "operator", false)
	require.NoError(t, e)
	require.Equal(t, "S1", saved.Ext.DeviceUID)
	require.Equal(t, "operator", saved.Ext.UpdatedBy)
	for _, uid := range []string{"S1", "S2"} {
		_, e = svc.Save(ctx, d, uid, "operator", false)
		require.ErrorIs(t, e, fs.ErrInvalid)
	}
	d.SerialNumber = "S2"
	ext.MgmtIPOverride = "invalid"
	_, e = svc.Save(ctx, d, "", "ops", false)
	require.ErrorIs(t, e, fs.ErrInvalid)
	ext.MgmtIPOverride = ""
	for _, id := range []int64{-1, 0, 999} {
		ext.SSHCredentialID = &id
		_, e = svc.Save(ctx, d, "", "ops", false)
		require.ErrorIs(t, e, fs.ErrInvalid)
	}
	d.SerialNumber = ""
	d.Ext = nil
	_, e = svc.Save(ctx, d, "S1", "operator", false)
	require.NoError(t, e)
	_, e = svc.Save(ctx, d, "", "operator", false)
	require.ErrorIs(t, e, fs.ErrInvalid)
	require.ErrorIs(t, svc.Delete(ctx, ""), fs.ErrInvalid)
	for _, f := range []repository.ManualCMDBFilter{{SourceMode: "bad"}, {Offset: -1}} {
		_, _, e = svc.List(ctx, f)
		require.ErrorIs(t, e, fs.ErrInvalid)
	}
	_, n, e := svc.List(ctx, repository.ManualCMDBFilter{SourceMode: "CONTROLLER"})
	require.NoError(t, e)
	require.Zero(t, n)
	r.err = errors.New("ledger unavailable")
	_, _, e = svc.List(ctx, repository.ManualCMDBFilter{})
	require.ErrorIs(t, e, r.err)
}
