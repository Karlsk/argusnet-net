// Package controller 实现 Controller Connector 及统一 API 适配层。
// client.go 定义 ControllerClient 主体：Token 自动管理 + 设备缓存。
// Connector（拓扑同步）和 MCP（按需查询）共享此 Client。
package controller

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/des"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"gitlab.com/pml/network-digital-twin/internal/connector"
)

// ControllerClient 骨干网操作系统 REST API 统一客户端。
// Token 自动管理（过期刷新 + 60s 缓冲），所有 API 调用前自动 ensureToken。
type ControllerClient struct {
	http    *connector.HTTPClient
	name    string
	baseURL string // API 基地址，供 Metadata 使用

	// API 路径配置（可从 YAML config.api_paths 覆盖）
	apiPaths ControllerAPIPaths
	// 可选凭据字段名映射（可从 YAML config.credential_field_map 覆盖）
	credentialFieldMap map[string]string

	// Token 管理
	tokenURL     string
	username     string
	password     string // 明文密码
	deviceID     string
	desSecretKey string // 3DES 密钥（24 字节）
	token        string
	tokenExp     time.Time

	// 设备缓存（ISIS/BGP 依赖 Device 的 vendor 信息）
	cachedDevices []DeviceInfo
	cacheTime     time.Time
	cacheTTL      time.Duration

	mu sync.Mutex // 保护 token 和缓存字段
}

// NewControllerClient 创建 ControllerClient 实例。
// 从 cfg 解析: token_url, username, password/password_env, device_id, des_secret_key。
func NewControllerClient(name string, client *connector.HTTPClient, cfg map[string]any) *ControllerClient {
	tokenURL, _ := cfg["token_url"].(string)
	if tokenURL == "" {
		tokenURL = "/oauth/token"
	}
	username, _ := cfg["username"].(string)
	// password 优先直接值，其次环境变量
	password, _ := cfg["password"].(string)
	if password == "" {
		if env, ok := cfg["password_env"].(string); ok && env != "" {
			password = os.Getenv(env)
		}
	}
	deviceID, _ := cfg["device_id"].(string)
	if strings.TrimSpace(deviceID) == "" {
		deviceID = uuid.NewString()
	}
	baseURL, _ := cfg["base_url"].(string)
	desSecretKey, _ := cfg["des_secret_key"].(string)
	if desSecretKey == "" {
		desSecretKey = "9mng65v8jf4lxn93nabf981m" // 默认密钥
	}

	// 解析 api_paths 与可选 credential_field_map 配置
	apiPaths := parseAPIPaths(cfg)
	credFieldMap := parseStringMap(cfg, "credential_field_map")

	slog.Info("NewControllerClient parsed config",
		"name", name,
		"username", username,
		"password_len", len(password),
		"device_id", deviceID,
		"token_url", tokenURL,
		"base_url", baseURL,
		"cfg_keys", mapKeys(cfg),
	)

	return &ControllerClient{
		http:               client,
		name:               name,
		baseURL:            baseURL,
		apiPaths:           apiPaths,
		credentialFieldMap: credFieldMap,
		tokenURL:           tokenURL,
		username:           username,
		password:           password,
		deviceID:           deviceID,
		desSecretKey:       desSecretKey,
		cacheTTL:           5 * time.Minute,
	}
}

func parseStringMap(cfg map[string]any, key string) map[string]string {
	raw, ok := cfg[key]
	if !ok {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			out[k] = strings.TrimSpace(s)
		}
	}
	return out
}

// mapKeys 返回 map 的所有 key，用于调试日志。
func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// ──────────────────────────────
// Token 管理
// ──────────────────────────────

// encryptPassword 使用 3DES/CBC/PKCS5Padding 加密密码。
// IV = SHA256(secretKey)[:8]
func encryptPassword(secretKey, plaintext string) (string, error) {
	key := []byte(secretKey)
	if len(key) != 24 {
		return "", fmt.Errorf("des secret key must be 24 bytes, got %d", len(key))
	}

	block, err := des.NewTripleDESCipher(key)
	if err != nil {
		return "", fmt.Errorf("create 3des cipher: %w", err)
	}

	// IV = SHA256(key)[:8]
	hash := sha256.Sum256(key)
	iv := hash[:8]

	// PKCS5 padding
	padding := block.BlockSize() - len(plaintext)%block.BlockSize()
	padded := make([]byte, len(plaintext)+padding)
	copy(padded, plaintext)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padding)
	}

	// CBC encrypt
	ciphertext := make([]byte, len(padded))
	mode := cipher.NewCBCEncrypter(block, iv)
	mode.CryptBlocks(ciphertext, padded)

	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// ensureToken 检查 Token 是否有效，过期则自动刷新。
