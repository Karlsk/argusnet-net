package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

// summaryMarkerRe 匹配命令摘要超出上限后追加在末尾的截断标识行，捕获组为未记录的命令条数。
var summaryMarkerRe = regexp.MustCompile(`^\.\.\. \[(\d+) more command\(s\) not recorded: summary limit reached\]$`)

// runWebSSHAuditSummary 建立一条 WebSSH 会话，依次执行 commands 后断开，
// 返回审计查询 API（GET /api/v1/bastion/audits）读到的该会话命令摘要。
func runWebSSHAuditSummary(t *testing.T, commands []string) string {
	t.Helper()
	repo, locator, cfg := setupWebSSHTestFixture(t)
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	dialer := &fakeInteractiveDialer{
		dialFn: func(_ context.Context, _ bastion.DialTarget, _, _ int) (bastion.InteractiveShell, error) {
			return newFakeInteractiveShell(websshSummaryPrompt, func(p []byte, out io.Writer) {
				if strings.Contains(string(p), "\r") {
					_, _ = out.Write([]byte("\r\n" + websshSummaryPrompt))
				}
			}), nil
		},
	}
	h := NewWebSSHHandler(repo, locator, tickets, cfg, dialer)
	srv := httptest.NewServer(newWebSSHTestRouter(h, &auth.CustomClaims{Username: "alice"}))
	defer srv.Close()

	ticket := tickets.IssueWithTrace(&auth.CustomClaims{Username: "alice"}, "NJ-PE-01", "trace-long-summary")
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/webssh/NJ-PE-01?ticket=" + ticket
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	// 读取初始提示符，逐条执行命令并等每条命令的回显到达后再断开
	_, _, err = conn.ReadMessage()
	require.NoError(t, err)
	runWebSSHCommands(t, conn, commands)
	require.NoError(t, conn.Close())

	// 等会话收尾、审计记录转为终态
	filter := repository.BastionAuditFilter{DeviceUID: "NJ-PE-01", ActorType: "HUMAN_WEBSSH"}
	require.Eventually(t, func() bool {
		items, _, listErr := repo.ListAudits(context.Background(), filter)
		return listErr == nil && len(items) == 1 && items[0].ExecStatus == "SUCCESS"
	}, 3*time.Second, 20*time.Millisecond)

	gin.SetMode(gin.TestMode)
	api := gin.New()
	api.GET("/api/v1/bastion/audits", NewBastionHandler(nil, repo).ListAudits)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/api/v1/bastion/audits?device_uid=NJ-PE-01&actor_type=HUMAN_WEBSSH", nil))
	require.Equal(t, http.StatusOK, w.Code)

	var page struct {
		Code  response.ErrorCode        `json:"code"`
		Data  []repository.SSHExecAudit `json:"data"`
		Total int                       `json:"total"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	require.Equal(t, response.CodeSuccess, page.Code)
	require.Equal(t, 1, page.Total)
	require.Len(t, page.Data, 1)
	return page.Data[0].CommandText
}

// websshSummaryPrompt 是 runWebSSHAuditSummary 中假设备回显的提示符：
// 假设备对每条带回车的输入回显一次。
const websshSummaryPrompt = "<NJ-PE-01>"

// runWebSSHCommands 逐条写入命令，每写一条就等到它的提示符回显到达后再写下一条。
// 回显由服务端在处理该输入帧之后产生，读到回显即说明该命令已被会话处理。
// 不等回显就断开：服务端发现客户端断开后立即收尾会话，尚未处理的输入帧被丢弃，
// 落库的摘要条数会随机器负载而变。
func runWebSSHCommands(t *testing.T, conn *websocket.Conn, commands []string) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(30*time.Second)))

	echoes := 0
	for i, cmd := range commands {
		require.NoError(t, conn.WriteJSON(map[string]any{"type": "input", "data": cmd + "\r"}))
		for echoes < i+1 {
			_, msg, err := conn.ReadMessage()
			require.NoError(t, err)
			echoes += strings.Count(string(msg), websshSummaryPrompt)
		}
	}
}

// websshSummaryCommands 生成 n 条真实形态的接口查看命令。
func websshSummaryCommands(n int) []string {
	commands := make([]string, 0, n)
	for i := range n {
		commands = append(commands, fmt.Sprintf("display interface GigabitEthernet0/0/%d", i))
	}
	return commands
}

// TestWebSSH_CommandSummaryBeyond1KBAuditedIntact 覆盖 04c-1：
// 一段超过旧 1024 字节上限、但远低于 16KB 上限的 WebSSH 会话，
// 命令摘要必须完整写入审计记录，并经审计查询 API 原样返回。
func TestWebSSH_CommandSummaryBeyond1KBAuditedIntact(t *testing.T) {
	// 48 条命令的摘要约 2KB：超过旧上限、未到新上限
	commands := websshSummaryCommands(48)
	want := strings.Join(commands, "\n")
	require.Greater(t, len(want), 1024)
	require.Less(t, len(want), 4*1024)

	assert.Equal(t, want, runWebSSHAuditSummary(t, commands))
}

// TestWebSSH_CommandSummaryOverLimitKeepsMarkerWithin16KB 覆盖 04c-1 的超限一侧：
// 会话命令总量超过 16KB 时，落库的摘要保留最前面的完整命令、以截断标识收尾，
// 标识如实报告未记录的条数，整段摘要（含标识）不超过 16KB。
func TestWebSSH_CommandSummaryOverLimitKeepsMarkerWithin16KB(t *testing.T) {
	// 500 条命令约 21KB，必然超过上限
	commands := websshSummaryCommands(500)
	require.Greater(t, len(strings.Join(commands, "\n")), repository.MaxAuditCmdTextBytes)

	got := runWebSSHAuditSummary(t, commands)
	require.LessOrEqual(t, len(got), repository.MaxAuditCmdTextBytes)

	// 摘要以标识行收尾，其前是若干条完整命令；比对长度与标识，避免失败时打印整段 16KB 摘要
	lines := strings.Split(got, "\n")
	require.GreaterOrEqual(t, len(lines), 2, "summary must keep some commands before the marker")
	m := summaryMarkerRe.FindStringSubmatch(lines[len(lines)-1])
	require.NotNil(t, m, "an over-limit summary must end with the truncation marker, got tail %q", lastLines(lines, 3))
	dropped, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	require.Positive(t, dropped)

	kept := lines[:len(lines)-1]
	assert.Equal(t, len(commands)-dropped, len(kept), "every command is either kept or counted by the marker")
	// 比摘要的哈希而不是原文：失败时不会打印整段 16KB 摘要
	assert.Equal(t, hashSummary(strings.Join(commands[:len(kept)], "\n")), hashSummary(strings.Join(kept, "\n")),
		"the kept commands must be the oldest ones, unchanged")
}

// hashSummary 返回摘要的 SHA-256 十六进制值，用于比对超长字符串而不打印它们。
func hashSummary(summary string) string {
	sum := sha256.Sum256([]byte(summary))
	return hex.EncodeToString(sum[:])
}

// lastLines 返回 lines 的最后 n 行，用于失败信息。
func lastLines(lines []string, n int) string {
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
