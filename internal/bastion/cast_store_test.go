package bastion

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCastStoreActiveQuota(t *testing.T) {
	dir := t.TempDir()
	store := NewCastStore(dir)
	rec, err := store.NewRecorder("live", 80, 24, "test", 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rec.Close()) })
	finished := filepath.Join(dir, "old.cast")
	require.NoError(t, os.WriteFile(finished, []byte("ok"), 0600))
	removed, freed, err := store.EnforceCastDiskQuota(2)
	require.NoError(t, err)
	require.Zero(t, removed)
	require.Zero(t, freed)
	require.FileExists(t, rec.absPath)
	require.FileExists(t, finished)
	rec.EnableGzipOnClose(true)
	require.NoError(t, rec.Close())
	require.FileExists(t, rec.absPath)
	removed, _, err = store.EnforceCastDiskQuota(1)
	require.NoError(t, err)
	require.Equal(t, 2, removed)
}

func TestCastStoreActiveRetention(t *testing.T) {
	dir := t.TempDir()
	store := NewCastStore(dir)
	rec, err := store.NewRecorder("live", 80, 24, "test", 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rec.Close()) })
	old := time.Now().AddDate(0, 0, -10)
	require.NoError(t, os.Chtimes(rec.absPath, old, old))
	removed, err := store.CleanupExpiredCasts(1)
	require.NoError(t, err)
	require.Zero(t, removed)
	require.FileExists(t, rec.absPath)
	require.NoError(t, rec.Close())
	removed, err = store.CleanupExpiredCasts(1)
	require.NoError(t, err)
	require.Equal(t, 1, removed)
}

func TestCastStoreMissingSource(t *testing.T) {
	for name, compress := range map[string]bool{"plain": false, "gzip": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			store := NewCastStore(dir)
			rec, err := store.NewRecorder("live", 80, 24, "test", 0)
			require.NoError(t, err)
			rec.EnableGzipOnClose(compress)
			require.NoError(t, os.Remove(rec.absPath))
			var logs bytes.Buffer
			prev := slog.Default()
			defer slog.SetDefault(prev)
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			require.NoError(t, rec.Close())
			require.Contains(t, logs.String(), "level=ERROR")
			require.Contains(t, logs.String(), "recording lost")
			require.NotContains(t, logs.String(), "keeping original")
		})
	}
}

func TestCastStoreFailedCreationAndDuplicate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "casts")
	store := NewCastStore(dir)
	require.NoError(t, os.WriteFile(dir, []byte("x"), 0600))
	_, err := store.NewRecorder("session", 0, 0, "test", 0)
	require.Error(t, err)
	require.Empty(t, store.active)
	require.NoError(t, os.Remove(dir))
	rec, err := store.NewRecorder("session", 0, 0, "test", 0)
	require.NoError(t, err)
	defer rec.Close()
	_, err = store.NewRecorder("session", 0, 0, "test", 0)
	require.ErrorIs(t, err, os.ErrExist)
	require.True(t, store.isActive(rec.absPath))
	require.True(t, store.isActive(rec.absPath+".gz"))
	require.False(t, store.removeInactive(rec.absPath))
	require.FileExists(t, rec.absPath)
	require.NoError(t, rec.Close())
	require.Empty(t, store.active)
	_, err = store.NewRecorder("session", 0, 0, "test", 0)
	require.ErrorIs(t, err, os.ErrExist)
	require.Empty(t, store.active)
}

type castCompressionObserver struct {
	slog.Handler
	onFailure func()
}

func (o castCompressionObserver) Handle(ctx context.Context, rec slog.Record) error {
	if rec.Message == "cast recorder: gzip compression failed, keeping original .cast" {
		o.onFailure()
	}
	return o.Handler.Handle(ctx, rec)
}

func TestCastStoreProtectionThroughCompression(t *testing.T) {
	store := NewCastStore(t.TempDir())
	rec, err := store.NewRecorder("session", 0, 0, "test", 0)
	require.NoError(t, err)
	rec.EnableGzipOnClose(true)
	// 阻止创建压缩临时文件，在失败回退时同步检查登记，避免依赖竞态调度。
	require.NoError(t, os.Mkdir(rec.absPath+".gz.tmp", 0700))
	prev := slog.Default()
	defer slog.SetDefault(prev)
	protected := false
	slog.SetDefault(slog.New(castCompressionObserver{slog.NewTextHandler(io.Discard, nil), func() {
		protected = store.isActive(rec.absPath) && store.isActive(rec.absPath+".gz")
	}}))
	require.NoError(t, rec.Close())
	require.True(t, protected)
	require.Empty(t, store.active)
	require.FileExists(t, rec.absPath)
}

func TestCastStoreConcurrentMaintenance(t *testing.T) {
	store := NewCastStore(t.TempDir())
	rec, err := store.NewRecorder("session", 0, 0, "test", 0)
	require.NoError(t, err)
	defer rec.Close()
	old := time.Now().AddDate(0, 0, -10)
	require.NoError(t, os.Chtimes(rec.absPath, old, old))
	oldPath := filepath.Join(store.BaseDir(), "old.cast")
	require.NoError(t, os.WriteFile(oldPath, []byte("done"), 0600))
	require.NoError(t, os.Chtimes(oldPath, old, old))
	var wg sync.WaitGroup
	var expired, evicted int
	var expireErr, quotaErr error
	wg.Go(func() { expired, expireErr = store.CleanupExpiredCasts(1) })
	wg.Go(func() { evicted, _, quotaErr = store.EnforceCastDiskQuota(1) })
	wg.Wait()
	require.NoError(t, expireErr)
	require.NoError(t, quotaErr)
	require.Equal(t, 1, expired+evicted)
	require.FileExists(t, rec.absPath)
	require.NoFileExists(t, oldPath)
}

func TestCastStoreCloseErrorsAndZeroValue(t *testing.T) {
	var zero CastRecorder
	require.NoError(t, zero.Close())
	store := NewCastStore(t.TempDir())
	rec, err := store.NewRecorder("fail", 0, 0, "test", 0)
	require.NoError(t, err)
	require.NoError(t, rec.file.Close())
	require.Error(t, rec.Close())
	require.Empty(t, store.active)
	rec, err = store.NewRecorder("gzip", 0, 0, "test", 0)
	require.NoError(t, err)
	rec.EnableGzipOnClose(true)
	require.NoError(t, rec.Close())
	_, err = store.NewRecorder("gzip", 0, 0, "test", 0)
	require.ErrorIs(t, err, os.ErrExist)
	require.Empty(t, store.active)
}
