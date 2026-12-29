package api

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestServerWebSSHTrailingSlashPrivacy(t *testing.T) {
	logs := captureServerLogs(t)
	tickets := bastion.NewTicketStore(bastion.DefaultTicketTTL)
	t.Cleanup(tickets.Close)
	s := NewServer()
	s.RegisterRoutes(&HandlerDeps{BastionRepo: repository.NewMemBastionRepository(), WebSSHTicketStore: tickets})
	for _, path := range []string{"/api/v1/webssh/test/", "/api/v1/webssh/test"} {
		logs.Reset()
		w := httptest.NewRecorder()
		s.Engine().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?ticket=ticket-private", nil))
		require.NotContains(t, logs.String(), "ticket-private")
		require.Contains(t, logs.String(), "ticket=***")
		require.Equal(t, http.StatusUnauthorized, w.Code)
		require.Empty(t, w.Header().Get("Location"))
	}
	w := httptest.NewRecorder()
	s.Engine().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health/", nil))
	require.Equal(t, http.StatusMovedPermanently, w.Code)
	require.Equal(t, "/health", w.Header().Get("Location"))
}

func TestServerWebSSHLogPrivacy(t *testing.T) {
	for _, tt := range []struct {
		name    string
		failure any
		status  int
	}{
		{"access", nil, http.StatusOK},
		{"panic", "panic-private", http.StatusInternalServerError},
		{"broken-pipe", fmt.Errorf("panic-private: %w", syscall.EPIPE), http.StatusOK},
		{"reset", syscall.ECONNRESET, http.StatusOK},
		{"abort", http.ErrAbortHandler, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureServerLogs(t)
			engine := NewServer().Engine()
			engine.GET("/api/v1/webssh/:device_uid", func(c *gin.Context) {
				require.Equal(t, "ticket-private", c.Query("ticket"))
				if tt.failure != nil {
					panic(tt.failure)
				}
			})
			logs.Reset()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/webssh/test?ticket=ticket-private&cols=120", nil)
			req.Header.Set("X-Request-ID", "webssh-request")
			req.Header.Set("X-Api-Key", "header-private")
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			require.Equal(t, tt.status, w.Code)
			require.Empty(t, w.Body.String())
			out := logs.String()
			require.NotContains(t, out, "-private")
			require.Contains(t, out, "request_id=webssh-request")
			require.Contains(t, out, "path=/api/v1/webssh/test")
			require.Contains(t, out, "method=GET")
			if tt.failure == nil {
				require.Contains(t, out, "ticket=***&cols=120")
			} else {
				require.NotContains(t, out, "cols=")
				require.Contains(t, out, "stack=")
			}
		})
	}
}

func captureServerLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous, mode, out, errOut := slog.Default(), gin.Mode(), gin.DefaultWriter, gin.DefaultErrorWriter
	t.Cleanup(func() {
		slog.SetDefault(previous)
		gin.SetMode(mode)
		gin.DefaultWriter, gin.DefaultErrorWriter = out, errOut
	})
	t.Setenv("GIN_MODE", gin.DebugMode)
	gin.SetMode(gin.DebugMode)
	gin.DefaultWriter, gin.DefaultErrorWriter = &logs, &logs
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	return &logs
}
