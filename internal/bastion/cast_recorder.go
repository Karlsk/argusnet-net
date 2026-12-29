package bastion

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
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
	store       *CastStore
	mu          sync.Mutex
	file        *os.File
	absPath     string
	relPath     string
	maxBytes    int64
	written     int64
	capped      bool
	closed      bool
	gzipOnClose bool
	startTime   time.Time
	lastElapsed float64
	nowFn       func() time.Time
}

// NewRecorder 在日期目录下创建录像，并在文件可见前登记保护其原始和压缩路径。
func (s *CastStore) NewRecorder(sessionID string, cols, rows int, title string, maxBytes int64) (*CastRecorder, error) {
	if !isSafeSessionID(sessionID) {
		return nil, fmt.Errorf("cast recorder: invalid sessionID %q", sessionID)
	}
	now := time.Now()
	relPath := now.Format("2006/01/02") + "/" + sessionID + ".cast"
	absPath := filepath.Join(s.baseDir, filepath.FromSlash(relPath))
	if !s.reserve(absPath) {
		return nil, fmt.Errorf("cast recorder: session already active: %w", os.ErrExist)
	}
	rec, err := s.openRecorder(absPath, relPath, now, cols, rows, title, maxBytes)
	if err != nil {
		s.release(absPath)
	}
	return rec, err
}

func (s *CastStore) openRecorder(absPath, relPath string, now time.Time, cols, rows int, title string, maxBytes int64) (*CastRecorder, error) {
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 36
	}
	if maxBytes <= 0 {
		maxBytes = DefaultCastMaxBytes
	}

	f, err := s.create(absPath)
	if err != nil {
		return nil, err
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
		store:     s,
		file:      f,
		absPath:   absPath,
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

// EnableGzipOnClose 控制会话 Close() 时是否将 .cast 原子流式压缩为 .cast.gz。
func (r *CastRecorder) EnableGzipOnClose(enabled bool) {
	r.mu.Lock()
	r.gzipOnClose = enabled
	r.mu.Unlock()
}

// RelPath 返回相对于 baseDir 的 POSIX 风格路径（YYYY/MM/DD/<session_id>.cast 或 .cast.gz）。
func (r *CastRecorder) RelPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.relPath
}

// Capped 返回当前录像是否已触达体积上限或因写入错误停止录屏。
func (r *CastRecorder) Capped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.capped
}

// Close 安全刷盘并关闭底层录像文件（幂等）。
// 若启用了 Gzip 离线压缩，关闭后原子压缩为 .cast.gz 并删除原明文文件；压缩失败时保留仍存在的原文件。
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
	// defer 在此捕获压缩前的原始路径。
	defer r.store.release(r.absPath)
	err := r.file.Close()
	r.file = nil
	if err != nil {
		return err
	}

	if !r.gzipOnClose {
		r.checkSource()
		return nil
	}
	gzAbs, gzErr := compressCastFileGzip(r.absPath)
	if gzErr != nil {
		if !r.checkSource() {
			return nil
		}
		slog.Warn("cast recorder: gzip compression failed, keeping original .cast",
			"rel_path", r.relPath,
			"error", gzErr,
		)
		return nil
	}
	r.absPath = gzAbs
	r.relPath += ".gz"
	return nil
}

func (r *CastRecorder) checkSource() bool {
	if _, err := os.Stat(r.absPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			slog.Error("cast recorder: recording lost, source missing", "rel_path", r.relPath, "error", err)
		} else {
			slog.Error("cast recorder: cannot verify source", "rel_path", r.relPath, "error", err)
		}
		return false
	}
	return true
}

func compressCastFileGzip(srcPath string) (string, error) {
	src, err := os.Open(srcPath) //nolint:gosec // srcPath 由 NewRecorder 严格校验后生成
	if err != nil {
		return "", fmt.Errorf("open source cast: %w", err)
	}
	defer func() { _ = src.Close() }()

	gzPath := srcPath + ".gz"
	tmpPath := gzPath + ".tmp"
	tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // 同目录安全临时文件
	if err != nil {
		return "", fmt.Errorf("create temp gzip file: %w", err)
	}

	cleanupTmp := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}

	gzWriter := gzip.NewWriter(tmpFile)
	if _, err := io.Copy(gzWriter, src); err != nil {
		_ = gzWriter.Close()
		cleanupTmp()
		return "", fmt.Errorf("compress cast stream: %w", err)
	}
	if err := gzWriter.Close(); err != nil {
		cleanupTmp()
		return "", fmt.Errorf("finalize gzip stream: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close temp gzip file: %w", err)
	}
	_ = src.Close()

	if err := os.Rename(tmpPath, gzPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("atomic rename gzip cast: %w", err)
	}
	if rmErr := os.Remove(srcPath); rmErr != nil && !os.IsNotExist(rmErr) {
		slog.Warn("cast recorder: remove original .cast after gzip failed", "error", rmErr)
	}
	return gzPath, nil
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
