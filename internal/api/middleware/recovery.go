package middleware

import (
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"syscall"

	"github.com/gin-gonic/gin"
)

// Recovery 保留 Gin 对已断开连接的处理，任何模式下均不打印请求转储或 panic 值。
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			failure := recover()
			if failure == nil {
				return
			}
			slog.Error("HTTP panic recovered",
				"method", c.Request.Method,
				"path", c.Request.URL.Path,
				"request_id", c.GetString("request_id"),
				"stack", string(debug.Stack()),
			)
			if err, ok := failure.(error); ok && isDisconnected(err) {
				_ = c.Error(err) // 返回已加入 c.Errors 的同一个 *gin.Error，无需附加元数据。
				c.Abort()
				return
			}
			c.AbortWithStatus(http.StatusInternalServerError)
		}()
		c.Next()
	}
}

func isDisconnected(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, http.ErrAbortHandler)
}
