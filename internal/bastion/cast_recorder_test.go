package bastion

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCastRecorder_ValidAsciinemaV2AndMonotonicTimestamps(t *testing.T) {
	baseDir := t.TempDir()
	rec, err := NewCastStore(baseDir).NewRecorder("sess-001", 120, 36, "NJ-PE-01 (10.0.0.1)", DefaultCastMaxBytes)
	require.NoError(t, err)

	rel := rec.RelPath()
	todayPrefix := time.Now().Format("2006/01/02") + "/"
	assert.True(t, strings.HasPrefix(rel, todayPrefix), "expected daily path %s, got %s", todayPrefix, rel)
	assert.True(t, strings.HasSuffix(rel, "/sess-001.cast"))

	rec.WriteOutput("<NJ-PE-01>")
	time.Sleep(5 * time.Millisecond)
	rec.WriteOutput("display version\r\n")
	time.Sleep(5 * time.Millisecond)
	rec.WriteOutput("Huawei Versatile Routing Platform Software\r\n")
	require.NoError(t, rec.Close())
	// 幂等 Close
	require.NoError(t, rec.Close())
	assert.False(t, rec.Capped())

	fullPath := filepath.Join(baseDir, filepath.FromSlash(rel))
	f, err := os.Open(fullPath)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	require.True(t, scanner.Scan(), "must contain header line")
	var header struct {
		Version   int               `json:"version"`
		Width     int               `json:"width"`
		Height    int               `json:"height"`
		Timestamp int64             `json:"timestamp"`
		Title     string            `json:"title"`
		Env       map[string]string `json:"env"`
	}
	require.NoError(t, json.Unmarshal(scanner.Bytes(), &header))
	assert.Equal(t, 2, header.Version)
	assert.Equal(t, 120, header.Width)
	assert.Equal(t, 36, header.Height)
	assert.Equal(t, "NJ-PE-01 (10.0.0.1)", header.Title)
	assert.Equal(t, "xterm-256color", header.Env["TERM"])
	assert.Greater(t, header.Timestamp, int64(0))

	prevTs := -1.0
	var chunks []string
	for scanner.Scan() {
		var frame []any
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &frame))
		require.Len(t, frame, 3)
		ts, ok := frame[0].(float64)
		require.True(t, ok)
		assert.GreaterOrEqual(t, ts, prevTs, "timestamps must be monotonically non-decreasing")
		prevTs = ts
		assert.Equal(t, "o", frame[1])
		chunk, ok := frame[2].(string)
		require.True(t, ok)
		chunks = append(chunks, chunk)
	}
	require.NoError(t, scanner.Err())
	assert.Equal(t, []string{"<NJ-PE-01>", "display version\r\n", "Huawei Versatile Routing Platform Software\r\n"}, chunks)
}

func TestCastRecorder_MaxBytesStopWritingGracefully(t *testing.T) {
	baseDir := t.TempDir()
	// 设极小上限（256 字节）验证超限止写且文件保持合法 JSONL
	rec, err := NewCastStore(baseDir).NewRecorder("sess-cap", 80, 24, "cap-test", 256)
	require.NoError(t, err)

	for range 20 {
		rec.WriteOutput(strings.Repeat("A", 40) + "\r\n")
	}
	assert.True(t, rec.Capped(), "recorder must report capped once maxBytes exceeded")
	require.NoError(t, rec.Close())

	fullPath := filepath.Join(baseDir, filepath.FromSlash(rec.RelPath()))
	data, err := os.ReadFile(fullPath)
	require.NoError(t, err)
	assert.LessOrEqual(t, int64(len(data)), int64(256), "file size must never exceed maxBytes")

	// 每一行仍须是完整合法 JSON
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.GreaterOrEqual(t, len(lines), 1)
	for i, line := range lines {
		var raw any
		require.NoError(t, json.Unmarshal([]byte(line), &raw), "line %d must be valid json", i)
	}
}

func TestCastRecorder_InvalidSessionIDRejected(t *testing.T) {
	baseDir := t.TempDir()
	_, err := NewCastStore(baseDir).NewRecorder("../../etc/passwd", 80, 24, "bad", 1024)
	assert.Error(t, err)
}

