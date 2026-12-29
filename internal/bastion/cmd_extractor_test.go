package bastion

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// wantDefaultSummaryBytes 是 Spec 04c 冻结的 WebSSH 命令摘要上限（16KB）。
// 这里写字面值而不引用 repository.MaxAuditCmdTextBytes：常量被改动时这些用例必须报警。
const wantDefaultSummaryBytes = 16 * 1024

// hashSummary 返回摘要的 SHA-256 十六进制值：比对 16KB 摘要时失败信息不会打印原文。
func hashSummary(summary string) string {
	sum := sha256.Sum256([]byte(summary))
	return hex.EncodeToString(sum[:])
}

// wantTruncationMarker 是摘要超出上限后追加在末尾的标识行（会落库并展示，格式不可随意变动）。
func wantTruncationMarker(dropped int) string {
	return fmt.Sprintf("... [%d more command(s) not recorded: summary limit reached]", dropped)
}

// buildSummaryLines 生成以换行符拼接后恰好 totalBytes 字节的命令列表。
func buildSummaryLines(totalBytes int) []string {
	var lines []string
	used := 0 // 已占用字节数，含每条命令后面的换行符
	for i := 0; ; i++ {
		line := fmt.Sprintf("display interface GigabitEthernet0/0/%d", i)
		if used+len(line) > totalBytes {
			break
		}
		lines = append(lines, line)
		used += len(line) + 1
	}
	if pad := totalBytes - (used - 1); pad > 0 {
		lines[len(lines)-1] += strings.Repeat("x", pad)
	}
	return lines
}

// feedCommands 经 stdin 回车事件依次提交命令。
func feedCommands(ext *PTYCommandExtractor, lines []string) {
	for _, line := range lines {
		ext.ObserveInput(line + "\r")
	}
}

// wantKeptWithinLimit 按「保留最前面的完整命令，末尾标识计入上限」规则返回应保留的命令条数。
func wantKeptWithinLimit(lines []string, limit int) int {
	kept := 0
	for kept < len(lines) {
		if len(strings.Join(lines[:kept+1], "\n"))+1+len(wantTruncationMarker(len(lines)-kept-1)) > limit {
			break
		}
		kept++
	}
	return kept
}

func TestPTYCommandExtractor_HuaweiCE6881_TabBackspaceMoreAndNextCmd(t *testing.T) {
	ext := NewPTYCommandExtractor(0)

	// 1. 初始欢迎语与用户视图提示符
	ext.ObserveOutput("Info: The max number of VTY users is 5.\r\n<hw-64>")

	// 2. 用户输入 disx<Backspace><Tab>cu<Tab><Enter>
	// 华为 CE6881 对退格回显 "\x1b[1D \x1b[1D"，对 Tab 补全重绘当前行
	ext.ObserveInput("disx")
	ext.ObserveOutput("disx")
	ext.ObserveInput("\x7f")
	ext.ObserveOutput("\x1b[1D \x1b[1D")
	ext.ObserveInput("\t")
	ext.ObserveOutput("\t\r\n<hw-64>display ")
	ext.ObserveInput("cu\t")
	ext.ObserveOutput("cu\t\r\n<hw-64>display current-configuration ")
	ext.ObserveInput("\r")

	// 3. 设备输出配置并触发 ---- More ---- 翻页
	ext.ObserveOutput("\r\n#!\r\nsysname hw-64\r\n  ---- More ----")

	// 用户在翻页状态按空格、回车、最后按 q 退出翻页（均不得产生伪命令或粘连）
	ext.ObserveInput(" ")
	ext.ObserveOutput("\x1b[42D                                          \x1b[42D\r\ninterface GE1/0/1\r\n  ---- More ----")
	ext.ObserveInput("\r")
	ext.ObserveOutput("\x1b[42D                                          \x1b[42D\r\n undo shutdown\r\n  ---- More ----")
	ext.ObserveInput("q")
	ext.ObserveOutput("\x1b[42D                                          \x1b[42D\r\n<hw-64>")

	// 4. 退出翻页后再执行下一条 Tab 补全命令：dis<Tab>ip inter<Tab>b<Tab><Enter>
	ext.ObserveInput("dis\t")
	ext.ObserveOutput("dis\t\r\n<hw-64>display ")
	ext.ObserveInput("ip inter\t")
	ext.ObserveOutput("ip inter\t\r\n<hw-64>display ip interface ")
	ext.ObserveInput("b\t")
	ext.ObserveOutput("b\t\r\n<hw-64>display ip interface brief ")
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\nInterface IP Address/Mask Physical Protocol\r\n<hw-64>")

	assert.Equal(t, "display current-configuration\ndisplay ip interface brief", ext.Summary())
	assert.NotContains(t, ext.Summary(), "discu")
	assert.NotContains(t, ext.Summary(), "qdisip")
}

