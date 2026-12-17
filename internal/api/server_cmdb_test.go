package api

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

type cmdbAuthRepo struct {
	repository.ManualCMDBRepository
}

func TestCMDBRouteAuthentication(t *testing.T) {
	s := NewServer()
	s.RegisterRoutes(&HandlerDeps{ManualCMDBRepo: cmdbAuthRepo{}, SyncSvc: &service.SyncService{}, AuthConfig: config.AuthConfig{Enabled: true, APIKeys: []string{"fixture"}}})
	for _, v := range [][2]string{{"GET", ""}, {"POST", ""}, {"PUT", "/x"}, {"DELETE", "/x"}, {"GET", "/import-template"}, {"POST", "/import"}} {
		w := httptest.NewRecorder()
		s.Engine().ServeHTTP(w, httptest.NewRequest(v[0], "/api/v1/cmdb/devices"+v[1], nil))
		require.Equal(t, 401, w.Code)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/cmdb/devices/import-template", nil)
	req.Header.Set("X-API-Key", "fixture")
	s.Engine().ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
}
