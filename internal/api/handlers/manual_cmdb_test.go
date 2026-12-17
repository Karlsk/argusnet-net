package handlers

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/schema"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

type manualLedger struct {
	repository.ManualCMDBRepository
	rows []repository.ManualCMDBDevice
}

func (r *manualLedger) List(context.Context, repository.ManualCMDBFilter) ([]repository.ManualCMDBDevice, int, error) {
	return r.rows, len(r.rows), nil
}
func (r *manualLedger) Upsert(_ context.Context, d *repository.ManualCMDBDevice) error {
	r.rows = []repository.ManualCMDBDevice{*d}
	return nil
}
func (r *manualLedger) Delete(context.Context, string) error { r.rows = nil; return nil }
func cmdbRouter(t *testing.T) (*gin.Engine, graph.GraphDB, *manualLedger) {
	reg := schema.NewSchemaRegistry()
	require.NoError(t, reg.Load("../../../ontology"))
	g, e := graph.NewPGMemoryGraph(t.Context(), nil, 2)
	require.NoError(t, e)
	r := &manualLedger{}
	s := service.NewSyncService(connector.NewConnectorRegistry(), normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), g, snapshot.NewGraphLock(), nil, nil, service.WithManualCMDBRepository(r))
	h := NewManualCMDBHandler(service.NewCMDBImportService(s, r, r, repository.NewMemBastionRepository()))
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("currentUser", &auth.CustomClaims{Username: "tester"}) })
	h.Register(router.Group("/api/v1"))
	return router, g, r
}
func TestManualCMDBRoutes(t *testing.T) {
	router, g, r := cmdbRouter(t)
	req := func(method, path, body string, code int, contains string) {
		t.Helper()
		w := httptest.NewRecorder()
		q := httptest.NewRequest(method, "/api/v1/cmdb/devices"+path, strings.NewReader(body))
		q.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, q)
		require.Equal(t, code, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), contains)
	}
	body := `{"serial_number":"SN","hostname":"ce","management_ip":"::1"}`
	req("POST", "", strings.Replace(body, "}", `,"ssh_credential_id":9}`, 1), 400, "400065")
	req("POST", "", body, 201, "device:SN")
	require.Equal(t, "tester", r.rows[0].CreatedBy)
	node, e := g.GetNodeByURI(t.Context(), "default", "device:SN")
	require.NoError(t, e)
	require.NotNil(t, node)
	req("GET", "?source_mode=ALL", "", 200, "device:SN")
	req("POST", "", body, 409, "409065")
	req("PUT", "/device%3ASN", body, 200, "device:SN")
	req("DELETE", "/SN", "", 200, "success")
	req("DELETE", "/SN", "", 404, "404065")
}
func (r *manualLedger) BatchUpsert(_ context.Context, ds []repository.ManualCMDBDevice) (int, int, error) {
	r.rows = ds
	return len(ds), 0, nil
}
func TestManualImport(t *testing.T) {
	router, _, r := cmdbRouter(t)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/cmdb/devices/import-template", nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "serial_number")
	buf := &bytes.Buffer{}
	mw := multipart.NewWriter(buf)
	part, err := mw.CreateFormFile("file", "x.csv")
	require.NoError(t, err)
	_, err = part.Write([]byte("serial_number,hostname,management_ip\nx,x,invalid"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	req := httptest.NewRequest("POST", "/api/v1/cmdb/devices/import?dry_run=true", buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"row":2`)
	require.Empty(t, r.rows)
	for _, code := range []int{200, 409, 400} {
		body := `[{"serial_number":"SN","hostname":"ce","management_ip":"::1"}]`
		if code == 400 {
			body = "[]"
		}
		q := httptest.NewRequest("POST", "/api/v1/cmdb/devices/import", strings.NewReader(body))
		q.Header.Set("Content-Type", "application/json")
		w = httptest.NewRecorder()
		router.ServeHTTP(w, q)
		require.Equal(t, code, w.Code, w.Body.String())
	}
	require.Len(t, r.rows, 1)
	require.Equal(t, "JSON_IMPORT", r.rows[0].SourceMode)
}

func TestCMDBRejectBadRequests(t *testing.T) {
	router, _, ledger := cmdbRouter(t)
	for _, tc := range []struct{ method, path, typ, body string }{
		{"GET", "?offset=x", "", ""}, {"GET", "?source_mode=INVALID", "", ""},
		{"POST", "", "application/json", `{"secret":"never-echo"}`},
		{"POST", "/import", "text/plain", "never-echo"},
		{"POST", "/import", "multipart/form-data", "never-echo"},
		{"POST", "/import?dry_run=typo", "application/json", "[]"},
		{"PUT", "/device:", "application/json", "{}"},
	} {
		q := httptest.NewRequest(tc.method, "/api/v1/cmdb/devices"+tc.path, strings.NewReader(tc.body))
		q.Header.Set("Content-Type", tc.typ)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, q)
		require.Equal(t, 400, w.Code)
		require.Contains(t, w.Body.String(), "400065")
		require.NotContains(t, w.Body.String(), "never-echo")
	}
	require.Empty(t, ledger.rows)
}
