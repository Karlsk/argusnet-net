package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRecoveryDisconnected(t *testing.T) {
	for _, cause := range []error{http.ErrAbortHandler, syscall.EPIPE, syscall.ECONNRESET} {
		t.Run(cause.Error(), func(t *testing.T) {
			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Next()
				require.True(t, c.IsAborted())
				require.False(t, c.Writer.Written())
				require.Len(t, c.Errors, 1)
				require.ErrorIs(t, c.Errors.Last().Err, cause)
			}, Recovery())
			engine.GET("/test", func(*gin.Context) {
				panic(fmt.Errorf("socket: %w", cause))
			})
			engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test", nil))
		})
	}
}
