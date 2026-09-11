// Package handlers 提供 Gin HTTP API 处理函数
package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/user"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

// AuthHandler 用户鉴权 Handler
type AuthHandler struct {
	authSvc *service.AuthService
}

// NewAuthHandler 创建 AuthHandler 实例
func NewAuthHandler(authSvc *service.AuthService) *AuthHandler {
	return &AuthHandler{authSvc: authSvc}
}

// GetConfig 获取当前系统鉴权配置状态（是否启用、是否支持 OAuth2/Dev 模式）
func (h *AuthHandler) GetConfig(c *gin.Context) {
	cfg := h.authSvc.GetPublicConfig()
	response.OK(c, cfg)
}

// GetLoginURL 获取 OAuth2 授权登录跳转链接
func (h *AuthHandler) GetLoginURL(c *gin.Context) {
	state := c.Query("state")
	url, err := h.authSvc.GetOAuthLoginURL(state)
	if err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}
	response.OK(c, gin.H{"url": url})
}

// Callback 接收 OAuth2 回调 Code 换取 Token
func (h *AuthHandler) Callback(c *gin.Context) {
	var req struct {
		Code string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing authorization code")
		return
	}

	result, err := h.authSvc.HandleOAuthCallback(c.Request.Context(), req.Code)
	if err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	response.OK(c, result)
}

// Login 本地用户名密码登录
func (h *AuthHandler) Login(c *gin.Context) {
	var req struct {
		Username string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "请输入用户名和密码")
		return
	}

	result, err := h.authSvc.LocalLogin(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, err.Error())
		return
	}

	response.OK(c, result)
}

// DevLogin 开发模式一键模拟快速登录
func (h *AuthHandler) DevLogin(c *gin.Context) {
	var req struct {
		Role string `json:"role"` // admin / operator / viewer
	}
	_ = c.ShouldBindJSON(&req)

	result, err := h.authSvc.DevLogin(c.Request.Context(), req.Role)
	if err != nil {
		response.Fail(c, http.StatusForbidden, response.CodeBadRequest, err.Error())
		return
	}

	response.OK(c, result)
}

// GetCurrentUser 获取当前登录用户信息
func (h *AuthHandler) GetCurrentUser(c *gin.Context) {
	claimsVal, exists := c.Get("currentUser")
	if !exists {
		response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "unauthorized")
		return
	}

	claims, ok := claimsVal.(*auth.CustomClaims)
	if !ok {
		response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "invalid user claims")
		return
	}

	// 优先根据 UserID 查库获取最新资料，查不到则回退 claims
	if claims.UserID > 0 {
		if u, err := h.authSvc.GetUserByID(c.Request.Context(), claims.UserID); err == nil && u != nil {
			response.OK(c, u)
			return
		}
	}

	response.OK(c, gin.H{
		"username": claims.Username,
		"name":     claims.Name,
		"role":     claims.Role,
	})
}

// ChangePassword 修改自身密码
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	claimsVal, exists := c.Get("currentUser")
	if !exists {
		response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "unauthorized")
		return
	}
	claims, ok := claimsVal.(*auth.CustomClaims)
	if !ok || claims.UserID <= 0 {
		response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "invalid user credentials")
		return
	}

	var req struct {
		OldPassword string `json:"old_password" binding:"required"`
		NewPassword string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "请输入旧密码和新密码")
		return
	}

	if err := h.authSvc.ChangePassword(c.Request.Context(), claims.UserID, req.OldPassword, req.NewPassword); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	response.OK(c, gin.H{"message": "密码修改成功"})
}

// mustAdmin 校验当前用户是否具备 Admin 角色权限
func (h *AuthHandler) mustAdmin(c *gin.Context) (*auth.CustomClaims, bool) {
	claimsVal, exists := c.Get("currentUser")
	if !exists {
		response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "unauthorized")
		return nil, false
	}
	claims, ok := claimsVal.(*auth.CustomClaims)
	if !ok || claims.Role != user.RoleAdmin {
		response.Fail(c, http.StatusForbidden, response.CodeForbidden, "权限不足：仅管理员允许操作用户数据")
		return nil, false
	}
	return claims, true
}

// ListUsers 管理员查询用户列表
func (h *AuthHandler) ListUsers(c *gin.Context) {
	if _, ok := h.mustAdmin(c); !ok {
		return
	}

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	items, total, err := h.authSvc.ListUsers(c.Request.Context(), limit, offset)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{
		"items": items,
		"total": total,
	})
}

// CreateUser 管理员创建新用户
func (h *AuthHandler) CreateUser(c *gin.Context) {
	if _, ok := h.mustAdmin(c); !ok {
		return
	}

	var req service.CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "参数不完整：用户名、姓名和密码为必填项")
		return
	}

	newUser, err := h.authSvc.CreateUser(c.Request.Context(), req)
	if err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	response.OK(c, newUser)
}

// ResetPassword 管理员重置用户密码
func (h *AuthHandler) ResetPassword(c *gin.Context) {
	if _, ok := h.mustAdmin(c); !ok {
		return
	}

	idStr := c.Param("id")
	targetID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid user id")
		return
	}

	var req struct {
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "请输入新密码")
		return
	}

	if err := h.authSvc.ResetPassword(c.Request.Context(), targetID, req.Password); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	response.OK(c, gin.H{"message": "密码重置成功"})
}

// UpdateRole 管理员修改用户角色
func (h *AuthHandler) UpdateRole(c *gin.Context) {
	if _, ok := h.mustAdmin(c); !ok {
		return
	}

	idStr := c.Param("id")
	targetID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid user id")
		return
	}

	var req struct {
		Role user.Role `json:"role" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "请指定有效角色 (admin/operator/viewer)")
		return
	}

	if err := h.authSvc.UpdateUserRole(c.Request.Context(), targetID, req.Role); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	response.OK(c, gin.H{"message": "角色更新成功"})
}

// DeleteUser 管理员删除用户
func (h *AuthHandler) DeleteUser(c *gin.Context) {
	claims, ok := h.mustAdmin(c)
	if !ok {
		return
	}

	idStr := c.Param("id")
	targetID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid user id")
		return
	}

	if err := h.authSvc.DeleteUser(c.Request.Context(), claims.UserID, targetID); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	response.OK(c, gin.H{"message": "用户已成功删除"})
}

