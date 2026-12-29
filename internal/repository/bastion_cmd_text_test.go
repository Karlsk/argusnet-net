package repository

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wantAuditCmdTextBytes 是 Spec 04c 冻结的命令摘要落库上限（16KB）。
// 这里写字面值而不引用 MaxAuditCmdTextBytes：常量被改动时这些用例必须报警。
const wantAuditCmdTextBytes = 16 * 1024

// auditCmdTextSizes 覆盖审计验收清单要求的字节档位：上限以内、边界、刚超限与远超上限。
var auditCmdTextSizes = []int{512, 1024, 1025, 4 * 1024, 8 * 1024, wantAuditCmdTextBytes, wantAuditCmdTextBytes + 1, 20 * 1024}

// buildAuditCmdText 生成恰好 size 字节、ASCII 与多字节中文混合的多行命令摘要。
func buildAuditCmdText(size int) string {
	var b strings.Builder
	for i := 0; b.Len() < size; i++ {
		line := fmt.Sprintf("display interface GigabitEthernet0/0/%d | 中文备注%d", i, i)
		if b.Len() > 0 {
			line = "\n" + line
		}
		if b.Len()+len(line) > size {
			break
		}
		b.WriteString(line)
	}
	// 用 ASCII 补到恰好 size 字节，让边界档位（1024、1025、16KB）精确落在指定字节数上
	if pad := size - b.Len(); pad > 0 {
		b.WriteString(strings.Repeat("x", pad))
	}
	return b.String()
}

// assertCmdTextTruncatedAtLimit 断言 got 是 in 在上限处的合法截断：
// 不超过上限、保持合法 UTF-8、保留开头内容，且为回退到字符边界最多只少一个字符。
func assertCmdTextTruncatedAtLimit(t *testing.T, in, got string) {
	t.Helper()
	assert.LessOrEqual(t, len(got), wantAuditCmdTextBytes, "truncated text must not exceed the limit")
	assert.True(t, utf8.ValidString(got), "truncated text must stay valid UTF-8")
	assert.True(t, strings.HasPrefix(in, got), "truncation must keep the leading bytes")
	assert.Greater(t, len(got), wantAuditCmdTextBytes-utf8.UTFMax, "truncation must not drop more than one rune")
}

// assertSameCmdText 断言两段命令摘要逐字节相同。比对长度与 SHA-256，失败时不打印整段 16KB 原文。
func assertSameCmdText(t *testing.T, want, got, msg string) {
	t.Helper()
	assert.Equal(t, len(want), len(got), msg+": length")
	assert.Equal(t, hashContent(want), hashContent(got), msg)
}

func TestTruncateAuditCmdText_KeepsSummariesUpTo16KB(t *testing.T) {
	for _, size := range auditCmdTextSizes {
		t.Run(fmt.Sprintf("mixed_utf8_%dB", size), func(t *testing.T) {
			in := buildAuditCmdText(size)
			require.Equal(t, size, len(in), "fixture must be exactly %d bytes", size)

			got := truncateAuditCmdText(in)
			if size <= wantAuditCmdTextBytes {
				assertSameCmdText(t, in, got, "summary within the limit must be kept intact")
				return
			}
			assertCmdTextTruncatedAtLimit(t, in, got)
		})

		t.Run(fmt.Sprintf("ascii_%dB", size), func(t *testing.T) {
			in := strings.Repeat("c", size)

			got := truncateAuditCmdText(in)
			want := min(size, wantAuditCmdTextBytes)
			assert.Equal(t, in[:want], got)
		})
	}
}

func TestTruncateAuditCmdText_CutsOnRuneBoundary(t *testing.T) {
	// 让一个 3 字节中文字符的首字节 / 第 1 续字节 / 第 2 续字节分别落在上限边界上
	for _, prefixLen := range []int{wantAuditCmdTextBytes - 1, wantAuditCmdTextBytes - 2, wantAuditCmdTextBytes - 3} {
		t.Run(fmt.Sprintf("prefix_%d", prefixLen), func(t *testing.T) {
			in := strings.Repeat("a", prefixLen) + "华为路由器告警日志"

			got := truncateAuditCmdText(in)

			// 整体落在上限内的字符完整保留；跨在上限边界上的字符整字符让出
			wantLen := prefixLen
			if prefixLen+utf8.RuneLen('华') <= wantAuditCmdTextBytes {
				wantLen += utf8.RuneLen('华')
			}
			assert.Equal(t, wantLen, len(got), "a complete rune is kept, a straddling rune is dropped whole")
			// 比哈希而不是原文：失败时不会打印整段 16KB 文本
			assert.Equal(t, hashContent(in[:wantLen]), hashContent(got))
			assertCmdTextTruncatedAtLimit(t, in, got)
		})
	}
}

func TestMemBastionRepository_KeepsAuditCmdTextUpTo16KB(t *testing.T) {
	ctx := context.Background()

	for _, size := range auditCmdTextSizes {
		t.Run(fmt.Sprintf("create_%dB", size), func(t *testing.T) {
			repo := NewMemBastionRepository()
			in := buildAuditCmdText(size)

			id, err := repo.CreateAudit(ctx, &SSHExecAudit{
				ActorType:   "HUMAN_WEBSSH",
				ActorID:     "alice",
				DeviceUID:   "NJ-R01",
				CommandText: in,
				ExecStatus:  "SUCCESS",
			})
			require.NoError(t, err)

			got, err := repo.GetAuditByID(ctx, id)
			require.NoError(t, err)
			if size <= wantAuditCmdTextBytes {
				assertSameCmdText(t, in, got.CommandText, "stored summary must be kept intact")
			} else {
				assertCmdTextTruncatedAtLimit(t, in, got.CommandText)
			}
		})

		t.Run(fmt.Sprintf("update_%dB", size), func(t *testing.T) {
			repo := NewMemBastionRepository()
			in := buildAuditCmdText(size)

			// WebSSH 会话开始时先落一条 RUNNING 空摘要，结束时再回填命令摘要
			id, err := repo.CreateAudit(ctx, &SSHExecAudit{
				ActorType:   "HUMAN_WEBSSH",
				ActorID:     "alice",
				DeviceUID:   "NJ-R01",
				CommandText: "",
				ExecStatus:  "RUNNING",
			})
			require.NoError(t, err)
			require.NoError(t, repo.UpdateAudit(ctx, id, "SUCCESS", 120, in, "casts/a.cast"))

			got, err := repo.GetAuditByID(ctx, id)
			require.NoError(t, err)
			if size <= wantAuditCmdTextBytes {
				assertSameCmdText(t, in, got.CommandText, "updated summary must be kept intact")
			} else {
				assertCmdTextTruncatedAtLimit(t, in, got.CommandText)
			}

			// 审计查询 API 读的是 ListAudits，返回的摘要必须与单条读取一致
			items, total, err := repo.ListAudits(ctx, BastionAuditFilter{DeviceUID: "NJ-R01"})
			require.NoError(t, err)
			require.Equal(t, 1, total)
			assertSameCmdText(t, got.CommandText, items[0].CommandText, "ListAudits must return the stored summary")
		})
	}
}