func TestPTYCommandExtractor_HistoryArrowCursorEditAndMultiPrompts(t *testing.T) {
	ext := NewPTYCommandExtractor(0)

	// 1. 方向键 ↑ 调出历史命令（stdin 仅发 \x1b[A\r，无命令文本）
	ext.ObserveOutput("<hw-64>")
	ext.ObserveInput("\x1b[A")
	ext.ObserveOutput("display clock")
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\n2026-12-15 17:00:00\r\n<hw-64>")

	// 2. 空回车不得产生记录
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\n<hw-64>")

	// 2.5 一键粘贴（单帧 "display version\r" 在 stdout 回显前抵达，stdout 仍停留在裸提示符 <hw-64>）
	ext.ObserveInput("display version\r")
	ext.ObserveOutput("display version\r\nHuawei VRPv8\r\n<hw-64>")

	// 3. 光标左移/右移 + 覆写 + 清除行尾 (\x1b[K)
	ext.ObserveOutput("display bgp peer extra")
	ext.ObserveOutput("\x1b[5D\x1b[K") // 左移 5 字符并擦除 "extra"
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\n[hw-64-bgp]")

	// 4. 华为系统视图提示符 [hw-64-bgp] + 整行擦除 (\x1b[2K) 后重绘
	ext.ObserveOutput("wrong cmd\x1b[2K\r[hw-64-bgp]display this")
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\nR1#")

	// 5. Cisco '#' 提示符与光标右移 (\x1b[2C) + Linux '$' 提示符
	ext.ObserveOutput("show ip route")
	ext.ObserveOutput("\x1b[5D\x1b[2C") // 光标先左移 5 再右移 2，保持整行文本不变
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\nops@bastion:~$ ")
	ext.ObserveOutput("uname -a")
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\nswitch>")
	ext.ObserveOutput("show version")
	ext.ObserveInput("\r")

	expected := strings.Join([]string{
		"display clock",
		"display version",
		"display bgp peer",
		"display this",
		"show ip route",
		"uname -a",
		"show version",
	}, "\n")
	assert.Equal(t, expected, ext.Summary())
}

func TestPTYCommandExtractor_SplitFramesANSIAndFallbackStdin(t *testing.T) {
	ext := NewPTYCommandExtractor(0)

	// 跨帧拆分的 SGR、OSC（BEL 与 ST 两种结束符）、SS3、CSI 退格
	chunks := []string{
		"\x1b]0;hw-title\x07",
		"\x1b]0;st-title\x1b", "\\",
		"\x1b[1;32", "m\x1bOA\x1b7<hw-64>\x1b[0m",
		"xx\x1b[1K\r<hw-64>display verx",
		"\x1b", "[1", "D ", "\x1b[", "1D",
		"sion",
	}
	for _, ch := range chunks {
		ext.ObserveOutput(ch)
	}
	ext.ObserveInput("\r")
	ext.ObserveOutput("\r\n")

	// 无已知提示符（非回显交互）回退到清洗后的 stdin 缓冲
	ext.ObserveOutput("enter custom tag: ")
	ext.ObserveInput("\x1b[A\x1bOPfoo\x7fbar\x03") // Ctrl+C 清空当前行
	ext.ObserveInput("ok-cmd\r")

	assert.Equal(t, "display version\nok-cmd", ext.Summary())
}

