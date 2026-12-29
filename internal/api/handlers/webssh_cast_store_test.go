package handlers

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
)

func TestWebSSHQuotaSharesCastStore(t *testing.T) {
	store := bastion.NewCastStore(t.TempDir())
	h := NewWebSSHHandler(nil, nil, nil, config.BastionConfig{CastDir: t.TempDir(), CastMaxTotalMB: 1}, nil, WithCastStore(store))
	require.Same(t, store, h.castStore)
	rec, err := store.NewRecorder("live", 0, 0, "test", 0)
	require.NoError(t, err)
	defer rec.Close()
	archive := filepath.Join(store.BaseDir(), "expired.cast.gz")
	require.NoError(t, os.WriteFile(archive, make([]byte, 2<<20), 0600))
	h.triggerAsyncQuotaCheck()
	require.Eventually(t, func() bool { return quotaIdle(h) }, 3*time.Second, time.Millisecond)
	require.NoFileExists(t, archive)
	require.FileExists(t, filepath.Join(store.BaseDir(), rec.RelPath()))
}

func TestWebSSHQuotaCoalescesOverlappingCloses(t *testing.T) {
	store := bastion.NewCastStore(t.TempDir())
	h := NewWebSSHHandler(nil, nil, nil, config.BastionConfig{CastMaxTotalMB: 1}, nil, WithCastStore(store))
	rec, err := store.NewRecorder("live", 0, 0, "test", 0)
	require.NoError(t, err)
	defer rec.Close()
	firstDone := make(chan struct{})
	resume := make(chan struct{})
	var runs atomic.Int32
	check := func() {
		if _, _, err := store.EnforceCastDiskQuota(1); err != nil {
			t.Error(err)
		}
		if runs.Add(1) == 1 {
			close(firstDone)
			select {
			case <-resume:
			case <-time.After(5 * time.Second):
				t.Error("test timed out waiting for close")
			}
		}
	}
	h.scheduleQuotaCheck(check)
	select {
	case <-firstDone:
	case <-time.After(3 * time.Second):
		t.Fatal("first check not completed")
	}
	require.NoError(t, rec.Close())
	for range 5 {
		h.scheduleQuotaCheck(check)
	}
	close(resume)
	require.Eventually(t, func() bool { return quotaIdle(h) }, 3*time.Second, time.Millisecond)
	require.EqualValues(t, 2, runs.Load())
	require.NoFileExists(t, filepath.Join(store.BaseDir(), rec.RelPath()))
}

func quotaIdle(h *WebSSHHandler) bool {
	h.quotaMu.Lock()
	defer h.quotaMu.Unlock()
	return !h.quotaChecking
}
