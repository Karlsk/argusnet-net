package bastion

import (
	"bufio"
	"encoding/json"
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
	rec, err := NewCastRecorder(baseDir, "sess-001", 120, 36, "NJ-PE-01 (10.0.0.1)", DefaultCastMaxBytes)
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
	rec, err := NewCastRecorder(baseDir, "sess-cap", 80, 24, "cap-test", 256)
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
	_, err := NewCastRecorder(baseDir, "../../etc/passwd", 80, 24, "bad", 1024)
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

	removed, err := CleanupExpiredCasts(baseDir, 90)
	require.NoError(t, err)
	assert.Equal(t, 1, removed)

	_, err = os.Stat(oldFile)
	assert.True(t, os.IsNotExist(err), "expired cast file should be removed")

	_, err = os.Stat(recentFile)
	assert.NoError(t, err, "recent cast file should be preserved")
}