func TestPTYCommandExtractor_PasswordMaskingAndSummaryCap(t *testing.T) {
	ext := NewPTYCommandExtractor(100)

	ext.ObserveOutput("<hw-64>super\r\nPassword:")
	ext.ObserveInput("MyTopSecret#1\r")
	ext.ObserveOutput("\r\nEnter old password:")
	ext.ObserveInput("OldSecret#2\r")
	ext.ObserveOutput("\r\nNew password:")
	ext.ObserveInput("NewSecret#3\r")
	ext.ObserveOutput("\r\nPassphrase:")
	ext.ObserveInput("KeyPassphrase#4\r")

	// 恢复正常命令执行
	ext.ObserveOutput("\r\n<hw-64>display version")
	ext.ObserveInput("\r")

	// 剩余空间放不下的命令不记入摘要，也不 panic
	ext.ObserveOutput("\r\n<hw-64>" + strings.Repeat("x", 100))
	ext.ObserveInput("\r")

	// 摘要末尾用标识行说明有多少条命令未记录；标识计入上限，含标识的摘要总字节数不得超过上限
	summary := ext.Summary()
	assert.Equal(t, "display version\n... [1 more command(s) not recorded: summary limit reached]", summary)
	assert.LessOrEqual(t, len(summary), 100)
	assert.NotContains(t, summary, "MyTopSecret")
	assert.NotContains(t, summary, "OldSecret")
	assert.NotContains(t, summary, "NewSecret")
	assert.NotContains(t, summary, "KeyPassphrase")
}

func TestPTYCommandExtractor_DefaultLimitKeeps16KBSummaryWithoutMarker(t *testing.T) {
	ext := NewPTYCommandExtractor(0)
	lines := buildSummaryLines(wantDefaultSummaryBytes)
	feedCommands(ext, lines)

	joined := strings.Join(lines, "\n")
	require.Equal(t, wantDefaultSummaryBytes, len(joined))
	summary := ext.Summary()
	assert.Equal(t, hashSummary(joined), hashSummary(summary),
		"a summary exactly at the limit must be kept whole, without a marker")
}

// 提取器默认上限与审计落库上限是同一个常量：否则摘要落库时会被二次截断，截断标识随之丢失。
func TestPTYCommandExtractor_DefaultLimitMatchesAuditStorageCap(t *testing.T) {
	assert.Equal(t, wantDefaultSummaryBytes, repository.MaxAuditCmdTextBytes)
	assert.Equal(t, wantDefaultSummaryBytes, NewPTYCommandExtractor(0).maxSummaryBytes)
}

func TestPTYCommandExtractor_OverflowAppendsMarkerWithinLimit(t *testing.T) {
	const limit = 4 * 1024
	ext := NewPTYCommandExtractor(limit)
	lines := make([]string, 0, 200)
	for i := range 200 {
		lines = append(lines, fmt.Sprintf("display interface GigabitEthernet1/0/%d description uplink-to-core-%03d", i, i))
	}
	feedCommands(ext, lines)

	kept := wantKeptWithinLimit(lines, limit)
	require.Greater(t, kept, 0)
	require.Less(t, kept, len(lines), "fixture must overflow the limit")

	want := strings.Join(lines[:kept], "\n") + "\n" + wantTruncationMarker(len(lines)-kept)
	summary := ext.Summary()
	// 比长度与哈希而不是原文：失败时不会打印整段摘要
	assert.Equal(t, len(want), len(summary), "the oldest commands are kept and the marker reports the rest: length")
	assert.Equal(t, hashSummary(want), hashSummary(summary), "the oldest commands are kept and the marker reports the rest")
	assert.LessOrEqual(t, len(summary), limit, "summary including the marker must stay within the limit")
	assert.Equal(t, hashSummary(summary), hashSummary(ext.Summary()), "repeated reads must be stable")

	// 达到上限后继续执行的命令仍计入未记录条数
	ext.ObserveInput("display clock\r")
	all := append(append([]string{}, lines...), "display clock")
	kept = wantKeptWithinLimit(all, limit)
	want = strings.Join(all[:kept], "\n") + "\n" + wantTruncationMarker(len(all)-kept)
	assert.Equal(t, hashSummary(want), hashSummary(ext.Summary()), "commands run after the limit was reached are still counted")
}

