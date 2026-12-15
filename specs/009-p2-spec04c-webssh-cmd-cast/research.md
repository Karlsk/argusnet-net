# Research & Technical Decisions: `P2_spec_04c` (`V1-1F`)

## 1. Huawei VRPv8 PTY Echo Parsing (`PTYCommandExtractor`)
- Real Huawei CE6881 echo patterns:
  - Tab completion redraw: `"\t\r\n<hw-64>display current-configuration "`
  - Backspace erase: `"\x1b[1D \x1b[1D"` (CSI D cursor left 1 + space overwrite + CSI D cursor left 1)
  - Pager pause & quit: `"  ---- More ----"` → user presses `q` / space / Enter → device outputs `"\x1b[42D...<hw-64>"`
  - History navigation (`↑`): stdin sends `"\x1b[A\r"`, stdout redraws `"<hw-64>display clock"`
- **Decision**: Maintain a stateful single-line virtual buffer (`lineBuf []rune`, `cursor int`, capped at 2048 runes) + cross-chunk ANSI parser (`normal`, `ESC`, `CSI`, `SS3`, `OSC`, `OSC_ESC`) on stdout, plus an ANSI-stripping fallback stdin buffer for non-echo interactive programs.
- **Prompt Stripping Order**:
  1. Huawei user view: `^<[^\s<>]{1,64}>\s*(.*)$`
  2. Huawei system view: `^\[[^\s\[\]]{1,64}\]\s*(.*)$`
  3. Cisco/H3C/Linux generic: `^[^\s]{1,64}[#\$>]\s*(.*)$`
  - Returning `(cmd, hasPrompt)` ensures a bare prompt Enter (`<hw-64>`) is NOT misclassified as missing prompt and never falls back to stale stdin text.
- **Pager Guard**: When `lineBuf` contains `"---- more ----"` or `"--more--"` (case-insensitive), set `inPager = true`. While `inPager == true`, ignore `'q'`, `' '`, and `'\r'`/`'\n'` in `ObserveInput`. Reset `inPager = false` when `\n` clears the line or when `lineBuf` is overwritten and no longer contains a pager marker.

## 2. Atomic Offline Gzip Compression (`CastRecorder`)
- Active sessions write uncompressed JSONL lines directly to `<sessionID>.cast` so crash recovery preserves all prior frames with zero buffering lag.
- On `Close()`: if `gzipOnClose == true`, open `<absPath>`, stream through `gzip.NewWriter` into `<absPath>.gz.tmp` (`0o600`), close `gzip.Writer` & file cleanly, atomically `os.Rename` to `<absPath>.gz`, remove `<absPath>`, and update `r.relPath += ".gz"`. On any failure, clean up `.tmp` and keep original `.cast` + original `r.relPath`.
- `RelPath()` reads `r.relPath` under `r.mu` so concurrent callers / post-`Close()` audit finalizers are race-free.

## 3. Transparent `.cast.gz` / `.cast` Streaming (`DownloadAuditCast`)
- Use `bufio.NewReader(f)` to peek the first 2 bytes (`0x1f, 0x8b`) OR check `strings.HasSuffix(strings.ToLower(safePath), ".gz")`.
- If gzip-encoded, open `gzip.NewReader(br)` BEFORE writing HTTP 200 status so corrupt `.cast.gz` returns clean JSON `500` + `CodeInternalError` (`500001`) with a safe message (never exposing host absolute paths).
- Frontend `asciinema-player` continues fetching `text/plain; charset=utf-8` with zero frontend changes.

## 4. Disk Quota Eviction (`EnforceCastDiskQuota`)
- Scans `baseDir` for `.cast` and `.cast.gz`, ignores `.tmp` in-flight files, sums byte sizes, and when `totalBytes > maxTotalBytes`, sorts by `ModTime ASC` (tie-break by path ASC) and deletes oldest files until `totalBytes <= maxTotalBytes`, then cleans empty date directories bottom-up without ever deleting `baseDir`.
- In `WebSSHHandler`, post-session async quota check uses `h.quotaChecking.CompareAndSwap(false, true)` debounce so burst disconnects never trigger concurrent full-directory walks.