func TestCleanupExpiredCasts(t *testing.T) {
	baseDir := t.TempDir()
	now := time.Now()
	oldDate := now.AddDate(0, 0, -100).Format("2006/01/02")
	recentDate := now.AddDate(0, 0, -5).Format("2006/01/02")

	oldDir := filepath.Join(baseDir, filepath.FromSlash(oldDate))
	recentDir := filepath.Join(baseDir, filepath.FromSlash(recentDate))
	require.NoError(t, os.MkdirAll(oldDir, 0o750))
	require.NoError(t, os.MkdirAll(recentDir, 0o750))

	oldFile := filepath.Join(oldDir, "expired.cast")
	recentFile := filepath.Join(recentDir, "active.cast")
	require.NoError(t, os.WriteFile(oldFile, []byte(`{"version":2}`+"\n"), 0o600))
	require.NoError(t, os.WriteFile(recentFile, []byte(`{"version":2}`+"\n"), 0o600))

	removed, err := NewCastStore(baseDir).CleanupExpiredCasts(90)
	require.NoError(t, err)
	assert.Equal(t, 1, removed)

	_, err = os.Stat(oldFile)
	assert.True(t, os.IsNotExist(err), "expired cast file should be removed")

	_, err = os.Stat(recentFile)
	assert.NoError(t, err, "recent cast file should be preserved")
}

func TestCastRecorder_GzipOnClose_AtomicityAndIntegrity(t *testing.T) {
	baseDir := t.TempDir()
	rec, err := NewCastStore(baseDir).NewRecorder("sess-gz-01", 120, 36, "hw-64 (10.0.0.1)", DefaultCastMaxBytes)
	require.NoError(t, err)
	rec.EnableGzipOnClose(true)

	origRel := rec.RelPath()
	assert.True(t, strings.HasSuffix(origRel, ".cast"))

	for i := range 80 {
		rec.WriteOutput(strings.Repeat("display current-configuration line ", 4) + string(rune('A'+(i%26))) + "\r\n")
	}

	origAbs := filepath.Join(baseDir, filepath.FromSlash(origRel))
	origStat, err := os.Stat(origAbs)
	require.NoError(t, err)
	origSize := origStat.Size()

	require.NoError(t, rec.Close())
	// 幂等 Close 不应重复报错或改变路径
	require.NoError(t, rec.Close())

	finalRel := rec.RelPath()
	assert.Equal(t, origRel+".gz", finalRel)

	// 原明文 .cast 必须已清理
	_, err = os.Stat(origAbs)
	assert.True(t, os.IsNotExist(err), "original .cast file should be removed after gzip")

	gzAbs := filepath.Join(baseDir, filepath.FromSlash(finalRel))
	gzStat, err := os.Stat(gzAbs)
	require.NoError(t, err)
	assert.Less(t, gzStat.Size(), origSize/2, "gzipped cast should be significantly smaller than raw text")

	// 解压后校验合法 Asciinema v2 Header 与完整内容
	f, err := os.Open(gzAbs)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	gzr, err := gzip.NewReader(f)
	require.NoError(t, err)
	defer func() { _ = gzr.Close() }()

	plainBytes, err := io.ReadAll(gzr)
	require.NoError(t, err)
	assert.Equal(t, origSize, int64(len(plainBytes)), "decompressed size must match original cast exactly")
	assert.Contains(t, string(plainBytes), `"version":2`)
	assert.Contains(t, string(plainBytes), "display current-configuration line")
}

func TestCleanupExpiredCasts_IncludesGzippedFiles(t *testing.T) {
	baseDir := t.TempDir()
	now := time.Now()
	oldDir := filepath.Join(baseDir, filepath.FromSlash(now.AddDate(0, 0, -95).Format("2006/01/02")))
	recentDir := filepath.Join(baseDir, filepath.FromSlash(now.AddDate(0, 0, -2).Format("2006/01/02")))
	require.NoError(t, os.MkdirAll(oldDir, 0o750))
	require.NoError(t, os.MkdirAll(recentDir, 0o750))

	oldGz := filepath.Join(oldDir, "expired.cast.gz")
	recentGz := filepath.Join(recentDir, "active.cast.gz")
	require.NoError(t, os.WriteFile(oldGz, []byte("gz-old"), 0o600))
	require.NoError(t, os.WriteFile(recentGz, []byte("gz-new"), 0o600))

	removed, err := NewCastStore(baseDir).CleanupExpiredCasts(90)
	require.NoError(t, err)
	assert.Equal(t, 1, removed)

	_, err = os.Stat(oldGz)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(recentGz)
	assert.NoError(t, err)
}