// 预留 60 秒缓冲，避免临界过期。
func (c *ControllerClient) ensureToken(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.token != "" && time.Now().Before(c.tokenExp.Add(-60*time.Second)) {
		return nil // Token 仍有效
	}

	return c.fetchTokenLocked(ctx)
}

func (c *ControllerClient) currentToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

// refreshTokenOnUnauthorized 在业务请求收到 401 时强制刷新 Token（并发安全去重，防止登录风暴）。
func (c *ControllerClient) refreshTokenOnUnauthorized(ctx context.Context, failedToken string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.token != "" && c.token != failedToken {
		return nil
	}
	c.token = ""
	c.tokenExp = time.Time{}
	slog.Warn("controller api returned 401, forcing token refresh", "connector", c.name)
	return c.fetchTokenLocked(ctx)
}

// doGet 执行带自动鉴权与 401 单次刷新重试的 GET 请求。
func (c *ControllerClient) doGet(ctx context.Context, path string) (*http.Response, error) {
	if err := c.ensureToken(ctx); err != nil {
		return nil, err
	}
	usedToken := c.currentToken()

	resp, err := c.http.Get(ctx, path)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}
	_ = resp.Body.Close()

	if err := c.refreshTokenOnUnauthorized(ctx, usedToken); err != nil {
		return nil, err
	}
	return c.http.Get(ctx, path)
}

// doPostJSON 执行带自动鉴权与 401 单次刷新重试的 POST JSON 请求。
func (c *ControllerClient) doPostJSON(ctx context.Context, path string, body []byte) (*http.Response, error) {
	if err := c.ensureToken(ctx); err != nil {
		return nil, err
	}
	usedToken := c.currentToken()

	resp, err := c.http.PostJSON(ctx, path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}
	_ = resp.Body.Close()

	if err := c.refreshTokenOnUnauthorized(ctx, usedToken); err != nil {
		return nil, err
	}
	return c.http.PostJSON(ctx, path, bytes.NewReader(body))
}

// fetchTokenLocked 调用 POST /oauth/token 获取新 Token。
// 调用方必须持有 c.mu 锁。
func (c *ControllerClient) fetchTokenLocked(ctx context.Context) error {
	// 3DES 加密密码
	encryptedPassword, err := encryptPassword(c.desSecretKey, c.password)
	if err != nil {
		return fmt.Errorf("encrypt password: %w", err)
	}

	body := tokenRequest{
		Username: c.username,
		Password: encryptedPassword,
		DeviceID: c.deviceID,
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal token request: %w", err)
	}

	resp, err := c.http.PostJSON(ctx, c.tokenURL, strings.NewReader(string(bodyBytes)))
	if err != nil {
		return fmt.Errorf("post token request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("token request failed: status %d", resp.StatusCode)
	}

	var tokenResp tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return fmt.Errorf("decode token response: %w", err)
	}

	if tokenResp.AccessToken == "" {
		return fmt.Errorf("empty access token in response")
	}

	c.token = tokenResp.AccessToken
	c.tokenExp = time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)

	// 动态更新 HTTPClient 的认证 Token
	c.http.SetAuthToken(c.token)

	slog.Info("controller token refreshed", "expires_in", tokenResp.ExpiresIn)
	return nil
}

// Ping 验证 Controller 可达性（通过 ensureToken 验证）。
func (c *ControllerClient) Ping(ctx context.Context) error {
	return c.ensureToken(ctx)
}

// ──────────────────────────────
// 设备缓存
// ──────────────────────────────

// getDevices 获取设备列表（优先从缓存读取，TTL 5 分钟）。
func (c *ControllerClient) getDevices(ctx context.Context) ([]DeviceInfo, error) {
	c.mu.Lock()
	if time.Since(c.cacheTime) < c.cacheTTL && len(c.cachedDevices) > 0 {
		devices := c.cachedDevices
		c.mu.Unlock()
		return devices, nil
	}
	c.mu.Unlock()

	// 缓存过期或为空，直接调用 FetchDevices 获取原始数据
	rawList, err := c.FetchDevices(ctx)
	if err != nil {
		return nil, fmt.Errorf("get devices for cache: %w", err)
	}

	var devices []DeviceInfo
	for _, raw := range rawList {
		name, _ := raw["name"].(string)
		vendor, _ := raw["vendor-id"].(string)
		devices = append(devices, DeviceInfo{Name: name, Vendor: vendor})
	}

	c.mu.Lock()
	c.cachedDevices = devices
	c.cacheTime = time.Now()
	c.mu.Unlock()

	return devices, nil
}
