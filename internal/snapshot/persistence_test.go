package snapshot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/observability"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

type faultyStore struct {
	repository.SnapshotRepository
	failure error
}

func (r *faultyStore) Create(ctx context.Context, rec *repository.SnapshotRecord) error {
	if r.failure != nil {
		return r.failure
	}
	return r.SnapshotRepository.Create(ctx, rec)
}

func (r *faultyStore) Delete(ctx context.Context, name string) error {
	if r.failure != nil {
		return r.failure
	}
	return r.SnapshotRepository.Delete(ctx, name)
}

func (r *faultyStore) UpdateDescription(ctx context.Context, name, desc string) error {
	if r.failure != nil {
		return r.failure
	}
	return r.SnapshotRepository.UpdateDescription(ctx, name, desc)
}

func (r *faultyStore) GetByName(ctx context.Context, name string) (*repository.SnapshotRecord, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	return r.SnapshotRepository.GetByName(ctx, name)
}

func TestPersistenceFailureRetry(t *testing.T) {
	ctx := t.Context()
	for _, dir := range []string{"", t.TempDir()} {
		repo := &faultyStore{repository.NewMemSnapshotRepository(), errors.New("offline")}
		g := &mockGraphDB{}
		m := NewSnapshotManager(g, NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
		_, err := m.Create(ctx, "one")
		require.ErrorIs(t, err, repo.failure)
		_, err = m.CreateFromData(ctx, "one", nil, nil)
		require.ErrorIs(t, err, repo.failure)
		require.Empty(t, m.metaCache)
		if dir != "" {
			require.NoFileExists(t, filepath.Join(dir, "one.yaml"))
		}
		repo.failure = nil
		nodes := []assembler.Node{{URI: "device:one", Labels: []string{"Device"}}}
		meta, err := m.CreateFromData(ctx, "one", nodes, nil, "old")
		require.NoError(t, err)
		m.SetActiveSnapshot("one")
		repo.failure = errors.New("offline")
		require.ErrorIs(t, m.UpdateDescription(ctx, "one", "new"), repo.failure)
		require.ErrorIs(t, m.Delete(ctx, "one"), repo.failure)
		require.ErrorIs(t, m.Restore(ctx, "one"), repo.failure)
		require.Empty(t, g.clearDBCalls)
		require.Empty(t, g.cloneDBCalls)
		require.Equal(t, "one", m.ActiveSnapshot())
		require.Equal(t, meta, m.metaCache["one"])
		if dir != "" {
			saved, err := importMetaOnly(meta.FilePath)
			require.NoError(t, err)
			require.Equal(t, "old", saved.Description)
		}
		repo.failure = nil
		require.NoError(t, m.UpdateDescription(ctx, "one", "new"))
		fresh := newInMemoryGraph(t, ctx, 5)
		restarted := NewSnapshotManager(fresh, NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
		list, err := restarted.List(ctx)
		require.NoError(t, err)
		require.Len(t, list, 1)
		require.Equal(t, "new", list[0].Description)
		require.NoError(t, restarted.Restore(ctx, "one"))
		require.Equal(t, []string{"device:one"}, liveGraphURIs(t, fresh))
	}
}

func TestPersistenceStorageModes(t *testing.T) {
	ctx := t.Context()
	bad := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(bad, nil, 0600))
	for _, dir := range []string{"", bad} {
		m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), dir, 5)
		_, err := m.Create(ctx, "snap")
		require.Error(t, err)
		require.Empty(t, m.metaCache)
	}
	repo := repository.NewMemSnapshotRepository()
	m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), bad, 5, WithSnapshotRepository(repo))
	meta, err := m.Create(ctx, "snap")
	require.NoError(t, err)
	require.Empty(t, meta.FilePath)
	require.NoError(t, m.UpdateDescription(ctx, "snap", "ok"))
	saved, err := repo.GetByName(ctx, "snap")
	require.NoError(t, err)
	require.NotEmpty(t, saved.CompressedGraphBlob)
	require.Empty(t, saved.FilePath)
	require.Equal(t, "ok", saved.Description)
	require.NoError(t, m.EnsureLoaded(ctx, "snap"))
}

