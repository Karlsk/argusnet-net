package snapshot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// 归档路径仅在 YAML 副本写成后登记。旧仓储无需实现此扩展。
type archivePathWriter interface {
	SetArchivePath(ctx context.Context, name string, id int64, path string) error
}

func (sm *SnapshotManager) persistSnapshot(ctx context.Context, name, desc string, nodes []assembler.Node, rels []assembler.Relation) (SnapshotMeta, error) {
	if err := ctx.Err(); err != nil {
		return SnapshotMeta{}, err
	}
	meta := SnapshotMeta{Name: name, Description: desc, CreatedAt: time.Now(), NodeCount: len(nodes), RelCount: len(rels)}
	rec := repository.SnapshotRecord{Name: name, Description: desc, CreatedAt: meta.CreatedAt, NodeCount: len(nodes), RelCount: len(rels), Status: "active"}
	if sm.repo != nil {
		hash, blob, err := compressGraphModel(nodes, rels)
		if err != nil {
			return SnapshotMeta{}, fmt.Errorf("compress snapshot graph: %w", err)
		}
		rec.GraphHash, rec.CompressedGraphBlob = hash, blob
	}
	saved, err := sm.commitArchive(ctx, meta, &rec, nodes, rels)
	if err != nil {
		return SnapshotMeta{}, err
	}
	sm.cleanupExpired(ctx)
	return saved, nil
}

func (sm *SnapshotManager) commitArchive(ctx context.Context, meta SnapshotMeta, rec *repository.SnapshotRecord, nodes []assembler.Node, rels []assembler.Relation) (SnapshotMeta, error) {
	sm.archiveMu.Lock()
	defer sm.archiveMu.Unlock()
	if err := ctx.Err(); err != nil {
		return SnapshotMeta{}, err
	}
	path, enabled := sm.yamlPath(meta.Name)
	if sm.repo == nil {
		if !enabled {
			return SnapshotMeta{}, errors.New("snapshot storage is disabled")
		}
		if err := publishYAML(path, meta, nodes, rels, false, true); err != nil {
			return SnapshotMeta{}, fmt.Errorf("export yaml: %w", err)
		}
		meta.FilePath = path
	} else {
		if enabled && legacyArchive(path) {
			return SnapshotMeta{}, repository.ErrSnapshotAlreadyExists
		}
		if err := sm.repo.Create(ctx, rec); err != nil {
			return SnapshotMeta{}, storeFailure("create", err)
		}
		if enabled {
			if err := sm.saveReplica(ctx, path, meta, rec.ID, nodes, rels); err != nil {
				slog.Warn("snapshot committed but YAML publication failed", "snapshot", meta.Name, "error", err)
			} else {
				meta.FilePath = path
			}
		}
	}
	sm.forgetLoaded(meta.Name)
	sm.cacheMu.Lock()
	defer sm.cacheMu.Unlock()
	sm.metaCache[meta.Name] = meta
	// 创建一条记录不能证明重启前的其他 YAML 已全部预热。
	return meta, nil
}

func (sm *SnapshotManager) saveReplica(ctx context.Context, path string, meta SnapshotMeta, id int64, nodes []assembler.Node, rels []assembler.Relation) error {
	if err := publishYAML(path, meta, nodes, rels, true, false); err != nil {
		return err
	}
	if writer, ok := sm.repo.(archivePathWriter); ok {
		return writer.SetArchivePath(ctx, meta.Name, id, path)
	}
	return nil
}

// 仓储错误也会进入 HTTP、MCP 和审计信息。保留错误链，不回显数据库详情。
type storageError struct {
	operation string
	cause     error
}

func (e *storageError) Error() string { return "snapshot storage " + e.operation + " failed" }
func (e *storageError) Unwrap() error { return e.cause }

func storeFailure(operation string, err error) error {
	if errors.Is(err, repository.ErrSnapshotNotFound) {
		return repository.ErrSnapshotNotFound
	}
	if errors.Is(err, repository.ErrSnapshotAlreadyExists) {
		return repository.ErrSnapshotAlreadyExists
	}
	return &storageError{operation, err}
}

// UpdateDescription 先提交主存储，成功后才更新可选副本及缓存。
// 全程持图写锁与归档锁，等待归档锁和访问存储限时 archiveTimeout。
func (sm *SnapshotManager) UpdateDescription(ctx context.Context, name, description string) error {
	if err := validateSnapshotName(name); err != nil {
		return err
	}
	sm.lock.Lock()
	defer sm.lock.Unlock()
	return sm.withArchiveLocked(ctx, func(ctx context.Context) error {
		return sm.updateDescription(ctx, name, description)
	})
}

