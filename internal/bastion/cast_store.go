package bastion

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// CastStore 在同一录像目录的写入方和清理方之间共享。清理互斥，不阻塞正在录制的会话。
type CastStore struct {
	baseDir     string
	maintenance sync.Mutex
	dirMu       sync.RWMutex // 防止刚建好的空目录在创建文件前被清除
	mu          sync.Mutex
	active      map[string]struct{}
}

// NewCastStore 创建进程内录像登记表。空配置沿用 WebSSH 的默认目录。
func NewCastStore(baseDir string) *CastStore {
	baseDir = strings.TrimSpace(baseDir)
	if baseDir == "" {
		baseDir = "data/casts"
	}
	return &CastStore{baseDir: filepath.Clean(baseDir), active: make(map[string]struct{})}
}

// BaseDir 返回录像和下载共用的根目录。
func (s *CastStore) BaseDir() string { return s.baseDir }

func (s *CastStore) create(path string) (*os.File, error) {
	s.dirMu.RLock()
	defer s.dirMu.RUnlock()
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return nil, fmt.Errorf("cast recorder: mkdir: %w", err)
	}
	if _, err := os.Lstat(path + ".gz"); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			err = fs.ErrExist
		}
		return nil, fmt.Errorf("cast recorder: check compressed path: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("cast recorder: create: %w", err)
	}
	return f, nil
}

// 文件创建和删除均先占用同一个键。压缩切换期间两个文件名都受保护。
func (s *CastStore) reserve(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.TrimSuffix(path, ".gz")
	if _, ok := s.active[key]; ok {
		return false
	}
	s.active[key] = struct{}{}
	return true
}

func (s *CastStore) release(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, strings.TrimSuffix(path, ".gz"))
}

func (s *CastStore) isActive(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.active[strings.TrimSuffix(path, ".gz")]
	return ok
}

func (s *CastStore) removeInactive(path string) bool {
	if !s.reserve(path) {
		return false
	}
	defer s.release(path)
	if err := os.Remove(path); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cast cleanup: remove recording failed", "error", err)
		}
		return false
	}
	return true
}

// CleanupExpiredCasts 清理 baseDir 下超过 retentionDays 天的过期 .cast / .cast.gz 录像文件及空日期目录。
func (s *CastStore) CleanupExpiredCasts(retentionDays int) (int, error) {
	s.maintenance.Lock()
	defer s.maintenance.Unlock()
	baseDir := s.baseDir
	if strings.TrimSpace(baseDir) == "" || retentionDays <= 0 {
		return 0, nil
	}
	info, err := os.Stat(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("cleanup expired casts: stat %s: %w", baseDir, err)
	}
	if !info.IsDir() {
		return 0, fmt.Errorf("cleanup expired casts: %s is not a directory", baseDir)
	}

	now := time.Now()
	cutoff := now.AddDate(0, 0, -retentionDays)
	cutoffDay := time.Date(cutoff.Year(), cutoff.Month(), cutoff.Day(), 0, 0, 0, 0, cutoff.Location())

	removed := 0
	var dirs []string

	walkErr := filepath.WalkDir(baseDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != baseDir {
				dirs = append(dirs, path)
			}
			return nil
		}
		if !isCastRecordingFile(d.Name()) || s.isActive(path) {
			return nil
		}

		expired := false
		if rel, relErr := filepath.Rel(baseDir, path); relErr == nil {
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if len(parts) >= 4 {
				dateStr := parts[0] + "/" + parts[1] + "/" + parts[2]
				if day, parseErr := time.ParseInLocation("2006/01/02", dateStr, cutoff.Location()); parseErr == nil {
					expired = day.Before(cutoffDay)
				}
			}
		}
		if !expired {
			if fi, fiErr := d.Info(); fiErr == nil && fi.ModTime().Before(cutoff) {
				expired = true
			}
		}

		if expired {
			if s.removeInactive(path) {
				removed++
			}
		}
		return nil
	})
	if walkErr != nil {
		return removed, fmt.Errorf("cleanup expired casts: walk %s: %w", baseDir, walkErr)
	}

	// 按路径深度倒序尝试清理空目录，绝不删除 baseDir 本身
	s.removeEmptySubdirs(dirs)

	return removed, nil
}

type castDiskEntry struct {
	path    string
	size    int64
	modTime time.Time
}

// EnforceCastDiskQuota 检查 baseDir 下已完成的 .cast / .cast.gz 录像总容量；
// 当总字节数超过 maxTotalBytes 时，按 ModTime 从最旧优先淘汰直至满足配额并清理空日期目录。
// maxTotalBytes <= 0 表示不限制总配额。
func (s *CastStore) EnforceCastDiskQuota(maxTotalBytes int64) (int, int64, error) {
	s.maintenance.Lock()
	defer s.maintenance.Unlock()
	baseDir := s.baseDir
	if strings.TrimSpace(baseDir) == "" || maxTotalBytes <= 0 {
		return 0, 0, nil
	}
	info, err := os.Stat(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, fmt.Errorf("enforce cast disk quota: stat %s: %w", baseDir, err)
	}
	if !info.IsDir() {
		return 0, 0, fmt.Errorf("enforce cast disk quota: %s is not a directory", baseDir)
	}

	var entries []castDiskEntry
	var dirs []string
	var totalBytes int64

	walkErr := filepath.WalkDir(baseDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != baseDir {
				dirs = append(dirs, path)
			}
			return nil
		}
		if !isCastRecordingFile(d.Name()) || s.isActive(path) {
			return nil
		}
		if fi, fiErr := d.Info(); fiErr == nil {
			entries = append(entries, castDiskEntry{
				path:    path,
				size:    fi.Size(),
				modTime: fi.ModTime(),
			})
			totalBytes += fi.Size()
		}
		return nil
	})
	if walkErr != nil {
		return 0, 0, fmt.Errorf("enforce cast disk quota: walk %s: %w", baseDir, walkErr)
	}

	if totalBytes <= maxTotalBytes {
		return 0, 0, nil
	}

	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].modTime.Equal(entries[j].modTime) {
			return entries[i].modTime.Before(entries[j].modTime)
		}
		return entries[i].path < entries[j].path
	})

	removed := 0
	var freedBytes int64
	for _, entry := range entries {
		if totalBytes <= maxTotalBytes {
			break
		}
		if s.removeInactive(entry.path) {
			removed++
			freedBytes += entry.size
			totalBytes -= entry.size
		}
	}

	if removed > 0 {
		s.removeEmptySubdirs(dirs)
		slog.Warn("bastion cast disk quota exceeded: evicted oldest recordings",
			"removed_files", removed,
			"freed_bytes", freedBytes,
			"remaining_bytes", totalBytes,
			"quota_bytes", maxTotalBytes,
		)
	}
	return removed, freedBytes, nil
}

func isCastRecordingFile(name string) bool {
	return strings.HasSuffix(name, ".cast") || strings.HasSuffix(name, ".cast.gz")
}

func (s *CastStore) removeEmptySubdirs(dirs []string) {
	sort.Slice(dirs, func(i, j int) bool {
		return len(dirs[i]) > len(dirs[j])
	})
	for _, dir := range dirs {
		s.dirMu.Lock()
		_ = os.Remove(dir) // 仅空目录会被删除，非空目录忽略错误
		s.dirMu.Unlock()
	}
}
