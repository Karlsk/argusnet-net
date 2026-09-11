// Package service 提供平台业务编排服务
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/user"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
)

var (
	ErrOAuthDisabled      = errors.New("oauth2 is not configured or enabled")
	ErrDevModeDisabled    = errors.New("dev mock login is disabled")
	ErrInvalidOAuthCode   = errors.New("invalid oauth authorization code")
	ErrInvalidCredentials = errors.New("用户名或密码错误")
)

// AuthPublicConfig 提供给前端展示的认证能力状态
type AuthPublicConfig struct {
	AuthEnabled   bool   `json:"auth_enabled"`
	DevMode       bool   `json:"dev_mode"`
	OAuthEnabled  bool   `json:"oauth_enabled"`
	OAuthProvider string `json:"oauth_provider"`
}

// LoginResult 登录成功后返回的凭据与用户信息
type LoginResult struct {
	Token string     `json:"token"`
	User  *user.User `json:"user"`
}

// AuthService 用户鉴权编排服务
type AuthService struct {
	cfg      config.AuthConfig
	userRepo repository.UserRepository
	oauthCfg *oauth2.Config
}

// NewAuthService 创建 AuthService 实例
func NewAuthService(cfg config.AuthConfig, userRepo repository.UserRepository) *AuthService {
	var oauthConfig *oauth2.Config
	if cfg.OAuth2.ClientID != "" && cfg.OAuth2.AuthURL != "" && cfg.OAuth2.TokenURL != "" {
		oauthConfig = &oauth2.Config{
			ClientID:     cfg.OAuth2.ClientID,
			ClientSecret: cfg.OAuth2.ClientSecret,
			RedirectURL:  cfg.OAuth2.RedirectURL,
			Scopes:       cfg.OAuth2.Scopes,
			Endpoint: oauth2.Endpoint{
				AuthURL:  cfg.OAuth2.AuthURL,
				TokenURL: cfg.OAuth2.TokenURL,
			},
		}
	}

	return &AuthService{
		cfg:      cfg,
		userRepo: userRepo,
		oauthCfg: oauthConfig,
	}
}

// GetPublicConfig 获取认证公开状态
func (s *AuthService) GetPublicConfig() AuthPublicConfig {
	return AuthPublicConfig{
		AuthEnabled:   s.cfg.Enabled,
		DevMode:       s.cfg.DevMode,
		OAuthEnabled:  s.oauthCfg != nil,
		OAuthProvider: s.cfg.OAuth2.Provider,
	}
}

// GetOAuthLoginURL 生成 OAuth2 授权跳转地址
func (s *AuthService) GetOAuthLoginURL(state string) (string, error) {
	if s.oauthCfg == nil {
		return "", ErrOAuthDisabled
	}
	if state == "" {
		state = fmt.Sprintf("state_%d", time.Now().UnixNano())
	}
	return s.oauthCfg.AuthCodeURL(state, oauth2.AccessTypeOffline), nil
}

