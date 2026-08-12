// Package middleware 提供 Gin HTTP API 中间件
package middleware

import (
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
)

// LimiterSettings 线程安全的动态限流设置包装器
type LimiterSettings struct {
	mu      sync.RWMutex
	limiter *rate.Limiter
}

// SharedLimiter 全局共享的动态限流器实例（默认 100 req/s, burst 200）
var SharedLimiter = &LimiterSettings{
	limiter: rate.NewLimiter(100, 200),
}

// Update 动态调整限流速率和突发容量
func (l *LimiterSettings) Update(rps float64, burst int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limiter.SetLimit(rate.Limit(rps))
	l.limiter.SetBurst(burst)
}

// Allow 校验请求是否被允许通过
func (l *LimiterSettings) Allow() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.limiter.Allow()
}

// RateLimit 返回支持动态参数的令牌桶限流中间件。
func RateLimit(args ...int) gin.HandlerFunc {
	var localLimiter *LimiterSettings
	if len(args) >= 2 {
		r, b := args[0], args[1]
		localLimiter = &LimiterSettings{
			limiter: rate.NewLimiter(rate.Limit(r), b),
		}
	}
	return func(c *gin.Context) {
		l := SharedLimiter
		if localLimiter != nil {
			l = localLimiter
		}
		if !l.Allow() {
			response.Fail(c, http.StatusTooManyRequests, response.CodeRateLimitExceed, "rate limit exceeded")
			c.Abort()
			return
		}
		c.Next()
	}
}
