package bastion

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	// DefaultMaxCleanOutputBytes 非高频纯文本 CLI 回显的默认上限（8KB）。
	DefaultMaxCleanOutputBytes = 8192
	truncateHeadLines          = 80
	truncateTailLines          = 40
)

var (
	ansiEscapeRe   = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[@-Z\\-_]`)
	userPromptLine = regexp.MustCompile(`^\s*<[^<>\r\n]+>\s*$`)
	moreMarkerRe   = regexp.MustCompile(`(?i)-{2,}\s*More\s*-{2,}`)
)

// CleanAndTruncateOutput 剥离 ANSI 控制符、命令回显首行、尾部提示符 <sysname> 及残留分页标记，
// 并在超出 maxBytes（默认 8192）时执行智能头尾截断（前 80 行 + 省略提示 + 后 40 行）。
func CleanAndTruncateOutput(raw, command string, maxBytes int) (cleaned string, totalLines int, truncated bool) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCleanOutputBytes
	}

	// 1. 剥离 ANSI 控制序列、\r 与退格符
	s := ansiEscapeRe.ReplaceAllString(raw, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x08", "")
	s = moreMarkerRe.ReplaceAllString(s, "")

	rawLines := strings.Split(s, "\n")
	normCmd := strings.TrimSpace(command)

	// 2. 剥离首部空行、命令回显首行（含 "<sysname> <cmd>" 形式）
	start := 0
	for start < len(rawLines) && strings.TrimSpace(rawLines[start]) == "" {
		start++
	}
	if start < len(rawLines) && normCmd != "" {
		first := strings.TrimSpace(rawLines[start])
		if first == normCmd ||
			(strings.HasPrefix(first, "<") && strings.HasSuffix(first, normCmd)) ||
			strings.HasPrefix(first, "<") && strings.Contains(first, ">") && strings.TrimSpace(first[strings.Index(first, ">")+1:]) == normCmd {
			start++
		}
	}

	// 3. 剥离尾部空行与用户视图提示符 <sysname>
	end := len(rawLines)
	for end > start {
		line := strings.TrimSpace(rawLines[end-1])
		if line == "" || userPromptLine.MatchString(line) {
			end--
			continue
		}
		break
	}

	lines := rawLines[start:end]
	// 去除前导空行（剥离命令回显后可能出现）
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}

	totalLines = len(lines)
	joined := strings.Join(lines, "\n")
	if len(joined) <= maxBytes {
		return joined, totalLines, false
	}

	// 4. 智能头尾截断：优先保留前 80 行 + 省略提示 + 后 40 行
	if totalLines > truncateHeadLines+truncateTailLines {
		omitted := totalLines - truncateHeadLines - truncateTailLines
		notice := fmt.Sprintf("\n... [omitted %d lines, total %d lines; narrow output with '| include <keyword>' or fetch full raw output by audit_id] ...\n", omitted, totalLines)
		head := strings.Join(lines[:truncateHeadLines], "\n")
		tail := strings.Join(lines[totalLines-truncateTailLines:], "\n")
		combined := head + notice + tail
		if len(combined) <= maxBytes {
			return combined, totalLines, true
		}
		joined = combined
	}

	// 5. 超长单行兜底按字节头尾截断，确保最终输出严格不超过 maxBytes
	const byteNotice = "\n... [truncated due to 8KB output limit] ...\n"
	if maxBytes <= len(byteNotice)+16 {
		return joined[:maxBytes], totalLines, true
	}
	budget := maxBytes - len(byteNotice)
	headBytes := (budget * 2) / 3
	tailBytes := budget - headBytes
	return joined[:headBytes] + byteNotice + joined[len(joined)-tailBytes:], totalLines, true
}
