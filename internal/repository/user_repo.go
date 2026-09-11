// Package repository 提供持久化仓储实现
package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"gitlab.com/pml/network-digital-twin/internal/user"
)

var (
	// ErrUserNotFound 用户不存在
	ErrUserNotFound = errors.New("user not found")
)

// UserRepository 用户仓储接口
type UserRepository interface {
	GetByID(ctx context.Context, id int64) (*user.User, error)
	GetByUsername(ctx context.Context, username string) (*user.User, error)
	GetByOAuthSub(ctx context.Context, sub string) (*user.User, error)
	UpsertUser(ctx context.Context, u *user.User) (*user.User, error)
	UpdatePassword(ctx context.Context, id int64, passwordHash string) error
	UpdateRole(ctx context.Context, id int64, role user.Role) error
	DeleteUser(ctx context.Context, id int64) error
	ListUsers(ctx context.Context, limit, offset int) ([]*user.User, int, error)
}

// PGUserRepository PostgreSQL 实现
type PGUserRepository struct {
	pool *pgxpool.Pool
}

// NewPGUserRepository 创建 PGUserRepository 实例
func NewPGUserRepository(pool *pgxpool.Pool) *PGUserRepository {
	return &PGUserRepository{pool: pool}
}

// GetByID 根据 ID 查询用户
func (r *PGUserRepository) GetByID(ctx context.Context, id int64) (*user.User, error) {
	query := `
		SELECT id, username, name, COALESCE(email, ''), COALESCE(avatar, ''), role, auth_source, COALESCE(oauth_sub, ''), COALESCE(password_hash, ''), created_at, updated_at, last_login_at
		FROM users
		WHERE id = $1
	`
	var u user.User
	var roleStr string
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&u.ID,
		&u.Username,
		&u.Name,
		&u.Email,
		&u.Avatar,
		&roleStr,
		&u.AuthSource,
		&u.OAuthSub,
		&u.PasswordHash,
		&u.CreatedAt,
		&u.UpdatedAt,
		&u.LastLoginAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user by id %d: %w", id, err)
	}
	u.Role = user.Role(roleStr)
	return &u, nil
}

// GetByUsername 根据用户名查询
func (r *PGUserRepository) GetByUsername(ctx context.Context, username string) (*user.User, error) {
	query := `
		SELECT id, username, name, COALESCE(email, ''), COALESCE(avatar, ''), role, auth_source, COALESCE(oauth_sub, ''), COALESCE(password_hash, ''), created_at, updated_at, last_login_at
		FROM users
		WHERE username = $1
	`
	var u user.User
	var roleStr string
	err := r.pool.QueryRow(ctx, query, username).Scan(
		&u.ID,
		&u.Username,
		&u.Name,
		&u.Email,
		&u.Avatar,
		&roleStr,
		&u.AuthSource,
		&u.OAuthSub,
		&u.PasswordHash,
		&u.CreatedAt,
		&u.UpdatedAt,
		&u.LastLoginAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user by username %s: %w", username, err)
	}
	u.Role = user.Role(roleStr)
	return &u, nil
}

// GetByOAuthSub 根据 OAuth IdP Subject 标识查询
func (r *PGUserRepository) GetByOAuthSub(ctx context.Context, sub string) (*user.User, error) {
	query := `
		SELECT id, username, name, COALESCE(email, ''), COALESCE(avatar, ''), role, auth_source, COALESCE(oauth_sub, ''), COALESCE(password_hash, ''), created_at, updated_at, last_login_at
		FROM users
		WHERE oauth_sub = $1
	`
	var u user.User
	var roleStr string
	err := r.pool.QueryRow(ctx, query, sub).Scan(
		&u.ID,
		&u.Username,
		&u.Name,
		&u.Email,
		&u.Avatar,
		&roleStr,
		&u.AuthSource,
		&u.OAuthSub,
		&u.PasswordHash,
		&u.CreatedAt,
		&u.UpdatedAt,
		&u.LastLoginAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user by oauth_sub %s: %w", sub, err)
	}
	u.Role = user.Role(roleStr)
	return &u, nil
}

// UpsertUser 创建或更新用户（以 username 冲突为更新依据）
func (r *PGUserRepository) UpsertUser(ctx context.Context, u *user.User) (*user.User, error) {
	now := time.Now()
	query := `
		INSERT INTO users (username, name, email, avatar, role, auth_source, oauth_sub, password_hash, created_at, updated_at, last_login_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (username) DO UPDATE SET
			name = EXCLUDED.name,
			email = COALESCE(EXCLUDED.email, users.email),
			avatar = COALESCE(EXCLUDED.avatar, users.avatar),
			oauth_sub = COALESCE(EXCLUDED.oauth_sub, users.oauth_sub),
			password_hash = CASE WHEN EXCLUDED.password_hash != '' THEN EXCLUDED.password_hash ELSE users.password_hash END,
			updated_at = EXCLUDED.updated_at,
			last_login_at = EXCLUDED.last_login_at
		RETURNING id, username, name, COALESCE(email, ''), COALESCE(avatar, ''), role, auth_source, COALESCE(oauth_sub, ''), COALESCE(password_hash, ''), created_at, updated_at, last_login_at
	`
	var saved user.User
	var roleStr string
	err := r.pool.QueryRow(ctx, query,
		u.Username,
		u.Name,
		u.Email,
		u.Avatar,
		string(u.Role),
		u.AuthSource,
		u.OAuthSub,
		u.PasswordHash,
		now,
		now,
		now,
	).Scan(
		&saved.ID,
		&saved.Username,
		&saved.Name,
		&saved.Email,
		&saved.Avatar,
		&roleStr,
		&saved.AuthSource,
		&saved.OAuthSub,
		&saved.PasswordHash,
		&saved.CreatedAt,
		&saved.UpdatedAt,
		&saved.LastLoginAt,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}
	saved.Role = user.Role(roleStr)
	return &saved, nil
}

