package bastion

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	defaultMaxSummaryBytes = 16 * 1024
	maxVirtualLineRunes    = 2048
	maxFallbackStdinRunes  = 1024
	maxCSIBufBytes         = 64
)

const (
	ansiStateNormal = iota
	ansiStateEsc
	ansiStateCSI
	ansiStateSS3
	ansiStateOSC
	ansiStateOSCEsc
)

var (
	huaweiUserPromptRe = regexp.MustCompile(`^<[^\s<>]{1,64}>\s*(.*)$`)
	huaweiSysPromptRe  = regexp.MustCompile(`^\[[^\s\[\]]{1,64}\]\s*(.*)$`)
	genericCLIPromptRe = regexp.MustCompile(`^[^\s]{1,64}[#$>]\s*(.*)$`)
)

// PTYCommandExtractor 基于设备 stdout 虚拟单行缓冲与 stdin 回车事件精准提取 WebSSH 执行命令。
// 支持华为 VRPv8 Tab 补全重绘、\x1b[1D \x1b[1D 退格、---- More ---- 翻页屏蔽、↑ 历史命令还原及密码行严格脱敏。
// 线程安全：ObserveOutput（SSH 读协程）与 ObserveInput（WS 读协程）可安全并发调用。
type PTYCommandExtractor struct {
	mu              sync.Mutex
	maxSummaryBytes int

	// stdout 虚拟单行缓冲及跨帧 ANSI 状态机
	lineBuf     []rune
	cursor      int
	outEscState int
	csiBuf      []byte

	// stdin 兜底缓冲（仅用于无已知提示符的非回显交互）及 ANSI 状态机
	stdinBuf   []rune
	inEscState int

	maskNextLine bool
	inPager      bool
	lines        []string
	totalBytes   int
}

// NewPTYCommandExtractor 创建 PTY 命令提取器；maxSummaryBytes <= 0 时默认使用 16KB 上限。
func NewPTYCommandExtractor(maxSummaryBytes int) *PTYCommandExtractor {
	if maxSummaryBytes <= 0 {
		maxSummaryBytes = defaultMaxSummaryBytes
	}
	return &PTYCommandExtractor{
		maxSummaryBytes: maxSummaryBytes,
	}
}

// ObserveOutput 消费设备 stdout 回显分片，维护当前虚拟单行内容并识别敏感提示与分页状态。
func (e *PTYCommandExtractor) ObserveOutput(chunk string) {
	if chunk == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	for _, r := range chunk {
		if e.outEscState != ansiStateNormal {
			e.consumeOutputEscape(r)
			continue
		}

		switch r {
		case 0x1b:
			e.outEscState = ansiStateEsc
		case '\r':
			e.cursor = 0
		case '\n':
			e.lineBuf = e.lineBuf[:0]
			e.cursor = 0
			e.inPager = false
		case '\b':
			if e.cursor > 0 {
				e.cursor--
			}
		default:
			if r >= 0x20 {
				if e.cursor < len(e.lineBuf) {
					e.lineBuf[e.cursor] = r
					e.cursor++
				} else if len(e.lineBuf) < maxVirtualLineRunes {
					e.lineBuf = append(e.lineBuf, r)
					e.cursor++
				}
			}
		}
	}

	e.refreshLineFlagsLocked()
}

// ObserveInput 消费客户端 WebSocket 键盘输入；在用户回车时结合 stdout 虚拟行精准提交命令。
func (e *PTYCommandExtractor) ObserveInput(data string) {
	if data == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	for _, r := range data {
		if e.inEscState != ansiStateNormal {
			e.consumeInputEscape(r)
			continue
		}

		if r == 0x1b {
			e.inEscState = ansiStateEsc
			continue
		}

		// 翻页暂停状态下忽略空格、q/Q 与回车（单行翻页步进），绝不产生伪命令或前缀粘连
		if e.inPager {
			if r == 'q' || r == 'Q' || r == ' ' || r == '\r' || r == '\n' {
				continue
			}
		}

		switch r {
		case 0x03, 0x15: // Ctrl+C / Ctrl+U 清空当前未提交输入行
			e.stdinBuf = e.stdinBuf[:0]
			e.maskNextLine = false
		case '\r', '\n':
			e.commitLineLocked()
		case '\b', 0x7f:
			if len(e.stdinBuf) > 0 {
				e.stdinBuf = e.stdinBuf[:len(e.stdinBuf)-1]
			}
		default:
			if r >= 0x20 && len(e.stdinBuf) < maxFallbackStdinRunes {
				e.stdinBuf = append(e.stdinBuf, r)
			}
		}
	}
}

// Summary 返回以换行符拼接的已提取命令摘要。
func (e *PTYCommandExtractor) Summary() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Join(e.lines, "\n")
}

