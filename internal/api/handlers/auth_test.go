package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/api/middleware"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

func setupAuthRouter() (*gin.Engine, *service.AuthService, config.AuthConfig) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	authCfg := config.AuthConfig{
		Enabled:        true,
		JWTSecret:      "test-secret-key-32-bytes-long-for-jwt",
		JWTExpireHours: 1,
		DevMode:        true,
		APIKeys:        []string{"test-valid-api-key"},
	}

	userRepo := repository.NewMemUserRepository()
	authSvc := service.NewAuthService(authCfg, userRepo)
	_ = authSvc.EnsureDefaultAdmin(context.Background())
	authH := handlers.NewAuthHandler(authSvc)

	// 中间件
	r.Use(middleware.Auth(authCfg))

	v1 := r.Group("/api/v1")
	{
		v1.GET("/auth/config", authH.GetConfig)
		v1.GET("/auth/login-url", authH.GetLoginURL)
		v1.POST("/auth/login", authH.Login)
		v1.POST("/auth/callback", authH.Callback)
		v1.POST("/auth/dev-login", authH.DevLogin)
		v1.GET("/auth/me", authH.GetCurrentUser)
		v1.POST("/auth/change-password", authH.ChangePassword)

		v1.GET("/users", authH.ListUsers)
		v1.POST("/users", authH.CreateUser)
		v1.PUT("/users/:id/password", authH.ResetPassword)
		v1.PUT("/users/:id/role", authH.UpdateRole)
		v1.DELETE("/users/:id", authH.DeleteUser)

		// 受保护的测试接口
		v1.GET("/test/protected", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"message": "access granted"})
		})
	}

	return r, authSvc, authCfg
}

func TestAuth_DevLoginAndAccess(t *testing.T) {
	router, _, _ := setupAuthRouter()

	// 1. 未登录访问受保护接口 -> 401
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/test/protected", nil)
	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	assert.Equal(t, http.StatusUnauthorized, w1.Code)

	// 2. 模拟开发模式登录
	loginBody := map[string]string{"role": "admin"}
	jsonBody, _ := json.Marshal(loginBody)
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/dev-login", bytes.NewReader(jsonBody))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusOK, w2.Code)

	var loginResp struct {
		Code int `json:"code"`
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	err := json.Unmarshal(w2.Body.Bytes(), &loginResp)
	require.NoError(t, err)
	token := loginResp.Data.Token
	require.NotEmpty(t, token)

	// 3. 携带 Token 访问受保护接口 -> 200
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/test/protected", nil)
	req3.Header.Set("Authorization", "Bearer "+token)
	w3 := httptest.NewRecorder()
	router.ServeHTTP(w3, req3)
	assert.Equal(t, http.StatusOK, w3.Code)

	// 4. 访问 /auth/me 获取当前身份
	req4 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req4.Header.Set("Authorization", "Bearer "+token)
	w4 := httptest.NewRecorder()
	router.ServeHTTP(w4, req4)
	assert.Equal(t, http.StatusOK, w4.Code)
}

func TestAuth_LocalLogin(t *testing.T) {
	router, _, _ := setupAuthRouter()

	// 1. 错误密码登录 -> 401
	wrongBody := map[string]string{"username": "admin", "password": "wrongpassword"}
	wrongJSON, _ := json.Marshal(wrongBody)
	reqWrong := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(wrongJSON))
	reqWrong.Header.Set("Content-Type", "application/json")
	wWrong := httptest.NewRecorder()
	router.ServeHTTP(wWrong, reqWrong)
	assert.Equal(t, http.StatusUnauthorized, wWrong.Code)

	// 2. 正确密码登录 -> 200
	correctBody := map[string]string{"username": "admin", "password": "admin123"}
	correctJSON, _ := json.Marshal(correctBody)
	reqCorrect := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(correctJSON))
	reqCorrect.Header.Set("Content-Type", "application/json")
	wCorrect := httptest.NewRecorder()
	router.ServeHTTP(wCorrect, reqCorrect)
	assert.Equal(t, http.StatusOK, wCorrect.Code)

	var loginResp struct {
		Code int `json:"code"`
		Data struct {
			Token string `json:"token"`
			User  struct {
				Username string `json:"username"`
				Role     string `json:"role"`
			} `json:"user"`
		} `json:"data"`
	}
	err := json.Unmarshal(wCorrect.Body.Bytes(), &loginResp)
	require.NoError(t, err)
	assert.NotEmpty(t, loginResp.Data.Token)
	assert.Equal(t, "admin", loginResp.Data.User.Username)
	assert.Equal(t, "admin", loginResp.Data.User.Role)

	// 3. 用获取到的 Token 访问 /auth/me
	reqMe := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	reqMe.Header.Set("Authorization", "Bearer "+loginResp.Data.Token)
	wMe := httptest.NewRecorder()
	router.ServeHTTP(wMe, reqMe)
	assert.Equal(t, http.StatusOK, wMe.Code)
}

