// Package middleware 提供 Gin HTTP API 中间件
package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/user"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

// Auth 鉴权中间件，支持本地 JWT 与机器静态 API Key
func Auth(cfg config.AuthConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 1. 若全局未启用认证，直接放行
		if !cfg.Enabled {
			c.Next()
			return
		}

		path := c.Request.URL.Path

		// 2. 白名单路由放行（含 WebSSH GET 升级路径，交由 Handler 原子核销 30s 一次性 Ticket；
		// POST /api/v1/webssh/tickets 严禁放行，必须经由 JWT / API Key 鉴权）
		if path == "/health" ||
			path == "/metrics" ||
			strings.HasPrefix(path, "/swagger") ||
			strings.HasPrefix(path, "/api/v1/auth/config") ||
			strings.HasPrefix(path, "/api/v1/auth/login-url") ||
			strings.HasPrefix(path, "/api/v1/auth/callback") ||
			strings.HasPrefix(path, "/api/v1/auth/dev-login") ||
			strings.HasPrefix(path, "/api/v1/auth/login") ||
			(c.Request.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/webssh/")) {
			c.Next()
			return
		}

		// 3. 检查机器静态 API Key (支持 X-API-Key 或 Bearer api_key)
		apiKey := c.GetHeader("X-API-Key")
		authHeader := c.GetHeader("Authorization")

		if apiKey != "" {
			for _, validKey := range cfg.APIKeys {
				if validKey != "" && apiKey == validKey {
					c.Set("currentUser", &auth.CustomClaims{
						Username: "api_client",
						Name:     "API Client",
						Role:     user.RoleAdmin,
					})
					c.Next()
					return
				}
			}
		}

		// 4. 从 Authorization Header 提取 Token
		if authHeader == "" {
			response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "missing authorization header")
			c.Abort()
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "invalid authorization format, expected Bearer <token>")
			c.Abort()
			return
		}

		tokenStr := parts[1]

		// 检查是否匹配静态 API Key
		for _, validKey := range cfg.APIKeys {
			if validKey != "" && tokenStr == validKey {
				c.Set("currentUser", &auth.CustomClaims{
					Username: "api_client",
					Name:     "API Client",
					Role:     user.RoleAdmin,
				})
				c.Next()
				return
			}
		}

		// 5. 校验 JWT Token
		claims, err := auth.ParseToken(tokenStr, cfg.JWTSecret)
		if err != nil {
			response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, err.Error())
			c.Abort()
			return
		}

		// 6. 将当前用户信息注入上下文
		c.Set("currentUser", claims)
		c.Next()
	}
}
