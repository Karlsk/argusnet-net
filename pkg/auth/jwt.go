// Package auth 提供平台轻量级 JWT 签发与验证工具
package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gitlab.com/pml/network-digital-twin/internal/user"
)

var (
	ErrInvalidToken = errors.New("invalid or expired token")
	ErrTokenExpired = errors.New("token has expired")
)

// CustomClaims 扩展 RegisteredClaims，携带平台用户信息
type CustomClaims struct {
	UserID   int64     `json:"uid"`
	Username string    `json:"username"`
	Name     string    `json:"name"`
	Role     user.Role `json:"role"`
	jwt.RegisteredClaims
}

// GenerateToken 签发 JWT（按小时）
func GenerateToken(u *user.User, secret string, expireHours int) (string, error) {
	if expireHours <= 0 {
		expireHours = 24
	}
	return GenerateTokenWithDuration(u, secret, time.Duration(expireHours)*time.Hour)
}

// GenerateTokenWithDuration 签发 JWT（按时间跨度，方便测试或特殊过期设定）
func GenerateTokenWithDuration(u *user.User, secret string, d time.Duration) (string, error) {
	now := time.Now()
	expiresAt := now.Add(d)

	claims := CustomClaims{
		UserID:   u.ID,
		Username: u.Username,
		Name:     u.Name,
		Role:     u.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now.Add(-1 * time.Minute)), // 允许小范围时钟偏差
			Issuer:    "network-digital-twin",
			Subject:   u.Username,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(secret))
	if err != nil {
		return "", fmt.Errorf("sign jwt: %w", err)
	}

	return tokenString, nil
}

// ParseToken 解析并校验 JWT
func ParseToken(tokenString string, secret string) (*CustomClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &CustomClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(secret), nil
	})

	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, ErrTokenExpired
		}
		return nil, ErrInvalidToken
	}

	if claims, ok := token.Claims.(*CustomClaims); ok && token.Valid {
		return claims, nil
	}

	return nil, ErrInvalidToken
}
