package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// TestSnapshotHandlers_ErrorStatusMapping 校验快照处理器对服务层错误的 HTTP 映射：
// 校验重名、非法名称、未找到和内部错误。
func TestSnapshotHandlers_ErrorStatusMapping(t *testing.T) {
	endpoints := []struct {
		name   string
		method string
		target string
		body   string
		setErr func(m *mockSnapshotService, err error)
	}{
		{"create", http.MethodPost, "/api/v1/snapshot", `{"name":"default"}`,
			func(m *mockSnapshotService, err error) { m.createErr = err }},
		{"update_description", http.MethodPut, "/api/v1/snapshot/snap-1", `{"description":"x"}`,
			func(m *mockSnapshotService, err error) { m.updateErr = err }},
		{"restore", http.MethodPost, "/api/v1/snapshot/restore", `{"name":"default"}`,
			func(m *mockSnapshotService, err error) { m.restoreErr = err }},
		{"diff", http.MethodGet, "/api/v1/snapshot/diff?a=..%2Foutside&b=snap-2", "",
			func(m *mockSnapshotService, err error) { m.diffErr = err }},
	}

	cases := []struct {
		label     string
		err       error
		wantHTTP  int
		wantCode  response.ErrorCode
		wantInMsg string
	}{
		{
			label:     "invalid_name",
			err:       fmt.Errorf("restore snapshot %q: %w", "default", snapshot.ErrInvalidSnapshotName),
			wantHTTP:  http.StatusBadRequest,
			wantCode:  response.CodeSnapshotBadRequest,
			wantInMsg: "invalid snapshot name",
		},
		{
			label: "duplicate", err: fmt.Errorf("create: %w", repository.ErrSnapshotAlreadyExists),
			wantHTTP: 400, wantCode: response.CodeSnapshotBadRequest, wantInMsg: "already exists",
		}, {
			label: "missing", err: fmt.Errorf("load: %w", repository.ErrSnapshotNotFound),
			wantHTTP: 404, wantCode: response.CodeSnapshotNotFound, wantInMsg: "not found",
		}, {
			label:     "other",
			err:       errors.New("clear db: boom"),
			wantHTTP:  http.StatusInternalServerError,
			wantCode:  response.CodeInternalError,
			wantInMsg: "boom",
		},
	}

	for _, ep := range endpoints {
		for _, tc := range cases {
			if tc.label == "duplicate" && ep.name != "create" || tc.label == "missing" && ep.name == "create" {
				continue
			}
			t.Run(ep.name+"/"+tc.label, func(t *testing.T) {
				svc := &mockSnapshotService{}
				ep.setErr(svc, tc.err)
				engine := newSnapshotRouter(NewSnapshotHandler(svc))

				req := httptest.NewRequest(ep.method, ep.target, strings.NewReader(ep.body))
				if ep.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				w := httptest.NewRecorder()
				engine.ServeHTTP(w, req)

				assert.Equal(t, tc.wantHTTP, w.Code)

				var resp response.Response
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantCode, resp.Code)
				assert.Contains(t, resp.Message, tc.wantInMsg)
			})
		}
	}
}
