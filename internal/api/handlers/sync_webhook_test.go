package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/events"
)

func TestWebhookEventContract(t *testing.T) {
	for _, tc := range []struct {
		body string
		code response.ErrorCode
	}{
		{`{"action":"delete_relation","relations":[{"type":"invalid type","from":"link:A","to":"device:B"}]}`, response.CodeBadRequest},
		{`{"action":"delete_relation","relations":[{"type":"ENDPOINT","from":"link:A"}]}`, response.CodeBadRequest},
		{`{"action":"delete_relation"}`, response.CodeBadRequest},
		{`{"action":"unknown"}`, response.CodeSyncUnsupportedAction},
		{`{}`, response.CodeSyncUnsupportedAction},
		{`{"action":"update","entity_type":"  "}`, response.CodeBadRequest},
		{`{"action":"update"}`, response.CodeBadRequest},
		{`{"action":"delete_relation","relations":[{"type":"ENDPOINT","from":"link:A","to":"device:B","props":{"k":"v"}}]}`, response.CodeSuccess},
	} {
		t.Run(tc.body, func(t *testing.T) {
			svc := &mockSyncService{lastEvent: events.SyncEvent{Action: "untouched"}}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/sync/webhook", strings.NewReader(tc.body))
			newSyncRouter(NewSyncHandler(svc)).ServeHTTP(w, req)
			var resp response.Response
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Equal(t, tc.code, resp.Code)
			if tc.code != response.CodeSuccess {
				require.Equal(t, 400, w.Code)
				require.Equal(t, "untouched", svc.lastEvent.Action)
				return
			}
			require.Equal(t, 202, w.Code)
			var want events.SyncEvent
			require.NoError(t, json.Unmarshal([]byte(tc.body), &want))
			require.Equal(t, want, svc.lastEvent)
		})
	}
}