func TestPTYCommandExtractor_DefaultLimitOverflowIsMarked(t *testing.T) {
	ext := NewPTYCommandExtractor(0)
	lines := buildSummaryLines(wantDefaultSummaryBytes)
	// 在恰好占满上限的命令之后再执行两条，触发截断
	all := append(append([]string{}, lines...), "display clock", "display version")
	feedCommands(ext, all)

	kept := wantKeptWithinLimit(all, wantDefaultSummaryBytes)
	// 只为标识让出位置：最多让掉末尾两三条短命令，其余命令原样保留
	require.GreaterOrEqual(t, kept, len(lines)-3)
	summary := ext.Summary()
	want := strings.Join(all[:kept], "\n") + "\n" + wantTruncationMarker(len(all)-kept)
	assert.Equal(t, hashSummary(want), hashSummary(summary))
	assert.LessOrEqual(t, len(summary), wantDefaultSummaryBytes)

	// 落库不会二次截断：带标识的摘要不超过审计落库上限
	assert.LessOrEqual(t, len(summary), repository.MaxAuditCmdTextBytes)
}

// buildFixedSummaryLines 生成 n 条恰好 lineBytes 字节的命令，拼接后共 n*lineBytes + (n-1) 字节。
func buildFixedSummaryLines(n, lineBytes int) []string {
	lines := make([]string, 0, n)
	for i := range n {
		head := fmt.Sprintf("display interface GigabitEthernet1/0/%d ", i)
		lines = append(lines, head+strings.Repeat("x", lineBytes-len(head)))
	}
	return lines
}

// TestPTYCommandExtractor_MarkerBoundaryGivesUpMinimumCommands 盯住字节核算的边界：
// 已记入的命令正好占满上限，为给标识腾位置必须让出末尾命令。只让出末尾一条时，
// 「命令 + 换行 + 标识」比上限少 1 字节、恰好相等、富余 1 字节、富余 2 字节的各档都必须只让出必要的条数——
// 少算一个换行会多让一条命令，少算标识前的换行会让摘要超出上限。
func TestPTYCommandExtractor_MarkerBoundaryGivesUpMinimumCommands(t *testing.T) {
	const (
		keptLines = 66
		lineBytes = 61
	)
	// 只让出末尾一条后，标识报告 2 条被拒 + 1 条让出 = 3 条
	markerBytes := len(wantTruncationMarker(3))
	for _, tc := range []struct {
		name        string
		delta       int // 末条命令字节数减去标识字节数，即只让出一条后距上限的剩余字节数（负数表示还放不下）
		wantGivenUp int
	}{
		{name: "one_byte_short", delta: -1, wantGivenUp: 2},
		{name: "exactly_fits", delta: 0, wantGivenUp: 1},
		{name: "one_byte_spare", delta: 1, wantGivenUp: 1},
		{name: "two_bytes_spare", delta: 2, wantGivenUp: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lastLine := markerBytes + tc.delta
			lines := buildFixedSummaryLines(keptLines, lineBytes)
			lines[keptLines-1] = strings.Repeat("y", lastLine)
			// 上限取已记入命令恰好占满的字节数
			limit := len(strings.Join(lines, "\n"))
			require.Equal(t, (keptLines-1)*(lineBytes+1)+lastLine, limit)

			// 上限已占满，再执行两条都放不下的命令
			all := append(lines, "display clock", "display version")
			ext := NewPTYCommandExtractor(limit)
			feedCommands(ext, all)

			kept := wantKeptWithinLimit(all, limit)
			require.Equal(t, keptLines-tc.wantGivenUp, kept)
			want := strings.Join(all[:kept], "\n") + "\n" + wantTruncationMarker(len(all)-kept)
			summary := ext.Summary()
			assert.Equal(t, hashSummary(want), hashSummary(summary), "only the commands the marker needs are given up")
			assert.LessOrEqual(t, len(summary), limit)
		})
	}
}

