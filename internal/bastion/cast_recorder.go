package bastion

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultCastMaxBytes 定义单个 Asciinema v2 .cast 录像文件的默认体积上限（50MB）。
const DefaultCastMaxBytes int64 = 50 * 1024 * 1024

type castHeader struct {
	Version   int               `json:"version"`
	Width     int               `json:"width"`
	Height    int               `json:"height"`
	Timestamp int64             `json:"timestamp"`
	Title     string            `json:"title,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// CastRecorder 负责将 WebSSH 终端输出以 Asciinema v2 JSONL 格式按日落盘，
// 支持单文件体积上限安全止写（不中断人工终端会话）。
type CastRecorder struct {
	mu          sync.Mutex
	file        *os.File
	relPath     string
	maxBytes    int64
	written     int64
	capped      bool
	closed      bool
	startTime   time.Time
	lastElapsed float64
	nowFn       func() time.Time
}

// NewCastRecorder 在 <baseDir>/YYYY/MM/DD/<sessionID>.cast 创建 Asciinema v2 录像文件并写入 Header。
func NewCastRecorder(baseDir, sessionID string, cols, rows int, title string, maxBytes int64) (*CastRecorder, error) {
	if strings.TrimSpace(baseDir) == "" {
		return nil, errors.New("cast recorder: baseDir must not be empty")
	}
	if !isSafeSessionID(sessionID) {
		return nil, fmt.Errorf("cast recorder: invalid sessionID %q", sessionID)
	}
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 36
	}
	if maxBytes <= 0 {
		maxBytes = DefaultCastMaxBytes
	}

	now := time.Now()
	dateRelDir := now.Format("2006/01/02")
	relPath := dateRelDir + "/" + sessionID + ".cast"
	absDir := filepath.Join(baseDir, filepath.FromSlash(dateRelDir))
	if err := os.MkdirAll(absDir, 0o750); err != nil {
		return nil, fmt.Errorf("cast recorder: mkdir %s: %w", absDir, err)
	}

	absPath := filepath.Join(absDir, sessionID+".cast")
	f, err := os.OpenFile(absPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cast recorder: open %s: %w", absPath, err)
	}

	hdr := castHeader{
		Version:   2,
		Width:     cols,
		Height:    rows,
		Timestamp: now.Unix(),
		Title:     title,
		Env: map[string]string{
			"TERM": "xterm-256color",
		},
	}
	headerBytes, err := json.Marshal(hdr)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cast recorder: marshal header: %w", err)
	}
	headerBytes = append(headerBytes, '\n')

	if _, err := f.Write(headerBytes); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cast recorder: write header: %w", err)
	}

	return &CastRecorder{
		file:      f,
		relPath:   filepath.ToSlash(relPath),
		maxBytes:  maxBytes,
		written:   int64(len(headerBytes)),
		startTime: now,
		nowFn:     time.Now,
	}, nil
}

// WriteOutput 将一段设备输出写入 Asciinema v2 事件帧 [elapsedSec, "o", chunk]。
// 达到 maxBytes 上限时静默止写并记录告警，绝不中断人工终端交互。
func (r *CastRecorder) WriteOutput(chunk string) {
	if chunk == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed || r.capped || r.file == nil {
		return
	}

	elapsed := math.Round(r.nowFn().Sub(r.startTime).Seconds()*1e6) / 1e6
	if elapsed < r.lastElapsed {
		elapsed = r.lastElapsed
	}

	line, err := json.Marshal([]any{elapsed, "o", chunk})
	if err != nil {
		slog.Warn("cast recorder: marshal output frame failed", "rel_path", r.relPath, "error", err)
		return
	}
	line = append(line, '\n')

	if r.written+int64(len(line)) > r.maxBytes {
		r.capped = true
		slog.Warn("cast recorder: max size cap reached, stopping cast recording",
			"rel_path", r.relPath,
			"written_bytes", r.written,
			"max_bytes", r.maxBytes,
		)
		return
	}

	n, err := r.file.Write(line)
	if err != nil {
		r.capped = true
		slog.Warn("cast recorder: write output frame failed, stopping cast recording",
			"rel_path", r.relPath,
			"error", err,
		)
		return
	}
	r.written += int64(n)
	r.lastElapsed = elapsed
}

// RelPath 返回相对于 baseDir 的 POSIX 风格路径（YYYY/MM/DD/<session_id>.cast）。
func (r *CastRecorder) RelPath() string {
	return r.relPath
}

// Capped 返回当前录像是否已触达体积上限或因写入错误停止录屏。
func (r *CastRecorder) Capped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.capped
}

// Close 安全刷盘并关闭底层录像文件（幂等）。
func (r *CastRecorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil
	}
	r.closed = true
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

// CleanupExpiredCasts 清理 baseDir 下超过 retentionDays 天的过期 .cast 录像文件及空日期目录。
func CleanupExpiredCasts(baseDir string, retentionDays int) (int, error) {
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
		if !strings.HasSuffix(d.Name(), ".cast") {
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
			if rmErr := os.Remove(path); rmErr == nil {
				removed++
			}
		}
		return nil
	})
	if walkErr != nil {
		return removed, fmt.Errorf("cleanup expired casts: walk %s: %w", baseDir, walkErr)
	}

	// 按路径深度倒序尝试清理空目录，绝不删除 baseDir 本身
	sort.Slice(dirs, func(i, j int) bool {
		return len(dirs[i]) > len(dirs[j])
	})
	for _, dir := range dirs {
		_ = os.Remove(dir) // 仅空目录会被删除，非空目录忽略错误
	}

	return removed, nil
}

func isSafeSessionID(id string) bool {
	if id == "" || len(id) > 128 || strings.Contains(id, "..") {
		return false
	}
	for i := range len(id) {
		ch := id[i]
		if (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.' {
			continue
		}
		return false
	}
	return true
}