func TestPersistenceDuplicate(t *testing.T) {
	ctx := t.Context()
	for _, repo := range []repository.SnapshotRepository{nil, repository.NewMemSnapshotRepository()} {
		dir := t.TempDir()
		m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
		meta, err := m.Create(ctx, "dup", "original")
		require.NoError(t, err)
		before, err := os.ReadFile(meta.FilePath)
		require.NoError(t, err)
		_, err = m.CreateFromData(ctx, "dup", []assembler.Node{{URI: "other"}}, nil, "new")
		require.Error(t, err)
		after, err := os.ReadFile(meta.FilePath)
		require.NoError(t, err)
		require.Equal(t, before, after)
		require.Equal(t, meta, m.metaCache["dup"])
		if repo != nil {
			rec, err := repo.GetByName(ctx, "dup")
			require.NoError(t, err)
			require.Equal(t, "original", rec.Description)
			require.Equal(t, meta.FilePath, rec.FilePath)
			require.Zero(t, rec.NodeCount)
		}
	}
}

func TestPersistenceConcurrentYAMLCreate(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range cap(results) {
		wg.Go(func() {
			m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), dir, 5)
			_, err := m.Create(ctx, "same")
			results <- err
		})
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	require.Equal(t, 1, success)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), dir, 5)
	_, err = m.Create(ctx, "next")
	require.NoError(t, err)
	list, err := m.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.NoError(t, m.UpdateDescription(ctx, "same", "updated"))
	saved, err := importMetaOnly(filepath.Join(dir, "same.yaml"))
	require.NoError(t, err)
	require.Equal(t, "updated", saved.Description)
}

func TestPersistenceRestoreIntegrity(t *testing.T) {

	hash, blob, err := compressGraphModel([]assembler.Node{{URI: "device:archived", Labels: []string{"Device"}}}, nil)
	require.NoError(t, err)
	for _, tc := range []struct {
		name, hash string
		blob       []byte
		yaml, ok   bool
	}{
		{"wrong", "wrong", blob, true, false},
		{"truncated", hash, blob[:len(blob)-1], true, false},
		{"legacy", "", blob, false, true},
		{"empty", "", nil, false, false},
		{"fallback", "", nil, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := repository.NewMemSnapshotRepository()
			f := newRestoreFixture(t, WithSnapshotRepository(repo))
			require.NoError(t, repo.Create(t.Context(), &repository.SnapshotRecord{Name: "archive", GraphHash: tc.hash, CompressedGraphBlob: tc.blob, NodeCount: 1}))
			if tc.yaml {
				writeTestSnapshotYAML(t, f.mgr.snapDir, "archive", 1, 0)
			}
			err := f.mgr.Restore(t.Context(), "archive")
			if tc.ok {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Equal(t, []string{"device:live"}, liveGraphURIs(t, f.gdb))
			require.Empty(t, f.mgr.ActiveSnapshot())
		})
	}
}

func TestPersistenceTTLAndOrphans(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemSnapshotRepository()
	dir := t.TempDir()
	g := &mockGraphDB{hasDBResult: map[string]bool{"fresh": true}, clearDBErr: errors.New("cleanup failed")}
	m := NewSnapshotManager(g, NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
	m.SetRetentionDays(1)
	require.NoError(t, repo.Create(ctx, &repository.SnapshotRecord{Name: "fresh", CreatedAt: time.Now()}))
	for _, name := range []string{"fresh", "orphan"} {
		writeTestSnapshotWithTime(t, dir, name, time.Now().Add(-48*time.Hour), nil, nil)
	}
	require.NoError(t, m.EnsureLoaded(ctx, "orphan"), "legacy YAML without a record")
	m.CleanupExpired(ctx)
	require.NoFileExists(t, filepath.Join(dir, "orphan.yaml"))
	_, err := repo.GetByName(ctx, "fresh")
	require.NoError(t, err)
	require.NoError(t, m.Delete(ctx, "fresh"))
	require.NotEmpty(t, g.clearDBCalls)
	require.ErrorIs(t, m.Restore(ctx, "fresh"), repository.ErrSnapshotNotFound)
}

func TestPersistenceBlobLimit(t *testing.T) {
	hash, blob, err := compressGraphModel(nil, nil)
	require.NoError(t, err)
	_, _, err = decodeArchive(blob, hash, 8)
	require.ErrorContains(t, err, "limit")
}

func TestPersistenceDeletedReplica(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemSnapshotRepository()
	dir := t.TempDir()
	g := newInMemoryGraph(t, ctx, 5)
	m := NewSnapshotManager(g, NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
	_, err := m.CreateFromData(ctx, "snap", []assembler.Node{{URI: "device:old", Labels: []string{"Device"}}}, nil)
	require.NoError(t, err)
	require.NoError(t, m.EnsureLoaded(ctx, "snap"))
	require.NoError(t, repo.Delete(ctx, "snap"))
	restarted := NewSnapshotManager(g, NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
	require.ErrorIs(t, restarted.Restore(ctx, "snap"), repository.ErrSnapshotNotFound)
	_, err = restarted.CreateFromData(ctx, "snap", []assembler.Node{{URI: "device:new", Labels: []string{"Device"}}}, nil)
	require.NoError(t, err)
	require.NoError(t, restarted.Restore(ctx, "snap"))
	require.Equal(t, []string{"device:new"}, liveGraphURIs(t, g))
}

func TestYAMLDeleteKeepsArchiveOnGraphFailure(t *testing.T) {
	ctx := t.Context()
	g := &mockGraphDB{hasDBResult: map[string]bool{"snap": true}, clearDBErr: errors.New("clear failed")}
	m := NewSnapshotManager(g, NewGraphLock(), t.TempDir(), 5)
	meta, err := m.Create(ctx, "snap")
	require.NoError(t, err)
	require.ErrorIs(t, m.Delete(ctx, "snap"), g.clearDBErr)
	require.FileExists(t, meta.FilePath)
	_, err = m.Create(ctx, "snap")
	require.ErrorIs(t, err, repository.ErrSnapshotAlreadyExists)
}

func TestPersistenceMissingAndCancelled(t *testing.T) {
	for _, repo := range []repository.SnapshotRepository{nil, repository.NewMemSnapshotRepository()} {
		m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), t.TempDir(), 5, WithSnapshotRepository(repo))
		require.ErrorIs(t, m.Restore(t.Context(), "none"), repository.ErrSnapshotNotFound)
		require.ErrorIs(t, m.UpdateDescription(t.Context(), "none", "new"), repository.ErrSnapshotNotFound)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := m.Create(ctx, "none")
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, m.Restore(ctx, "none"), context.Canceled)
		require.Empty(t, m.metaCache)
	}
}