func TestPTYCommandExtractor_LimitTooSmallForMarkerReturnsMarkerOnly(t *testing.T) {
	ext := NewPTYCommandExtractor(16)
	feedCommands(ext, []string{"display version", "display clock"})

	// 上限连「一条命令 + 标识」都放不下时，只返回标识，不返回半截命令
	assert.Equal(t, wantTruncationMarker(2), ext.Summary())
}

func TestPTYCommandExtractor_ConcurrentAccessRaceFree(t *testing.T) {
	ext := NewPTYCommandExtractor(4096)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 200 {
			ext.ObserveOutput(fmt.Sprintf("\r\n<hw-64>display iface %d", i))
			ext.ObserveOutput("\x1b[1D \x1b[1D")
			ext.ObserveOutput("0")
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 200 {
			ext.ObserveInput(fmt.Sprintf("cmd-%d\r", i))
			_ = ext.Summary()
		}
	}()
	wg.Wait()
	assert.NotEmpty(t, ext.Summary())
}

func TestPTYCommandExtractor_LongCommandWithinSummaryCapRecordedWhole(t *testing.T) {
	ext := NewPTYCommandExtractor(0) // 0 = 默认 16KB 摘要上限

	// 旧 2048 行缓冲上限会把这条 3KB 命令静默截断；16KB 上限下必须整条记录
	cmd := "display current-configuration " + strings.Repeat("A", 3000)
	ext.ObserveOutput("<hw-64>" + cmd)
	ext.ObserveInput("\r")

	assert.Equal(t, cmd, ext.Summary())
}

func TestPTYCommandExtractor_WithinCapCommandNotTruncatedByPromptOverhead(t *testing.T) {
	// 摘要预算内（4KB）的命令加上提示符后行宽超过「摘要字节+1」的行缓冲：
	// 必须整条记录，不能因提示符占用行宽而把命令尾部静默截掉
	const limit = 4 * 1024
	ext := NewPTYCommandExtractor(limit)

	cmd := "display saved-configuration " + strings.Repeat("E", limit-32)
	assert.Equal(t, limit-4, len(cmd), "fixture must sit inside the summary budget but inside the prompt-overhead band")
	ext.ObserveOutput("<hw-64>" + cmd)
	ext.ObserveInput("\r")

	assert.Equal(t, cmd, ext.Summary())
}

func TestPTYCommandExtractor_OverLimitSingleCommandDroppedNotTruncated(t *testing.T) {
	const limit = 4 * 1024
	ext := NewPTYCommandExtractor(limit)

	ext.ObserveOutput("<hw-64>display version")
	ext.ObserveInput("\r")
	// 单条 5KB 命令超过摘要上限：整条不记录并计入标识，绝不能截成前 2KB 的假完整命令
	over := "display bgp routing-table " + strings.Repeat("B", 5*1024)
	ext.ObserveOutput("<hw-64>" + over)
	ext.ObserveInput("\r")

	summary := ext.Summary()
	assert.Equal(t, "display version\n"+wantTruncationMarker(1), summary)
	assert.NotContains(t, summary, strings.Repeat("B", 512), "over-limit command must not be recorded as a truncated fragment")
}

func TestPTYCommandExtractor_FallbackStdinLongWithinCapRecordedWhole(t *testing.T) {
	ext := NewPTYCommandExtractor(0)

	// 无回显交互（stdout 无提示符行）时回退到 stdin 缓冲；旧 1024 缓冲上限必须放行 16KB 内的命令
	cmd := "batch-file transfer " + strings.Repeat("C", 3000)
	ext.ObserveInput(cmd + "\r")

	assert.Equal(t, cmd, ext.Summary())
}

func TestPTYCommandExtractor_FallbackStdinOverLimitDropped(t *testing.T) {
	const limit = 4 * 1024
	ext := NewPTYCommandExtractor(limit)

	ext.ObserveInput("display version\r")
	over := "send-all " + strings.Repeat("D", 5*1024)
	ext.ObserveInput(over + "\r")

	summary := ext.Summary()
	assert.Equal(t, "display version\n"+wantTruncationMarker(1), summary)
	assert.NotContains(t, summary, strings.Repeat("D", 512), "over-limit stdin input must not be recorded as a truncated fragment")
}
