package handlers

import (
	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

// currentUsername 从鉴权中间件注入的 Gin 上下文中提取当前操作人用户名，缺省返回 "system"。
func currentUsername(c *gin.Context) string {
	if c == nil {
		return "system"
	}
	if v, ok := c.Get("currentUser"); ok {
		if claims, ok := v.(*auth.CustomClaims); ok && claims.Username != "" {
			return claims.Username
		}
	}
	return "system"
}