// updateDescription 要求已持图写锁与归档锁。
func (sm *SnapshotManager) updateDescription(ctx context.Context, name, description string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if sm.repo != nil {
		if err := sm.repo.UpdateDescription(ctx, name, description); err != nil {
			return storeFailure("update description", err)
		}
	}
	if err := sm.updateYAML(name, description); err != nil {
		if sm.repo == nil {
			return err
		}
		if !errors.Is(err, repository.ErrSnapshotNotFound) {
			slog.Warn("update snapshot replica failed", "snapshot", name, "error", err)
		}
	}
	sm.cacheMu.Lock()
	if cached, ok := sm.metaCache[name]; ok {
		cached.Description = description
		sm.metaCache[name] = cached
	} else if sm.repo != nil {
		// 冷缓存只记录已知字段。列表始终从仓储读取，不为改描述额外拉取整个 Blob。
		sm.metaCache[name] = SnapshotMeta{Name: name, Description: description}
	}
	sm.cacheMu.Unlock()
	sm.auditLog.Record(AuditEntry{Action: "update_description", Snapshot: name, Actor: "system", Detail: "update description"}) //nolint:contextcheck // 审计写入使用独立超时。
	return nil
}

func (sm *SnapshotManager) updateYAML(name, description string) error {
	path, ok := sm.yamlPath(name)
	if !ok {
		return repository.ErrSnapshotNotFound
	}
	nodes, rels, meta, err := importFromYAML(path)
	if errors.Is(err, os.ErrNotExist) {
		return repository.ErrSnapshotNotFound
	}
	if err != nil {
		return fmt.Errorf("read yaml for update description: %w", err)
	}
	meta.Description = description
	return publishYAML(path, meta, nodes, rels, sm.repo != nil, false)
}

func (sm *SnapshotManager) removeArchive(ctx context.Context, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	removed := false
	if sm.repo != nil {
		err := sm.repo.Delete(ctx, name)
		if err != nil && !errors.Is(err, repository.ErrSnapshotNotFound) {
			return false, storeFailure("delete", err)
		}
		removed = err == nil
	} else if err := sm.clearSnapshotDB(ctx, name); err != nil {
		// YAML 为唯一归档时，清理失败保留原文件以便重试。
		return false, err
	}
	if path, ok := sm.yamlPath(name); ok {
		err := os.Remove(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			delete(sm.failedRemovals, name)
		}
		if err == nil && sm.repo == nil {
			removed = true
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			if sm.repo == nil {
				return false, fmt.Errorf("remove snapshot yaml: %w", err)
			}
			if sm.failedRemovals == nil {
				sm.failedRemovals = make(map[string]bool)
			}
			sm.failedRemovals[name] = true
			slog.Warn("remove snapshot replica failed", "snapshot", describeName(name), "error", err)
		}
	}
	sm.forgetLoaded(name)
	if sm.repo != nil {
		if err := sm.clearSnapshotDB(ctx, name); err != nil {
			slog.Warn("clear deleted snapshot graph failed", "snapshot", describeName(name), "error", err)
		}
	}
	sm.cacheMu.Lock()
	delete(sm.metaCache, name)
	sm.cacheMu.Unlock()
	if sm.ActiveSnapshot() == name {
		sm.SetActiveSnapshot("")
	}
	return removed, nil
}

func (sm *SnapshotManager) clearSnapshotDB(ctx context.Context, name string) error {
	if name == ReservedDBName || name == "" {
		return nil
	}
	exists, err := sm.graph.HasDB(ctx, name)
	if err != nil {
		return fmt.Errorf("has db: %w", err)
	}
	if exists {
		if err := sm.graph.ClearDB(ctx, name); err != nil {
			return fmt.Errorf("clear db: %w", err)
		}
	}
	return nil
}

func (sm *SnapshotManager) forgetLoaded(name string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	delete(sm.lastAccess, name)
}

func (sm *SnapshotManager) loadArchive(ctx context.Context, name string) ([]assembler.Node, []assembler.Relation, error) {
	legacyOnly := false
	if sm.repo != nil {
		rec, err := sm.repo.GetByName(ctx, name)
		legacyOnly = errors.Is(err, repository.ErrSnapshotNotFound)
		if legacyOnly && sm.failedRemovals[name] {
			return nil, nil, repository.ErrSnapshotNotFound
		}
		switch {
		case err != nil && !legacyOnly:
			return nil, nil, storeFailure("load", err)
		case err == nil && rec == nil:
			return nil, nil, errors.New("snapshot storage returned no record")
		case err == nil && len(rec.CompressedGraphBlob) > 0:
			nodes, rels, err := decodeArchive(rec.CompressedGraphBlob, rec.GraphHash, maxArchiveBytes)
			if err != nil {
				return nil, nil, fmt.Errorf("decompress snapshot blob %q: %w", name, err)
			}
			return nodes, rels, nil
		}
	}
	path, ok := sm.yamlPath(name)
	if !ok {
		return nil, nil, repository.ErrSnapshotNotFound
	}
	nodes, rels, _, err := readYAML(path, legacyOnly)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, repository.ErrSnapshotNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("import yaml: %w", err)
	}
	return nodes, rels, nil
}
