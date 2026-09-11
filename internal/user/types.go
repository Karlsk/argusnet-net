// Package user 提供平台用户模型与权限定义
package user

import "time"

// Role 用户角色定义
type Role string

const (
	RoleAdmin    Role = "admin"    // 超级管理员，拥有全部权限
	RoleOperator Role = "operator" // 运维工程师，允许执行同步、排障、下发自愈预案
	RoleViewer   Role = "viewer"   // 观察员，只读查看拓扑、告警与报告
)

// User 平台用户模型
type User struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	Name        string     `json:"name"`
	Email       string     `json:"email"`
	Avatar      string     `json:"avatar"`
	Role        Role       `json:"role"`
	AuthSource  string     `json:"auth_source"` // oauth2 / local / mock
	OAuthSub    string     `json:"oauth_sub,omitempty"`
	PasswordHash string     `json:"-"`          // 本地认证密码 bcrypt 哈希，禁止序列化泄露
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
}

// UserClaims JWT Claims 载荷
type UserClaims struct {
	UserID   int64  `json:"uid"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     Role   `json:"role"`
}