func TestEnforceCastDiskQuota_OldestFirstAndEmptyDirCleanup(t *testing.T) {
	baseDir := t.TempDir()
	dir1 := filepath.Join(baseDir, "2026", "01", "01")
	dir2 := filepath.Join(baseDir, "2026", "01", "02")
	dir3 := filepath.Join(baseDir, "2026", "01", "03")
	require.NoError(t, os.MkdirAll(dir1, 0o750))
	require.NoError(t, os.MkdirAll(dir2, 0o750))
	require.NoError(t, os.MkdirAll(dir3, 0o750))

	f1 := filepath.Join(dir1, "oldest.cast")
	f2 := filepath.Join(dir2, "middle.cast.gz")
	f3 := filepath.Join(dir3, "newest.cast.gz")
	payload := make([]byte, 1024)
	require.NoError(t, os.WriteFile(f1, payload, 0o600))
	require.NoError(t, os.WriteFile(f2, payload, 0o600))
	require.NoError(t, os.WriteFile(f3, payload, 0o600))

	now := time.Now()
	require.NoError(t, os.Chtimes(f1, now.Add(-3*time.Hour), now.Add(-3*time.Hour)))
	require.NoError(t, os.Chtimes(f2, now.Add(-2*time.Hour), now.Add(-2*time.Hour)))
	require.NoError(t, os.Chtimes(f3, now.Add(-1*time.Hour), now.Add(-1*time.Hour)))

	// 配额 <= 0 不淘汰
	rem0, freed0, err := NewCastStore(baseDir).EnforceCastDiskQuota(0)
	require.NoError(t, err)
	assert.Equal(t, 0, rem0)
	assert.Equal(t, int64(0), freed0)

	// 配额 1500 字节（当前 3072 字节）-> 必须按 ModTime 依次删除 oldest.cast 与 middle.cast.gz，保留 newest.cast.gz
	removed, freed, err := NewCastStore(baseDir).EnforceCastDiskQuota(1500)
	require.NoError(t, err)
	assert.Equal(t, 2, removed)
	assert.Equal(t, int64(2048), freed)

	_, err = os.Stat(f1)
	assert.True(t, os.IsNotExist(err), "oldest cast must be evicted")
	_, err = os.Stat(f2)
	assert.True(t, os.IsNotExist(err), "middle cast must be evicted")
	_, err = os.Stat(f3)
	assert.NoError(t, err, "newest cast must be retained")

	// 已清空的日期目录被回收，baseDir 本身保留
	_, err = os.Stat(dir1)
	assert.True(t, os.IsNotExist(err), "empty evicted date dir should be removed")
	_, err = os.Stat(baseDir)
	assert.NoError(t, err, "baseDir itself must never be removed")

	// 不存在的目录与配额充足场景均返回 0, 0, nil
	remMissing, freedMissing, err := NewCastStore(filepath.Join(baseDir, "missing")).EnforceCastDiskQuota(1024)
	require.NoError(t, err)
	assert.Equal(t, 0, remMissing)
	assert.Equal(t, int64(0), freedMissing)

	remUnder, freedUnder, err := NewCastStore(baseDir).EnforceCastDiskQuota(1024 * 1024)
	require.NoError(t, err)
	assert.Equal(t, 0, remUnder)
	assert.Equal(t, int64(0), freedUnder)
}

func TestCastRecorder_GzipFailureKeepsOriginalRelPath(t *testing.T) {
	baseDir := t.TempDir()
	rec, err := NewCastStore(baseDir).NewRecorder("sess-gz-fail", 80, 24, "fail-fallback", DefaultCastMaxBytes)
	require.NoError(t, err)
	rec.EnableGzipOnClose(true)

	origRel := rec.RelPath()
	// 故意删除源文件模拟压缩失败，验证 Close() 安全回退不报错且 RelPath 保持原 .cast
	require.NoError(t, os.Remove(filepath.Join(baseDir, filepath.FromSlash(origRel))))
	require.NoError(t, rec.Close())
	assert.Equal(t, origRel, rec.RelPath())
}
