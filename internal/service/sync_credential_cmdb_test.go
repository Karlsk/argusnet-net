package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestCMDBManualCredentialPriority(t *testing.T) {
	ctx := t.Context()
	r := repository.NewMemBastionRepository()
	id := int64(42)
	a := &repository.DeviceExtAttr{DeviceUID: "PE", UpdatedBy: "ops", SSHCredentialID: &id, OwnerTeam: "noc"}
	require.NoError(t, r.UpsertDeviceExtAttr(ctx, a))
	bound, e := r.BindSyncedDeviceCredential(ctx, "device:PE", 12)
	require.NoError(t, e)
	require.False(t, bound)
	a.SSHCredentialID = nil
	require.NoError(t, r.UpsertDeviceExtAttr(ctx, a))
	bound, e = r.BindSyncedDeviceCredential(ctx, "PE", 12)
	require.NoError(t, e)
	require.True(t, bound)
	bound, e = r.BindSyncedDeviceCredential(ctx, "PE", 13)
	require.NoError(t, e)
	require.False(t, bound)
	attr, e := r.GetDeviceExtAttr(ctx, "PE")
	require.NoError(t, e)
	require.Equal(t, "noc", attr.OwnerTeam)
	require.EqualValues(t, 12, *attr.SSHCredentialID)
}
