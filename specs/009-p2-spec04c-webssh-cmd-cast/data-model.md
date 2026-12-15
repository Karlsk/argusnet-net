# Data Model & Config Impact: `P2_spec_04c` (`V1-1F`)

## 1. Database Schema
- **Zero new migrations**. Reuses `000023_ssh_exec_audits`:
  - `ssh_exec_audits.cast_file_path`: stores relative safe path `YYYY/MM/DD/<session_id>.cast.gz` (when `cast_compress_gzip=true`) or legacy `YYYY/MM/DD/<session_id>.cast` (when `cast_compress_gzip=false` or compression fallback).
  - `ssh_exec_audits.command_text`: stores newline-separated commands from `PTYCommandExtractor.Summary()` (capped at `16KB`).

## 2. Configuration (`internal/config/config.go` `BastionConfig`)
| Field | YAML Key (`mapstructure`) | Default | Env Override | Semantics |
|---|---|---|---|---|
| `CastCompressGzip` | `cast_compress_gzip` | `true` | — | Whether `CastRecorder.Close()` atomically compresses `.cast` into `.cast.gz` |
| `CastMaxTotalMB` | `cast_max_total_mb` | `5120` | `BASTION_CAST_MAX_TOTAL_MB` | Total disk quota in MiB for `cast_dir`; `<= 0` disables quota eviction |

## 3. In-Memory State (`PTYCommandExtractor`)
- Protected by `sync.Mutex`:
  - `lineBuf []rune`, `cursor int` (max 2048 runes): virtual current terminal line reconstructed from `stdout`
  - `outEscState`, `csiBuf`: cross-chunk ANSI/CSI/SS3/OSC parser state for `stdout`
  - `stdinBuf []rune`, `inEscState`: ANSI-stripped fallback input line for non-echo interactive prompts
  - `maskNextLine bool`: set on `password:`/`passphrase:`/`enter old password`/`new password`, cleared on Enter / Ctrl+C / Ctrl+U
  - `inPager bool`: set on `---- more ----`/`--more--`, cleared on line clear / overwrite
  - `lines []string`, `totalBytes int`, `maxSummaryBytes int` (default 16384)
