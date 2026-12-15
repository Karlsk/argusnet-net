package bastion

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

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
	ext := NewPTYCommandExtractor(64)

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

	// 超过 64 字节上限的命令应被安全截断/忽略而不 panic
	ext.ObserveOutput("\r\n<hw-64>" + strings.Repeat("x", 100))
	ext.ObserveInput("\r")

	summary := ext.Summary()
	assert.Equal(t, "display version", summary)
	assert.NotContains(t, summary, "MyTopSecret")
	assert.NotContains(t, summary, "OldSecret")
	assert.NotContains(t, summary, "NewSecret")
	assert.NotContains(t, summary, "KeyPassphrase")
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
