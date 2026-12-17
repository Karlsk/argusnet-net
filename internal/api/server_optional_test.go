package api

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

func TestOptionalRoutesRequireAuth(t *testing.T) {
	s := NewServer()
	cfg := config.AuthConfig{Enabled: true, APIKeys: []string{"fixture"}}
	s.RegisterRoutes(&HandlerDeps{AuthConfig: cfg, AuthSvc: service.NewAuthService(cfg, repository.NewMemUserRepository()), ProviderRepo: repository.NewMemProviderRepository(), DeviceConfigRepo: repository.NewMemDeviceConfigRepository(), BastionRepo: repository.NewMemBastionRepository()})
	for _, path := range []string{"/users", "/providers", "/devices/config/history", "/auth/me", "/bastion/credentials"} {
		w := httptest.NewRecorder()
		s.Engine().ServeHTTP(w, httptest.NewRequest("GET", s.V1().BasePath()+path, nil))
		require.Equal(t, 401, w.Code, path)
	}
}