func TestPersistenceProtectLegacy(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	repo := repository.NewMemSnapshotRepository()
	writeTestSnapshotYAML(t, dir, "legacy", 1, 0)
	m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
	_, err := m.Create(ctx, "legacy")
	require.ErrorIs(t, err, repository.ErrSnapshotAlreadyExists)
	_, err = repo.GetByName(ctx, "legacy")
	require.ErrorIs(t, err, repository.ErrSnapshotNotFound)
	saved, err := importMetaOnly(filepath.Join(dir, "legacy.yaml"))
	require.NoError(t, err)
	require.Equal(t, 1, saved.NodeCount)
}

func TestPersistenceDeleteCount(t *testing.T) {
	count := func() float64 {
		v := new(dto.Metric)
		require.NoError(t, observability.SnapshotCount.Write(v))
		return v.GetGauge().GetValue()
	}
	for _, repo := range []repository.SnapshotRepository{nil, repository.NewMemSnapshotRepository()} {
		before := count()
		m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), t.TempDir(), 5, WithSnapshotRepository(repo))
		_, err := m.Create(t.Context(), "gauge")
		require.NoError(t, err)
		require.Equal(t, before+1, count())
		for range 2 {
			require.NoError(t, m.Delete(t.Context(), "gauge"))
			require.Equal(t, before, count())
		}
	}
}

func TestPersistenceConcurrentDuplicate(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemSnapshotRepository()
	dir := t.TempDir()
	m := NewSnapshotManager(newInMemoryGraph(t, ctx, 5), NewGraphLock(), dir, 5, WithSnapshotRepository(repo))
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, desc := range []string{"first", "second"} {
		wg.Go(func() { _, err := m.Create(ctx, "once", desc); results <- err })
	}
	wg.Wait()
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	require.ErrorIs(t, a, repository.ErrSnapshotAlreadyExists)
	require.NoError(t, b)
	rec, err := repo.GetByName(ctx, "once")
	require.NoError(t, err)
	meta, err := importMetaOnly(rec.FilePath)
	require.NoError(t, err)
	require.Equal(t, rec.Description, meta.Description)
	require.Equal(t, rec.Description, m.metaCache["once"].Description)
}

func TestPersistenceUpdateColdCache(t *testing.T) {
	repo := repository.NewMemSnapshotRepository()
	ctx := t.Context()
	require.NoError(t, repo.Create(ctx, &repository.SnapshotRecord{Name: "saved", Description: "old"}))
	m := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), "", 5, WithSnapshotRepository(repo))
	require.NoError(t, m.UpdateDescription(ctx, "saved", "new"))
	require.Equal(t, "new", m.metaCache["saved"].Description)
}
