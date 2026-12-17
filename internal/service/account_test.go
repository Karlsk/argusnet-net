package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/user"
)

func TestLocalAccountLifecycle(t *testing.T) {
	c := t.Context()
	s := NewAuthService(config.AuthConfig{JWTSecret: "fixture", JWTExpireHours: 1}, repository.NewMemUserRepository())
	require.NoError(t, s.EnsureDefaultAdmin(c))
	require.NoError(t, s.EnsureDefaultAdmin(c))
	_, err := s.DevLogin(c, "admin")
	require.ErrorIs(t, err, ErrDevModeDisabled)
	_, err = s.GetOAuthLoginURL("")
	require.ErrorIs(t, err, ErrOAuthDisabled)
	_, err = s.HandleOAuthCallback(c, "")
	require.ErrorIs(t, err, ErrOAuthDisabled)
	req := CreateUserRequest{Username: "reader", Name: "Reader", Password: "fixture1"}
	u, err := s.CreateUser(c, req)
	require.NoError(t, err)
	require.Equal(t, user.RoleOperator, u.Role)
	_, err = s.CreateUser(c, req)
	require.ErrorIs(t, err, ErrUserAlreadyExists)
	_, err = s.CreateUser(c, CreateUserRequest{})
	require.Error(t, err)
	req.Password = "x"
	_, err = s.CreateUser(c, req)
	require.ErrorIs(t, err, ErrPasswordTooShort)
	for _, name := range []string{"", "absent", "reader"} {
		_, err = s.LocalLogin(c, name, "wrong")
		require.ErrorIs(t, err, ErrInvalidCredentials)
	}
	require.ErrorIs(t, s.ChangePassword(c, u.ID, "wrong", "fixture2"), ErrOldPasswordIncorrect)
	require.ErrorIs(t, s.ChangePassword(c, u.ID, "wrong", "x"), ErrPasswordTooShort)
	require.NoError(t, s.ChangePassword(c, u.ID, "fixture1", "fixture2"))
	require.ErrorIs(t, s.ResetPassword(c, u.ID, "x"), ErrPasswordTooShort)
	require.NoError(t, s.ResetPassword(c, u.ID, "fixture3"))
	res, err := s.LocalLogin(c, "reader", "fixture3")
	require.NoError(t, err)
	require.NotEmpty(t, res.Token)
	require.NoError(t, s.UpdateUserRole(c, u.ID, user.RoleViewer))
	got, err := s.GetUserByID(c, u.ID)
	require.NoError(t, err)
	require.Equal(t, user.RoleViewer, got.Role)
	_, count, err := s.ListUsers(c, 0, -1)
	require.NoError(t, err)
	require.Equal(t, 2, count)
	require.ErrorIs(t, s.DeleteUser(c, u.ID, u.ID), ErrCannotDeleteSelf)
	require.NoError(t, s.DeleteUser(c, 0, u.ID))
}
func TestFederatedAndDevAccounts(t *testing.T) {
	c := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			w.Write([]byte(`{"access_token":"fixture","token_type":"Bearer"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer fixture" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"preferred_username":"operator","name":"Example","email":"test@example.invalid","sub":"fixture-id","picture":"pic"}`))
	}))
	defer srv.Close()
	cfg := config.AuthConfig{DevMode: true, JWTSecret: "fixture", JWTExpireHours: 1}
	cfg.OAuth2.ClientID = "app"
	cfg.OAuth2.AuthURL = srv.URL + "/auth"
	cfg.OAuth2.TokenURL = srv.URL + "/token"
	cfg.OAuth2.UserInfoURL = srv.URL + "/profile"
	s := NewAuthService(cfg, repository.NewMemUserRepository())
	require.True(t, s.GetPublicConfig().OAuthEnabled)
	url, err := s.GetOAuthLoginURL("")
	require.NoError(t, err)
	require.Contains(t, url, "state=")
	res, err := s.HandleOAuthCallback(c, "fixture")
	require.NoError(t, err)
	require.Equal(t, "fixture-id", res.User.OAuthSub)
	_, err = s.LocalLogin(c, res.User.Username, "wrong")
	require.ErrorIs(t, err, ErrInvalidCredentials)
	require.Error(t, s.ChangePassword(c, res.User.ID, "wrong", "fixture2"))
	for _, role := range []string{"admin", "operator", "viewer"} {
		r, err := s.DevLogin(c, role)
		require.NoError(t, err)
		require.Equal(t, role, string(r.User.Role))
	}
}