func (e *PTYCommandExtractor) consumeOutputEscape(r rune) {
	switch e.outEscState {
	case ansiStateEsc:
		switch r {
		case '[':
			e.outEscState = ansiStateCSI
			e.csiBuf = e.csiBuf[:0]
		case 'O':
			e.outEscState = ansiStateSS3
		case ']':
			e.outEscState = ansiStateOSC
		default:
			e.outEscState = ansiStateNormal
		}
	case ansiStateCSI:
		if r >= 0x40 && r <= 0x7e {
			e.applyCSILocked(r, string(e.csiBuf))
			e.csiBuf = e.csiBuf[:0]
			e.outEscState = ansiStateNormal
		} else if r < 0x20 {
			e.csiBuf = e.csiBuf[:0]
			e.outEscState = ansiStateNormal
		} else if len(e.csiBuf) < maxCSIBufBytes {
			e.csiBuf = append(e.csiBuf, byte(r))
		}
	case ansiStateSS3:
		e.outEscState = ansiStateNormal
	case ansiStateOSC:
		switch r {
		case 0x07: // BEL 终止 OSC
			e.outEscState = ansiStateNormal
		case 0x1b:
			e.outEscState = ansiStateOSCEsc
		}
	case ansiStateOSCEsc:
		if r == '\\' || r == 0x07 {
			e.outEscState = ansiStateNormal
		} else {
			e.outEscState = ansiStateOSC
		}
	}
}

func (e *PTYCommandExtractor) consumeInputEscape(r rune) {
	switch e.inEscState {
	case ansiStateEsc:
		switch r {
		case '[':
			e.inEscState = ansiStateCSI
		case 'O':
			e.inEscState = ansiStateSS3
		default:
			e.inEscState = ansiStateNormal
		}
	case ansiStateCSI:
		if (r >= 0x40 && r <= 0x7e) || r < 0x20 {
			e.inEscState = ansiStateNormal
		}
	case ansiStateSS3:
		e.inEscState = ansiStateNormal
	}
}

func (e *PTYCommandExtractor) applyCSILocked(finalByte rune, params string) {
	switch finalByte {
	case 'D': // Cursor Left: \x1b[<n>D
		n := parseFirstCSIParam(params, 1)
		e.cursor -= n
		if e.cursor < 0 {
			e.cursor = 0
		}
	case 'C': // Cursor Right: \x1b[<n>C
		n := parseFirstCSIParam(params, 1)
		e.cursor += n
		if e.cursor > len(e.lineBuf) {
			e.cursor = len(e.lineBuf)
		}
	case 'K': // Erase in Line: \x1b[K / \x1b[0K / \x1b[1K / \x1b[2K
		mode := parseFirstCSIParam(params, 0)
		switch mode {
		case 0:
			if e.cursor <= len(e.lineBuf) {
				e.lineBuf = e.lineBuf[:e.cursor]
			}
		case 1:
			limit := e.cursor
			if limit > len(e.lineBuf) {
				limit = len(e.lineBuf)
			}
			for i := range limit {
				e.lineBuf[i] = ' '
			}
		case 2:
			e.lineBuf = e.lineBuf[:0]
			e.cursor = 0
		}
	}
}

func (e *PTYCommandExtractor) refreshLineFlagsLocked() {
	lower := strings.ToLower(string(e.lineBuf))
	if strings.Contains(lower, "password:") ||
		strings.Contains(lower, "passphrase:") ||
		strings.Contains(lower, "enter old password") ||
		strings.Contains(lower, "new password") {
		e.maskNextLine = true
		e.stdinBuf = e.stdinBuf[:0]
	}

	e.inPager = strings.Contains(lower, "---- more ----") || strings.Contains(lower, "--more--")
}

func (e *PTYCommandExtractor) commitLineLocked() {
	if e.maskNextLine {
		e.maskNextLine = false
		e.stdinBuf = e.stdinBuf[:0]
		e.lineBuf = e.lineBuf[:0]
		e.cursor = 0
		return
	}

	stdoutLine := strings.TrimSpace(string(e.lineBuf))
	if cmd, hasPrompt := stripCLIPrompt(stdoutLine); hasPrompt && cmd != "" {
		e.appendCommandLocked(cmd)
	} else if fallback := strings.TrimSpace(string(e.stdinBuf)); fallback != "" {
		// 支持“一键粘贴至终端”等单帧批量输入（stdin 在 stdout 回显前已携 \r 到达）及无提示符非回显交互
		e.appendCommandLocked(fallback)
	}

	e.stdinBuf = e.stdinBuf[:0]
	e.lineBuf = e.lineBuf[:0]
	e.cursor = 0
}

func (e *PTYCommandExtractor) appendCommandLocked(cmd string) {
	added := len(cmd)
	if len(e.lines) > 0 {
		added++ // 换行分隔符
	}
	if e.totalBytes+added > e.maxSummaryBytes {
		return
	}
	e.lines = append(e.lines, cmd)
	e.totalBytes += added
}

func parseFirstCSIParam(params string, def int) int {
	trimmed := strings.TrimLeft(params, "?>=!")
	if trimmed == "" {
		return def
	}
	if idx := strings.IndexByte(trimmed, ';'); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil || v < 0 {
		return def
	}
	return v
}

func stripCLIPrompt(line string) (string, bool) {
	if line == "" {
		return "", false
	}
	if m := huaweiUserPromptRe.FindStringSubmatch(line); m != nil {
		return strings.TrimSpace(m[1]), true
	}
	if m := huaweiSysPromptRe.FindStringSubmatch(line); m != nil {
		return strings.TrimSpace(m[1]), true
	}
	if m := genericCLIPromptRe.FindStringSubmatch(line); m != nil {
		return strings.TrimSpace(m[1]), true
	}
	return "", false
}
