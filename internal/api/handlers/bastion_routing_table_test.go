package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// TestBastionHandler_UnfilteredRoutingTableBlocked 覆盖审计项 02-1 的全链路：无过滤的路由表全表命令经
// 真实 Bastion 网关在白名单处被拦截，接口返回 400 + 400061 与缩小范围的提示，并落一条 BLOCKED_WHITELIST 审计；
// 带查询参数或管道过滤的同一命令通过白名单。
func TestBastionHandler_UnfilteredRoutingTableBlocked(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 真实网关 + 内存仓储：白名单拦截发生在建连之前，不需要凭据与拨号器
	repo := repository.NewMemBastionRepository()
	gw := bastion.NewGateway(repo, nil, config.BastionConfig{}, nil, nil)
	t.Cleanup(func() { _ = gw.Close() })
	h := NewBastionHandler(gw, repo)
	r := gin.New()
	r.POST("/api/v1/exec/readonly-cli", h.ExecReadonlyCLI)

	post := func(traceID, command string) (int, response.Response) {
		t.Helper()
		body, err := json.Marshal(execReadonlyCLIRequest{DeviceUID: "device:NJ-R01", Command: command, TraceID: traceID})
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/exec/readonly-cli", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp response.Response
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		return w.Code, resp
	}

	// 1. 全表命令：400 + 400061，错误信息带缩小范围的提示
	status, resp := post("tr-full", "display ip routing-table")
	if status != http.StatusBadRequest || resp.Code != response.CodeBastionCommandBlocked {
		t.Fatalf("status = %d, code = %d (%s), want 400 + 400061", status, resp.Code, resp.Message)
	}
	for _, want := range []string{"routing-table", "| include"} {
		if !strings.Contains(resp.Message, want) {
			t.Errorf("message %q does not mention %q", resp.Message, want)
		}
	}
	audits, total, err := repo.ListAudits(context.Background(), repository.BastionAuditFilter{TraceID: "tr-full"})
	if err != nil || total != 1 {
		t.Fatalf("ListAudits() = (%d audits, %v), want 1 BLOCKED_WHITELIST audit", total, err)
	}
	if audits[0].ExecStatus != "BLOCKED_WHITELIST" || audits[0].CommandText != "display ip routing-table" || audits[0].ActorType != "AI_AGENT" {
		t.Errorf("audit = %+v, want BLOCKED_WHITELIST for AI_AGENT with the raw command", audits[0])
	}
	if !strings.Contains(audits[0].RawOutput, "| include") {
		t.Errorf("audit raw_output %q does not carry the hint", audits[0].RawOutput)
	}

	// 2. 带查询参数或管道过滤：通过白名单。本用例未绑定凭据，请求止于 404061，且不产生 BLOCKED_WHITELIST 审计
	passed := []struct{ name, traceID, cmd string }{
		{"prefix", "tr-prefix", "display ip routing-table 10.1.0.0/24"},
		{"pipe", "tr-pipe", `display ip routing-table | include 10\.1\.`},
	}
	for _, tc := range passed {
		t.Run("whitelist_passed_"+tc.name, func(t *testing.T) {
			status, resp := post(tc.traceID, tc.cmd)
			if status != http.StatusNotFound || resp.Code != response.CodeBastionCredentialNotFound {
				t.Fatalf("status = %d, code = %d (%s), want 404 + 404061 after the whitelist", status, resp.Code, resp.Message)
			}
			audits, _, err := repo.ListAudits(context.Background(), repository.BastionAuditFilter{TraceID: tc.traceID})
			if err != nil {
				t.Fatalf("ListAudits() error = %v", err)
			}
			for _, a := range audits {
				if a.ExecStatus == "BLOCKED_WHITELIST" {
					t.Errorf("command %q must not be blocked by the whitelist, audit = %+v", tc.cmd, a)
				}
			}
		})
	}
}
