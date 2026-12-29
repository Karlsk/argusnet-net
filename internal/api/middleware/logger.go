package middleware

import (
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// redactQuery 仅修改日志副本。解析失败时整串丢弃，合法参数保留原始顺序与编码。
func redactQuery(raw string) string {
	if raw == "" {
		return ""
	}
	if _, err := url.ParseQuery(raw); err != nil {
		return ""
	}
	parts := strings.Split(raw, "&")
	for i, part := range parts {
		key, value, _ := strings.Cut(part, "=")
		if value == "" {
			continue
		}
		name, err := url.QueryUnescape(key)
		if err != nil {
			return ""
		}
		switch strings.ToLower(name) {
		case "ticket", "token", "access_token", "refresh_token", "api_key", "apikey", "password", "secret":
			parts[i] = key + "=***"
		}
	}
	return strings.Join(parts, "&")
}

// Logger 请求日志中间件，输出 method/path/status/duration/request_id。
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		query := redactQuery(c.Request.URL.RawQuery)

		c.Next()

		duration := time.Since(start)
		status := c.Writer.Status()

		attrs := []any{
			"method", c.Request.Method,
			"path", path,
			"query", query,
			"status", status,
			"duration_ms", duration.Milliseconds(),
		}

		if rid, exists := c.Get("request_id"); exists {
			attrs = append(attrs, "request_id", rid)
		}

		if status >= 500 {
			slog.Error("HTTP request", attrs...)
		} else if status >= 400 {
			slog.Warn("HTTP request", attrs...)
		} else {
			slog.Info("HTTP request", attrs...)
		}
	}
}