// UpdatePassword 更新用户密码哈希
func (r *PGUserRepository) UpdatePassword(ctx context.Context, id int64, passwordHash string) error {
	query := `UPDATE users SET password_hash = $1, updated_at = NOW() WHERE id = $2`
	tag, err := r.pool.Exec(ctx, query, passwordHash, id)
	if err != nil {
		return fmt.Errorf("update user password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

// ListUsers 分页查询用户列表
func (r *PGUserRepository) ListUsers(ctx context.Context, limit, offset int) ([]*user.User, int, error) {
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}

	query := `
		SELECT id, username, name, COALESCE(email, ''), COALESCE(avatar, ''), role, auth_source, COALESCE(oauth_sub, ''), COALESCE(password_hash, ''), created_at, updated_at, last_login_at
		FROM users
		ORDER BY id ASC
		LIMIT $1 OFFSET $2
	`
	rows, err := r.pool.Query(ctx, query, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	var list []*user.User
	for rows.Next() {
		var u user.User
		var roleStr string
		if err := rows.Scan(
			&u.ID,
			&u.Username,
			&u.Name,
			&u.Email,
			&u.Avatar,
			&roleStr,
			&u.AuthSource,
			&u.OAuthSub,
			&u.PasswordHash,
			&u.CreatedAt,
			&u.UpdatedAt,
			&u.LastLoginAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan user: %w", err)
		}
		u.Role = user.Role(roleStr)
		list = append(list, &u)
	}
	return list, total, nil
}

// UpdateRole 更新用户角色
func (r *PGUserRepository) UpdateRole(ctx context.Context, id int64, role user.Role) error {
	query := `UPDATE users SET role = $1, updated_at = NOW() WHERE id = $2`
	tag, err := r.pool.Exec(ctx, query, string(role), id)
	if err != nil {
		return fmt.Errorf("update user role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

// DeleteUser 删除指定用户
func (r *PGUserRepository) DeleteUser(ctx context.Context, id int64) error {
	query := `DELETE FROM users WHERE id = $1`
	tag, err := r.pool.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

// MemUserRepository 内存版用户仓储实现
type MemUserRepository struct {
	mu     sync.RWMutex
	users  map[int64]*user.User
	nextID int64
}

// NewMemUserRepository 创建内存版用户仓储
func NewMemUserRepository() *MemUserRepository {
	return &MemUserRepository{
		users:  make(map[int64]*user.User),
		nextID: 1,
	}
}

func (m *MemUserRepository) GetByID(_ context.Context, id int64) (*user.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	return u, nil
}

func (m *MemUserRepository) GetByUsername(_ context.Context, username string) (*user.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, u := range m.users {
		if u.Username == username {
			return u, nil
		}
	}
	return nil, ErrUserNotFound
}

func (m *MemUserRepository) GetByOAuthSub(_ context.Context, sub string) (*user.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, u := range m.users {
		if u.OAuthSub == sub {
			return u, nil
		}
	}
	return nil, ErrUserNotFound
}

func (m *MemUserRepository) UpsertUser(_ context.Context, u *user.User) (*user.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	for _, existing := range m.users {
		if existing.Username == u.Username {
			existing.Name = u.Name
			if u.Email != "" {
				existing.Email = u.Email
			}
			if u.Avatar != "" {
				existing.Avatar = u.Avatar
			}
			if u.OAuthSub != "" {
				existing.OAuthSub = u.OAuthSub
			}
			if u.PasswordHash != "" {
				existing.PasswordHash = u.PasswordHash
			}
			existing.UpdatedAt = now
			existing.LastLoginAt = &now
			return existing, nil
		}
	}

	cloned := *u
	cloned.ID = m.nextID
	m.nextID++
	cloned.CreatedAt = now
	cloned.UpdatedAt = now
	cloned.LastLoginAt = &now
	m.users[cloned.ID] = &cloned
	return &cloned, nil
}

func (m *MemUserRepository) UpdatePassword(_ context.Context, id int64, passwordHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return ErrUserNotFound
	}
	u.PasswordHash = passwordHash
	u.UpdatedAt = time.Now()
	return nil
}

func (m *MemUserRepository) ListUsers(_ context.Context, limit, offset int) ([]*user.User, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var all []*user.User
	for _, u := range m.users {
		all = append(all, u)
	}
	total := len(all)
	if offset >= total {
		return []*user.User{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

func (m *MemUserRepository) UpdateRole(_ context.Context, id int64, role user.Role) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return ErrUserNotFound
	}
	u.Role = role
	u.UpdatedAt = time.Now()
	return nil
}

func (m *MemUserRepository) DeleteUser(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[id]; !ok {
		return ErrUserNotFound
	}
	delete(m.users, id)
	return nil
}