func TestAuth_APIKeyAccess(t *testing.T) {
	router, _, _ := setupAuthRouter()

	// 携带合法 X-API-Key 访问受保护端点
	req := httptest.NewRequest(http.MethodGet, "/api/v1/test/protected", nil)
	req.Header.Set("X-API-Key", "test-valid-api-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestAuth_ChangePasswordAndUserManagement(t *testing.T) {
	router, _, _ := setupAuthRouter()

	// 1. 先用默认管理员登录
	loginBody := map[string]string{"username": "admin", "password": "admin123"}
	loginJSON, _ := json.Marshal(loginBody)
	reqLogin := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginJSON))
	reqLogin.Header.Set("Content-Type", "application/json")
	wLogin := httptest.NewRecorder()
	router.ServeHTTP(wLogin, reqLogin)
	require.Equal(t, http.StatusOK, wLogin.Code)

	var loginResp struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wLogin.Body.Bytes(), &loginResp)
	adminToken := loginResp.Data.Token
	require.NotEmpty(t, adminToken)

	// 2. 修改密码：旧密码错误测试
	wrongPassBody := map[string]string{"old_password": "bad", "new_password": "newadminpass123"}
	wrongPassJSON, _ := json.Marshal(wrongPassBody)
	reqWrongPass := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", bytes.NewReader(wrongPassJSON))
	reqWrongPass.Header.Set("Authorization", "Bearer "+adminToken)
	reqWrongPass.Header.Set("Content-Type", "application/json")
	wWrongPass := httptest.NewRecorder()
	router.ServeHTTP(wWrongPass, reqWrongPass)
	assert.Equal(t, http.StatusBadRequest, wWrongPass.Code)

	// 3. 修改密码：正确修改
	rightPassBody := map[string]string{"old_password": "admin123", "new_password": "newadminpass123"}
	rightPassJSON, _ := json.Marshal(rightPassBody)
	reqRightPass := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", bytes.NewReader(rightPassJSON))
	reqRightPass.Header.Set("Authorization", "Bearer "+adminToken)
	reqRightPass.Header.Set("Content-Type", "application/json")
	wRightPass := httptest.NewRecorder()
	router.ServeHTTP(wRightPass, reqRightPass)
	assert.Equal(t, http.StatusOK, wRightPass.Code)

	// 4. 用新密码重新登录验证
	reloginBody := map[string]string{"username": "admin", "password": "newadminpass123"}
	reloginJSON, _ := json.Marshal(reloginBody)
	reqRelogin := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(reloginJSON))
	reqRelogin.Header.Set("Content-Type", "application/json")
	wRelogin := httptest.NewRecorder()
	router.ServeHTTP(wRelogin, reqRelogin)
	assert.Equal(t, http.StatusOK, wRelogin.Code)

	// 5. 管理员新建用户
	createUserBody := map[string]string{
		"username": "op_test",
		"name":     "测试运维员",
		"role":     "operator",
		"password": "password123",
	}
	createUserJSON, _ := json.Marshal(createUserBody)
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewReader(createUserJSON))
	reqCreate.Header.Set("Authorization", "Bearer "+adminToken)
	reqCreate.Header.Set("Content-Type", "application/json")
	wCreate := httptest.NewRecorder()
	router.ServeHTTP(wCreate, reqCreate)
	assert.Equal(t, http.StatusOK, wCreate.Code)

	var createResp struct {
		Data struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wCreate.Body.Bytes(), &createResp)
	createdID := createResp.Data.ID
	assert.True(t, createdID > 0)
	assert.Equal(t, "op_test", createResp.Data.Username)

	// 6. 管理员查询用户列表
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	reqList.Header.Set("Authorization", "Bearer "+adminToken)
	wList := httptest.NewRecorder()
	router.ServeHTTP(wList, reqList)
	assert.Equal(t, http.StatusOK, wList.Code)

	// 7. 管理员重置新用户密码
	resetBody := map[string]string{"password": "newpassword456"}
	resetJSON, _ := json.Marshal(resetBody)
	reqReset := httptest.NewRequest(http.MethodPut, "/api/v1/users/2/password", bytes.NewReader(resetJSON))
	reqReset.Header.Set("Authorization", "Bearer "+adminToken)
	reqReset.Header.Set("Content-Type", "application/json")
	wReset := httptest.NewRecorder()
	router.ServeHTTP(wReset, reqReset)
	assert.Equal(t, http.StatusOK, wReset.Code)

	// 8. 管理员修改新用户角色为 viewer
	roleBody := map[string]string{"role": "viewer"}
	roleJSON, _ := json.Marshal(roleBody)
	reqRole := httptest.NewRequest(http.MethodPut, "/api/v1/users/2/role", bytes.NewReader(roleJSON))
	reqRole.Header.Set("Authorization", "Bearer "+adminToken)
	reqRole.Header.Set("Content-Type", "application/json")
	wRole := httptest.NewRecorder()
	router.ServeHTTP(wRole, reqRole)
	assert.Equal(t, http.StatusOK, wRole.Code)

	// 9. 管理员删除新用户
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/v1/users/2", nil)
	reqDel.Header.Set("Authorization", "Bearer "+adminToken)
	wDel := httptest.NewRecorder()
	router.ServeHTTP(wDel, reqDel)
	assert.Equal(t, http.StatusOK, wDel.Code)
}