// HandleOAuthCallback 接收授权码，换票、同步用户信息并签发本地 JWT
func (s *AuthService) HandleOAuthCallback(ctx context.Context, code string) (*LoginResult, error) {
	if s.oauthCfg == nil {
		return nil, ErrOAuthDisabled
	}

	token, err := s.oauthCfg.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOAuthCode, err)
	}

	// 若未配置 UserInfoURL，使用 Token 派生默认身份
	u := &user.User{
		Username:   "oauth_user",
		Name:       "OAuth User",
		Role:       user.RoleOperator,
		AuthSource: "oauth2",
	}

	if s.cfg.OAuth2.UserInfoURL != "" {
		client := s.oauthCfg.Client(ctx, token)
		resp, err := client.Get(s.cfg.OAuth2.UserInfoURL)
		if err == nil && resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			var info map[string]interface{}
			if err := json.Unmarshal(body, &info); err == nil {
				if sub, ok := info["sub"].(string); ok && sub != "" {
					u.OAuthSub = sub
				}
				if prefName, ok := info["preferred_username"].(string); ok && prefName != "" {
					u.Username = prefName
				} else if login, ok := info["login"].(string); ok && login != "" {
					u.Username = login // GitHub 常用
				} else if name, ok := info["name"].(string); ok && name != "" {
					u.Username = name
				}
				if name, ok := info["name"].(string); ok && name != "" {
					u.Name = name
				} else {
					u.Name = u.Username
				}
				if email, ok := info["email"].(string); ok {
					u.Email = email
				}
				if avatar, ok := info["avatar_url"].(string); ok {
					u.Avatar = avatar
				} else if pic, ok := info["picture"].(string); ok {
					u.Avatar = pic
				}
			}
		}
	}

	// 存入或更新本地用户仓储
	savedUser, err := s.userRepo.UpsertUser(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("save user profile: %w", err)
	}

	// 签发 JWT
	jwtToken, err := auth.GenerateToken(savedUser, s.cfg.JWTSecret, s.cfg.JWTExpireHours)
	if err != nil {
		return nil, fmt.Errorf("generate session token: %w", err)
	}

	return &LoginResult{
		Token: jwtToken,
		User:  savedUser,
	}, nil
}

// DevLogin 开发模式一键模拟登录
func (s *AuthService) DevLogin(ctx context.Context, requestedRole string) (*LoginResult, error) {
	if !s.cfg.DevMode {
		return nil, ErrDevModeDisabled
	}

	targetRole := user.RoleOperator
	username := "dev_operator"
	name := "网络运维工程师 (Dev)"

	switch requestedRole {
	case "admin":
		targetRole = user.RoleAdmin
		username = "dev_admin"
		name = "系统管理员 (Admin)"
	case "viewer":
		targetRole = user.RoleViewer
		username = "dev_viewer"
		name = "值班观察员 (Viewer)"
	}

	u := &user.User{
		Username:   username,
		Name:       name,
		Email:      fmt.Sprintf("%s@network-twin.local", username),
		Role:       targetRole,
		AuthSource: "mock",
	}

	savedUser, err := s.userRepo.UpsertUser(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("upsert dev user: %w", err)
	}

	jwtToken, err := auth.GenerateToken(savedUser, s.cfg.JWTSecret, s.cfg.JWTExpireHours)
	if err != nil {
		return nil, fmt.Errorf("generate dev session token: %w", err)
	}

	return &LoginResult{
		Token: jwtToken,
		User:  savedUser,
	}, nil
}

// GetUserByID 获取用户信息
func (s *AuthService) GetUserByID(ctx context.Context, id int64) (*user.User, error) {
	return s.userRepo.GetByID(ctx, id)
}

// LocalLogin 本地用户名密码认证
func (s *AuthService) LocalLogin(ctx context.Context, username, password string) (*LoginResult, error) {
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}

	u, err := s.userRepo.GetByUsername(ctx, username)
	if err != nil {
		return nil, ErrInvalidCredentials
	}

	if u.PasswordHash == "" {
		return nil, ErrInvalidCredentials
	}

	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}

	now := time.Now()
	u.LastLoginAt = &now
	savedUser, err := s.userRepo.UpsertUser(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("update user login state: %w", err)
	}

	token, err := auth.GenerateToken(savedUser, s.cfg.JWTSecret, s.cfg.JWTExpireHours)
	if err != nil {
		return nil, fmt.Errorf("generate login token: %w", err)
	}

	return &LoginResult{
		Token: token,
		User:  savedUser,
	}, nil
}

