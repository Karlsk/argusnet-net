# Frozen Contract: WebSSH Audit Enhancement (`P2_spec_04c`, PR `V1-1F`)

## 1. Exported Go Symbols (`internal/bastion`)

```go
// internal/bastion/cmd_extractor.go
type PTYCommandExtractor struct { ... }

func NewPTYCommandExtractor(maxSummaryBytes int) *PTYCommandExtractor
func (e *PTYCommandExtractor) ObserveOutput(chunk string)
func (e *PTYCommandExtractor) ObserveInput(data string)
func (e *PTYCommandExtractor) Summary() string

// internal/bastion/cast_recorder.go
func (r *CastRecorder) EnableGzipOnClose(enabled bool)
func EnforceCastDiskQuota(baseDir string, maxTotalBytes int64) (removed int, freedBytes int64, err error)
// Existing NewCastRecorder signature preserved 100% backward-compatible.
// CleanupExpiredCasts updated to handle both .cast and .cast.gz.
```

## 2. Config Contract (`internal/config/config.go`)

```go
type BastionConfig struct {
    ...
    CastCompressGzip bool `mapstructure:"cast_compress_gzip"` // default true
    CastMaxTotalMB   int  `mapstructure:"cast_max_total_mb"`  // default 5120, env BASTION_CAST_MAX_TOTAL_MB
}
```

## 3. HTTP Streaming Contract (`GET /api/v1/bastion/audits/:id/cast`)

- Transparently detects `.cast.gz` suffix or Gzip magic bytes (`0x1f 0x8b`) and decompresses via `gzip.NewReader` into `Content-Type: text/plain; charset=utf-8` Asciinema v2 stream.
- Streams legacy uncompressed `.cast` directly via `io.Copy`.
- Error codes unchanged:
  - `403063` (`CodeBastionCastPathForbidden`): path traversal / symlink escape blocked
  - `404063` (`CodeBastionCastNotFound`): missing or evicted cast file
  - `500001` (`CodeInternalError`): corrupt `.cast.gz` gzip reader error (never exposes host absolute path)
- Audit finalization ordering: `recorder.Close()` MUST execute BEFORE reading `recorder.RelPath()` for `UpdateAudit`.
