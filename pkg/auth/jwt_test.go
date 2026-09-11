package auth_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/user"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

func TestGenerateAndParseToken(t *testing.T) {
	secret := "test-secret-key-123456789012345678"
	testUser := &user.User{
		ID:       1001,
		Username: "admin_test",
		Name:     "Admin Tester",
		Role:     user.RoleAdmin,
	}

	tokenStr, err := auth.GenerateToken(testUser, secret, 2)
	require.NoError(t, err)
	require.NotEmpty(t, tokenStr)

	claims, err := auth.ParseToken(tokenStr, secret)
	require.NoError(t, err)
	assert.Equal(t, int64(1001), claims.UserID)
	assert.Equal(t, "admin_test", claims.Username)
	assert.Equal(t, "Admin Tester", claims.Name)
	assert.Equal(t, user.RoleAdmin, claims.Role)
}

func TestParseToken_InvalidSecret(t *testing.T) {
	secret1 := "secret-1-123456789012345678"
	secret2 := "secret-2-123456789012345678"
	testUser := &user.User{
		ID:       1002,
		Username: "ops_test",
		Name:     "Ops Tester",
		Role:     user.RoleOperator,
	}

	tokenStr, err := auth.GenerateToken(testUser, secret1, 1)
	require.NoError(t, err)

	_, err = auth.ParseToken(tokenStr, secret2)
	assert.Error(t, err)
}

func TestParseToken_Expired(t *testing.T) {
	secret := "secret-123456789012345678"
	testUser := &user.User{
		ID:       1003,
		Username: "expired_test",
		Role:     user.RoleViewer,
	}

	// 负时间即已过期
	tokenStr, err := auth.GenerateTokenWithDuration(testUser, secret, -1*time.Hour)
	require.NoError(t, err)

	_, err = auth.ParseToken(tokenStr, secret)
	assert.Error(t, err)
	assert.ErrorIs(t, err, auth.ErrTokenExpired)
}
