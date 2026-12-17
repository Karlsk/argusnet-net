package handlers

import (
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/user"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

func TestUserAdminAuthorization(t *testing.T) {
	repo := repository.NewMemUserRepository()
	svc := service.NewAuthService(config.AuthConfig{}, repo)
	h := NewAuthHandler(svc)
	as := func(role user.Role, fn gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) { c.Set("currentUser", &auth.CustomClaims{UserID: 77, Role: role}); fn(c) }
	}
	for _, fn := range []gin.HandlerFunc{h.ListUsers, h.CreateUser, h.DeleteUser, h.UpdateRole, h.ResetPassword} {
		checkOperation(t, fn, "1", "", "{}", 401)
		checkOperation(t, as(user.RoleViewer, fn), "1", "", "{}", 403)
	}
	admin := user.RoleAdmin
	for _, fn := range []gin.HandlerFunc{h.DeleteUser, h.UpdateRole, h.ResetPassword} {
		checkOperation(t, as(admin, fn), "bad", "", "{}", 400)
	}
	checkOperation(t, h.GetConfig, "", "", "", 200)
	checkOperation(t, h.GetLoginURL, "", "", "", 400)
	checkOperation(t, h.Callback, "", "", "{}", 400)
	checkOperation(t, h.Callback, "", "", `{"code":"fixture"}`, 400)
	checkOperation(t, h.Login, "", "", "{}", 400)
	checkOperation(t, h.Login, "", "", `{"username":"unknown","password":"invalid"}`, 401)
	checkOperation(t, h.DevLogin, "", "", "{}", 403)
	checkOperation(t, h.GetCurrentUser, "", "", "", 401)
	checkOperation(t, h.ChangePassword, "", "", "{}", 401)
	checkOperation(t, as(admin, h.CreateUser), "", "", "{}", 400)
	body := checkOperation(t, as(admin, h.CreateUser), "", "", `{"username":"new","name":"Test","password":"fixture1"}`, 200)
	require.NotContains(t, body, "fixture1")
	u, err := repo.GetByUsername(t.Context(), "new")
	require.NoError(t, err)
	id := strconv.FormatInt(u.ID, 10)
	checkOperation(t, as(admin, h.ResetPassword), id, "", "{}", 400)
	checkOperation(t, as(admin, h.ResetPassword), id, "", `{"password":"short"}`, 400)
	checkOperation(t, as(admin, h.UpdateRole), id, "", "{}", 400)
	checkOperation(t, as(admin, h.UpdateRole), id, "", `{"role":"viewer"}`, 200)
	require.Contains(t, checkOperation(t, as(admin, h.ListUsers), "", "", "", 200), "viewer")
	checkOperation(t, as(admin, h.DeleteUser), "77", "", "", 400)
	checkOperation(t, as(admin, h.DeleteUser), id, "", "", 200)
}