// EnsureDefaultAdmin 确保系统中至少存在一个默认超级管理员账号（admin / admin123）
func (s *AuthService) EnsureDefaultAdmin(ctx context.Context) error {
	existing, err := s.userRepo.GetByUsername(ctx, "admin")
	if err == nil && existing != nil {
		// 若已存在但没有密码，补充设置默认密码
		if existing.PasswordHash == "" {
			hash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
			if err != nil {
				return fmt.Errorf("hash default admin password: %w", err)
			}
			existing.PasswordHash = string(hash)
			if _, err := s.userRepo.UpsertUser(ctx, existing); err != nil {
				return fmt.Errorf("set admin default password: %w", err)
			}
		}
		return nil
	}

	if errors.Is(err, repository.ErrUserNotFound) {
		hash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("hash default admin password: %w", err)
		}

		admin := &user.User{
			Username:     "admin",
			Name:         "系统超级管理员",
			Email:        "admin@network-twin.local",
			Role:         user.RoleAdmin,
			AuthSource:   "local",
			PasswordHash: string(hash),
		}
		if _, err := s.userRepo.UpsertUser(ctx, admin); err != nil {
			return fmt.Errorf("init default admin user: %w", err)
		}
	}

	return nil
}

// 错误定义
var (
	ErrUserAlreadyExists    = errors.New("用户名已存在")
	ErrCannotDeleteSelf     = errors.New("禁止删除当前登录的自身账号")
	ErrPasswordTooShort     = errors.New("密码长度不能少于 6 位")
	ErrOldPasswordIncorrect = errors.New("原密码输入错误")
)

// ChangePassword 修改用户自身密码
func (s *AuthService) ChangePassword(ctx context.Context, userID int64, oldPassword, newPassword string) error {
	if len(newPassword) < 6 {
		return ErrPasswordTooShort
	}
	u, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}
	if u.PasswordHash == "" {
		return errors.New("该用户无本地密码，无法修改")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(oldPassword)); err != nil {
		return ErrOldPasswordIncorrect
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("generate password hash: %w", err)
	}
	return s.userRepo.UpdatePassword(ctx, userID, string(hash))
}

// CreateUserRequest 创建用户请求参数
type CreateUserRequest struct {
	Username string    `json:"username"`
	Name     string    `json:"name"`
	Email    string    `json:"email"`
	Role     user.Role `json:"role"`
	Password string    `json:"password"`
}

// CreateUser 管理员创建新本地用户
func (s *AuthService) CreateUser(ctx context.Context, req CreateUserRequest) (*user.User, error) {
	if req.Username == "" || req.Name == "" {
		return nil, errors.New("用户名和姓名不能为空")
	}
	if len(req.Password) < 6 {
		return nil, ErrPasswordTooShort
	}
	if req.Role == "" {
		req.Role = user.RoleOperator
	}

	// 检查用户名是否已存在
	if _, err := s.userRepo.GetByUsername(ctx, req.Username); err == nil {
		return nil, ErrUserAlreadyExists
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("generate password hash: %w", err)
	}

	newUser := &user.User{
		Username:     req.Username,
		Name:         req.Name,
		Email:        req.Email,
		Role:         req.Role,
		AuthSource:   "local",
		PasswordHash: string(hash),
	}

	saved, err := s.userRepo.UpsertUser(ctx, newUser)
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return saved, nil
}

// ListUsers 管理员分页查询用户列表
func (s *AuthService) ListUsers(ctx context.Context, limit, offset int) ([]*user.User, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	return s.userRepo.ListUsers(ctx, limit, offset)
}

// ResetPassword 管理员重置指定用户的密码
func (s *AuthService) ResetPassword(ctx context.Context, targetUserID int64, newPassword string) error {
	if len(newPassword) < 6 {
		return ErrPasswordTooShort
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}
	return s.userRepo.UpdatePassword(ctx, targetUserID, string(hash))
}

// UpdateUserRole 管理员修改指定用户的角色
func (s *AuthService) UpdateUserRole(ctx context.Context, targetUserID int64, role user.Role) error {
	return s.userRepo.UpdateRole(ctx, targetUserID, role)
}

// DeleteUser 管理员删除用户（禁止删除自身）
func (s *AuthService) DeleteUser(ctx context.Context, currentUserID, targetUserID int64) error {
	if currentUserID > 0 && currentUserID == targetUserID {
		return ErrCannotDeleteSelf
	}
	return s.userRepo.DeleteUser(ctx, targetUserID)
}

