package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

type stubBastionExecutor struct {
	resp    *bastion.ExecResponse
	err     error
	lastReq bastion.ExecRequest
}

func (s *stubBastionExecutor) ExecReadonlyCLI(_ context.Context, req bastion.ExecRequest) (*bastion.ExecResponse, error) {
	s.lastReq = req
	return s.resp, s.err
}

func TestBastionHandler_ExecReadonlyCLI_AllMappingsAndSkipGlobalCB(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name         string
		execErr      error
		wantHTTP     int
		wantErrCode  response.ErrorCode
		wantSkipFlag bool
	}{
		{"command_blocked", bastion.ErrCommandBlocked, http.StatusBadRequest, response.CodeBastionCommandBlocked, false},
		{"privilege_denied", bastion.ErrPrivilegeDenied, http.StatusForbidden, response.CodeBastionPrivilegeDenied, false},
		{"cred_not_found", bastion.ErrCredentialNotFound, http.StatusNotFound, response.CodeBastionCredentialNotFound, false},
		{"device_not_found", bastion.ErrDeviceOrIPNotFound, http.StatusNotFound, response.CodeBastionDeviceOrIPNotFound, false},
		{"device_busy", bastion.ErrDeviceBusy, http.StatusTooManyRequests, response.CodeBastionDeviceBusy, false},
		{"queue_timeout", bastion.ErrQueueTimeout, http.StatusTooManyRequests, response.CodeBastionDeviceBusy, false},
		{"ssh_failed_sets_skip_cb", bastion.ErrSSHExecutionFailed, http.StatusInternalServerError, response.CodeBastionSSHFailed, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			var observedSkip any
			r.Use(func(c *gin.Context) {
				c.Set("currentUser", &auth.CustomClaims{Username: "agent-user"})
				c.Next()
				observedSkip, _ = c.Get("skip_global_cb")
			})

			exec := &stubBastionExecutor{err: tc.execErr}
			h := NewBastionHandler(exec, repository.NewMemBastionRepository())
			r.POST("/api/v1/exec/readonly-cli", h.ExecReadonlyCLI)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/exec/readonly-cli",
				strings.NewReader(`{"device_uid":"device:R1","command":"display version"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != tc.wantHTTP {
				t.Fatalf("status = %d, want %d, body = %s", w.Code, tc.wantHTTP, w.Body.String())
			}
			var resp response.Response
			_ = json.Unmarshal(w.Body.Bytes(), &resp)
			if resp.Code != tc.wantErrCode {
				t.Errorf("code = %d, want %d", resp.Code, tc.wantErrCode)
			}
			if tc.wantSkipFlag && observedSkip != true {
				t.Errorf("expected skip_global_cb=true on 500061, got %v", observedSkip)
			}
			if !tc.wantSkipFlag && observedSkip == true {
				t.Errorf("unexpected skip_global_cb=true for %s", tc.name)
			}
		})
	}

	// 成功路径 & 参数校验 & nil gateway
	r := gin.New()
	exec := &stubBastionExecutor{
		resp: &bastion.ExecResponse{
			AuditID:      10,
			DeviceUID:    "R1",
			Command:      "display version",
			OutputFormat: "text",
			RawOutput:    "VRP 8.230",
			TotalLines:   1,
		},
	}
	h := NewBastionHandler(exec, repository.NewMemBastionRepository())
	r.POST("/api/v1/exec/readonly-cli", h.ExecReadonlyCLI)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/exec/readonly-cli",
		strings.NewReader(`{"device_uid":"R1","command":"display version","trace_id":"t-1"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"output_format":"text"`) {
		t.Fatalf("success response mismatch: %d %s", w.Code, w.Body.String())
	}

	// 缺失字段 & 非法 JSON -> 400
	for _, body := range []string{`{"device_uid":""}`, `{bad`} {
		req = httptest.NewRequest(http.MethodPost, "/api/v1/exec/readonly-cli", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("bad request %s -> %d, want 400", body, w.Code)
		}
	}

	// nil gateway -> 503
	rNil := gin.New()
	rNil.POST("/api/v1/exec/readonly-cli", NewBastionHandler(nil, nil).ExecReadonlyCLI)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/exec/readonly-cli", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	rNil.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("nil gateway -> %d, want 503", w.Code)
	}
}

func TestBastionHandler_ListAudits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := repository.NewMemBastionRepository()
	_, _ = repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		TraceID:     "tr-1",
		ActorType:   "AI_AGENT",
		ActorID:     "p4",
		DeviceUID:   "device:NJ-R01",
		CommandText: "display version",
		ExecStatus:  "SUCCESS",
	})
	_, _ = repo.CreateAudit(context.Background(), &repository.SSHExecAudit{
		TraceID:     "tr-2",
		ActorType:   "HUMAN_WEBSSH",
		ActorID:     "alice",
		DeviceUID:   "NJ-R02",
		CommandText: "webssh",
		ExecStatus:  "RUNNING",
	})

	r := gin.New()
	h := NewBastionHandler(nil, repo)
	r.GET("/api/v1/bastion/audits", h.ListAudits)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits?device_uid=device:NJ-R01&actor_type=AI_AGENT&limit=10&offset=0", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("ListAudits status = %d, body = %s", w.Code, w.Body.String())
	}
	var page response.PageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("unmarshal PageResponse: %v", err)
	}
	if page.Total != 1 {
		t.Errorf("total = %d, want 1", page.Total)
	}

	// nil repo -> 503 & repo err -> 500
	rNil := gin.New()
	rNil.GET("/api/v1/bastion/audits", NewBastionHandler(nil, nil).ListAudits)
	w = httptest.NewRecorder()
	rNil.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("nil repo -> %d, want 503", w.Code)
	}

	rErr := gin.New()
	rErr.GET("/api/v1/bastion/audits", NewBastionHandler(nil, &errAuditBastionRepo{err: errors.New("pg fail")}).ListAudits)
	w = httptest.NewRecorder()
	rErr.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/bastion/audits", nil))
	if w.Code != http.StatusInternalServerError {
		t.Errorf("err repo -> %d, want 500", w.Code)
	}
}

type errAuditBastionRepo struct {
	repository.BastionRepository
	err error
}

func (e *errAuditBastionRepo) ListAudits(context.Context, repository.BastionAuditFilter) ([]repository.SSHExecAudit, int, error) {
	return nil, 0, e.err
}
