package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/auth"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
)

const testBastionAESKey = "0123456789abcdef0123456789abcdef" // 32 bytes

func setupDeviceExtRouter(repo repository.BastionRepository, aesKey string, username string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if username != "" {
		r.Use(func(c *gin.Context) {
			c.Set("currentUser", &auth.CustomClaims{Username: username})
			c.Next()
		})
	}

	h := NewDeviceExtHandler(repo, config.BastionConfig{AESKey: aesKey})
	v1 := r.Group("/api/v1")
	// 验证与已有 /devices/config/* 静态路由共存无冲突
	devCfgH := NewDeviceConfigHandler(repository.NewMemDeviceConfigRepository())
	v1.GET("/devices/config/latest", devCfgH.GetLatestConfig)

	v1.GET("/bastion/credentials", h.ListCredentials)
	v1.POST("/bastion/credentials", h.CreateCredential)
	v1.PUT("/bastion/credentials/:id", h.UpdateCredential)
	v1.DELETE("/bastion/credentials/:id", h.DeleteCredential)
	v1.GET("/devices/:uid/ext", h.GetDeviceExt)
	v1.PUT("/devices/:uid/ext", h.UpsertDeviceExt)
	return r
}

func TestCurrentUsername(t *testing.T) {
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	if got := currentUsername(c); got != "system" {
		t.Errorf("missing claims -> %q, want system", got)
	}

	c.Set("currentUser", &auth.CustomClaims{Username: "alice"})
	if got := currentUsername(c); got != "alice" {
		t.Errorf("valid claims -> %q, want alice", got)
	}

	c.Set("currentUser", &auth.CustomClaims{Username: ""})
	if got := currentUsername(c); got != "system" {
		t.Errorf("empty username -> %q, want system", got)
	}

	c.Set("currentUser", "not-claims")
	if got := currentUsername(c); got != "system" {
		t.Errorf("wrong type -> %q, want system", got)
	}
}

func TestDeviceExtHandler_CredentialCRUD_SanitizationAndEmptySecretUpdate(t *testing.T) {
	repo := repository.NewMemBastionRepository()
	router := setupDeviceExtRouter(repo, testBastionAESKey, "ops-alice")

	// 1. POST CreateCredential
	plainSecret := "SuperSecretPass#2026"
	body := fmt.Sprintf(`{"cred_name":"core-huawei","ssh_port":22,"username":"netops","auth_type":"PASSWORD","secret":%q,"privilege_level":"READ_ONLY"}`, plainSecret)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("POST credentials status = %d, want 201, body = %s", w.Code, w.Body.String())
	}
	respText := w.Body.String()
	if strings.Contains(respText, plainSecret) || strings.Contains(respText, "encrypted_secret") {
		t.Fatalf("POST response leaked secret: %s", respText)
	}
	if !strings.Contains(respText, `"has_secret":true`) || !strings.Contains(respText, `"created_by":"ops-alice"`) {
		t.Fatalf("POST response missing has_secret/created_by: %s", respText)
	}

	var createResp struct {
		Code response.ErrorCode       `json:"code"`
		Data repository.SSHCredential `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal createResp: %v", err)
	}
	credID := createResp.Data.ID

	// 校验底层仓储密文可解密为原明文
	stored, err := repo.GetCredential(context.Background(), credID)
	if err != nil {
		t.Fatalf("repo.GetCredential() error = %v", err)
	}
	origCipher := stored.EncryptedSecret
	if origCipher == plainSecret || origCipher == "" {
		t.Fatalf("stored secret must be encrypted, got: %q", origCipher)
	}
	decrypted, err := crypto.DecryptAESGCM([]byte(testBastionAESKey), origCipher)
	if err != nil || decrypted != plainSecret {
		t.Fatalf("DecryptAESGCM() = (%q, %v), want %q", decrypted, err, plainSecret)
	}

	// 2. GET ListCredentials — 强制脱敏校验
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bastion/credentials", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET credentials status = %d, body = %s", w.Code, w.Body.String())
	}
	listText := w.Body.String()
	if strings.Contains(listText, plainSecret) || strings.Contains(listText, origCipher) || strings.Contains(listText, "encrypted_secret") {
		t.Fatalf("LIST response leaked secret/ciphertext: %s", listText)
	}
	if !strings.Contains(listText, `"has_secret":true`) {
		t.Fatalf("LIST response missing has_secret:true: %s", listText)
	}

	// 3. PUT UpdateCredential with empty secret -> 保留原密文
	updBody := `{"cred_name":"core-huawei-v2","ssh_port":2222,"username":"netops2","auth_type":"PASSWORD","secret":"","privilege_level":"READ_WRITE"}`
	req = httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/bastion/credentials/%d", credID), strings.NewReader(updBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT credentials(empty secret) status = %d, body = %s", w.Code, w.Body.String())
	}
	storedAfterEmpty, _ := repo.GetCredential(context.Background(), credID)
	if storedAfterEmpty.EncryptedSecret != origCipher {
		t.Errorf("empty secret update altered ciphertext: got %q, want %q", storedAfterEmpty.EncryptedSecret, origCipher)
	}
	if storedAfterEmpty.SSHPort != 2222 || storedAfterEmpty.PrivilegeLevel != "READ_WRITE" {
		t.Errorf("metadata not updated: %+v", storedAfterEmpty)
	}

	// 4. PUT UpdateCredential with new secret -> 重新加密覆盖且响应不泄漏
	newSecret := "NewPrivateKey#9999"
	updNewBody := fmt.Sprintf(`{"cred_name":"core-huawei-v2","ssh_port":22,"username":"netops2","auth_type":"PRIVATE_KEY","secret":%q,"privilege_level":"READ_ONLY"}`, newSecret)
	req = httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/bastion/credentials/%d", credID), strings.NewReader(updNewBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT credentials(new secret) status = %d, body = %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), newSecret) || strings.Contains(w.Body.String(), "encrypted_secret") {
		t.Fatalf("PUT response leaked new secret: %s", w.Body.String())
	}
	storedAfterNew, _ := repo.GetCredential(context.Background(), credID)
	decNew, err := crypto.DecryptAESGCM([]byte(testBastionAESKey), storedAfterNew.EncryptedSecret)
	if err != nil || decNew != newSecret {
		t.Fatalf("DecryptAESGCM(new) = (%q, %v), want %q", decNew, err, newSecret)
	}
}

func TestDeviceExtHandler_ValidationAndAESKeyGuard(t *testing.T) {
	repo := repository.NewMemBastionRepository()

	// 未配置合法 32 字节密钥时拒绝写入凭据
	noKeyRouter := setupDeviceExtRouter(repo, "too-short", "ops")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials",
		strings.NewReader(`{"cred_name":"c1","ssh_port":22,"username":"u1","auth_type":"PASSWORD","secret":"pwd","privilege_level":"READ_ONLY"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	noKeyRouter.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable && w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400/503 when AES key missing, got %d: %s", w.Code, w.Body.String())
	}

	router := setupDeviceExtRouter(repo, testBastionAESKey, "ops")
	badCases := []struct {
		name string
		body string
	}{
		{"invalid_port_high", `{"cred_name":"c1","ssh_port":70000,"username":"u1","auth_type":"PASSWORD","secret":"p","privilege_level":"READ_ONLY"}`},
		{"invalid_port_neg", `{"cred_name":"c1","ssh_port":-1,"username":"u1","auth_type":"PASSWORD","secret":"p","privilege_level":"READ_ONLY"}`},
		{"invalid_auth_type", `{"cred_name":"c1","ssh_port":22,"username":"u1","auth_type":"KERBEROS","secret":"p","privilege_level":"READ_ONLY"}`},
		{"invalid_priv", `{"cred_name":"c1","ssh_port":22,"username":"u1","auth_type":"PASSWORD","secret":"p","privilege_level":"SUPER_ADMIN"}`},
		{"missing_secret", `{"cred_name":"c1","ssh_port":22,"username":"u1","auth_type":"PASSWORD","secret":"","privilege_level":"READ_ONLY"}`},
		{"missing_cred_name", `{"cred_name":"","ssh_port":22,"username":"u1","auth_type":"PASSWORD","secret":"p","privilege_level":"READ_ONLY"}`},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400, body = %s", tc.name, w.Code, w.Body.String())
			}
			var r response.Response
			_ = json.Unmarshal(w.Body.Bytes(), &r)
			if r.Code != response.CodeBadRequest {
				t.Errorf("%s: code = %d, want %d", tc.name, r.Code, response.CodeBadRequest)
			}
		})
	}
}

func TestDeviceExtHandler_DeviceExtAndDeleteProtection(t *testing.T) {
	repo := repository.NewMemBastionRepository()
	router := setupDeviceExtRouter(repo, testBastionAESKey, "ops-bob")

	// 1. 先创建一条凭据
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials",
		strings.NewReader(`{"cred_name":"bj-ro","username":"ro","secret":"pass123"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create cred status = %d, body = %s", w.Code, w.Body.String())
	}
	var createResp struct {
		Data repository.SSHCredential `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createResp)
	credID := createResp.Data.ID

	// 2. GET 尚无扩展属性的设备 -> 返回默认空对象且 custom_tags 为 {}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/devices/device:NJ-SCT-R01/ext", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET default ext status = %d, body = %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"device_uid":"NJ-SCT-R01"`) || !strings.Contains(w.Body.String(), `"custom_tags":{}`) {
		t.Errorf("unexpected default ext body: %s", w.Body.String())
	}

	// 3. PUT 绑定不存在的 ssh_credential_id -> 404 + 404061
	badExt := `{"ssh_credential_id":99999,"site_location":"DC1"}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/devices/device:NJ-SCT-R01/ext", strings.NewReader(badExt))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("PUT bad cred status = %d, want 404, body = %s", w.Code, w.Body.String())
	}
	var errResp response.Response
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Code != response.CodeBastionCredentialNotFound {
		t.Errorf("code = %d, want %d", errResp.Code, response.CodeBastionCredentialNotFound)
	}

	// 4. PUT 正常写入扩展属性（带 device: 前缀）
	extPayload, _ := json.Marshal(map[string]any{
		"ssh_credential_id": credID,
		"mgmt_ip_override":  "10.20.30.40",
		"site_location":     "Nanjing-B1",
		"owner_team":        "core-net",
		"custom_tags":       map[string]any{"rack": "A08"},
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/devices/device:NJ-SCT-R01/ext", bytes.NewReader(extPayload))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT ext status = %d, body = %s", w.Code, w.Body.String())
	}

	// 5. GET 不带前缀也能查回同一记录
	req = httptest.NewRequest(http.MethodGet, "/api/v1/devices/NJ-SCT-R01/ext", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"site_location":"Nanjing-B1"`) || !strings.Contains(w.Body.String(), `"updated_by":"ops-bob"`) {
		t.Fatalf("GET ext mismatch: status=%d body=%s", w.Code, w.Body.String())
	}

	// 6. DELETE 未带 force=true 删除已被绑定的凭据 -> 400 + 400062
	req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/bastion/credentials/%d", credID), nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("DELETE in-use cred status = %d, want 400, body = %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Code != response.CodeBastionCredentialInUse {
		t.Errorf("code = %d, want %d", errResp.Code, response.CodeBastionCredentialInUse)
	}

	// 7. DELETE 带 force=true 强制删除成功
	req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/bastion/credentials/%d?force=true", credID), nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE force=true status = %d, body = %s", w.Code, w.Body.String())
	}

	// 8. 再次删除同一 ID -> 404 + 404061
	req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/bastion/credentials/%d", credID), nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing cred status = %d, want 404", w.Code)
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Code != response.CodeBastionCredentialNotFound {
		t.Errorf("code = %d, want %d", errResp.Code, response.CodeBastionCredentialNotFound)
	}
}

type errBastionRepo struct {
	repository.BastionRepository
	err error
}

func (e *errBastionRepo) ListCredentials(context.Context) ([]*repository.SSHCredential, error) {
	return nil, e.err
}
func (e *errBastionRepo) CreateCredential(context.Context, *repository.SSHCredential) error {
	return e.err
}
func (e *errBastionRepo) UpdateCredential(context.Context, *repository.SSHCredential) error {
	return e.err
}
func (e *errBastionRepo) DeleteCredential(context.Context, int64, bool) error {
	return e.err
}
func (e *errBastionRepo) GetCredential(context.Context, int64) (*repository.SSHCredential, error) {
	return nil, e.err
}
func (e *errBastionRepo) GetDeviceExtAttr(context.Context, string) (*repository.DeviceExtAttr, error) {
	return nil, e.err
}
func (e *errBastionRepo) UpsertDeviceExtAttr(context.Context, *repository.DeviceExtAttr) error {
	return e.err
}

func TestDeviceExtHandler_EdgeAndErrorBranches(t *testing.T) {
	// 1. nil repo 应全部返回 503
	nilRouter := setupDeviceExtRouter(nil, testBastionAESKey, "ops")
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/bastion/credentials", ""},
		{http.MethodPost, "/api/v1/bastion/credentials", `{}`},
		{http.MethodPut, "/api/v1/bastion/credentials/1", `{}`},
		{http.MethodDelete, "/api/v1/bastion/credentials/1", ""},
		{http.MethodGet, "/api/v1/devices/R1/ext", ""},
		{http.MethodPut, "/api/v1/devices/R1/ext", `{}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		nilRouter.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("nil repo %s %s status = %d, want 503", tc.method, tc.path, w.Code)
		}
	}

	// 2. 参数与状态码边界：非法 JSON、非法 ID、重复名称、更新缺失 ID、更新时无效 AES 密钥、空 UID、非法 cred ID
	repo := repository.NewMemBastionRepository()
	router := setupDeviceExtRouter(repo, testBastionAESKey, "ops")

	// 准备 2 条凭据用于重复名称测试
	for _, name := range []string{"cred-a", "cred-b"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials",
			strings.NewReader(fmt.Sprintf(`{"cred_name":%q,"username":"u","secret":"s"}`, name)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("seed %s failed: %d %s", name, w.Code, w.Body.String())
		}
	}

	// POST 重复名称 -> 400
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials",
		strings.NewReader(`{"cred_name":"cred-a","username":"u","secret":"s"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("POST duplicate status = %d, want 400", w.Code)
	}

	// POST 非法 JSON -> 400
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials", strings.NewReader("{bad"))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("POST bad json status = %d, want 400", w.Code)
	}

	// PUT 非法 ID / 非法 JSON / 非法字段 / 重复名称 / 不存在 ID
	for _, tc := range []struct {
		name     string
		path     string
		body     string
		wantCode int
	}{
		{"bad_id", "/api/v1/bastion/credentials/abc", `{"cred_name":"x","username":"u"}`, http.StatusBadRequest},
		{"bad_json", "/api/v1/bastion/credentials/1", `{bad`, http.StatusBadRequest},
		{"bad_port", "/api/v1/bastion/credentials/1", `{"cred_name":"cred-a","username":"u","ssh_port":99999}`, http.StatusBadRequest},
		{"dup_name", "/api/v1/bastion/credentials/1", `{"cred_name":"cred-b","username":"u"}`, http.StatusBadRequest},
		{"not_found", "/api/v1/bastion/credentials/999", `{"cred_name":"cred-z","username":"u"}`, http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.wantCode {
			t.Errorf("PUT %s status = %d, want %d, body=%s", tc.name, w.Code, tc.wantCode, w.Body.String())
		}
	}

	// PUT 新密钥但未配置有效 AES key -> 503
	badKeyRouter := setupDeviceExtRouter(repo, "short", "ops")
	req = httptest.NewRequest(http.MethodPut, "/api/v1/bastion/credentials/1",
		strings.NewReader(`{"cred_name":"cred-a","username":"u","secret":"new-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	badKeyRouter.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("PUT new secret with invalid AES key status = %d, want 503", w.Code)
	}

	// DELETE 非法 ID -> 400
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/bastion/credentials/0", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("DELETE invalid id status = %d, want 400", w.Code)
	}

	// GET/PUT 空 UID ("device:") 与非法 JSON / 非法 ssh_credential_id <= 0
	for _, tc := range []struct {
		method, path, body string
		wantCode           int
	}{
		{http.MethodGet, "/api/v1/devices/device:/ext", "", http.StatusBadRequest},
		{http.MethodPut, "/api/v1/devices/device:/ext", `{}`, http.StatusBadRequest},
		{http.MethodPut, "/api/v1/devices/R1/ext", `{bad`, http.StatusBadRequest},
		{http.MethodPut, "/api/v1/devices/R1/ext", `{"ssh_credential_id":0}`, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.wantCode {
			t.Errorf("%s %s status = %d, want %d", tc.method, tc.path, w.Code, tc.wantCode)
		}
	}

	// 3. 底层仓储内部错误 -> 全部返回 500
	errRouter := setupDeviceExtRouter(&errBastionRepo{err: fmt.Errorf("db failure")}, testBastionAESKey, "ops")
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/bastion/credentials", ""},
		{http.MethodPost, "/api/v1/bastion/credentials", `{"cred_name":"c","username":"u","secret":"s"}`},
		{http.MethodPut, "/api/v1/bastion/credentials/1", `{"cred_name":"c","username":"u"}`},
		{http.MethodDelete, "/api/v1/bastion/credentials/1", ""},
		{http.MethodGet, "/api/v1/devices/R1/ext", ""},
		{http.MethodPut, "/api/v1/devices/R1/ext", `{"site_location":"DC1"}`},
		{http.MethodPut, "/api/v1/devices/R1/ext", `{"ssh_credential_id":1}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		errRouter.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError {
			t.Errorf("err repo %s %s status = %d, want 500", tc.method, tc.path, w.Code)
		}
	}
}

func TestDeviceExtHandler_SSHPortOmittedDefaultsTo22AndExplicitZeroRejected(t *testing.T) {
	repo := repository.NewMemBastionRepository()
	router := setupDeviceExtRouter(repo, testBastionAESKey, "ops")

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// 1. ssh_port 省略 -> 默认 22
	w := post(`{"cred_name":"port-omitted","username":"u1","secret":"p"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("omitted ssh_port: status = %d, want 201, body = %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"ssh_port":22`) {
		t.Errorf("omitted ssh_port must default to 22, body = %s", w.Body.String())
	}

	// 2. ssh_port 显式 null -> 默认 22
	w = post(`{"cred_name":"port-null","username":"u1","ssh_port":null,"secret":"p"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("null ssh_port: status = %d, want 201, body = %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"ssh_port":22`) {
		t.Errorf("null ssh_port must default to 22, body = %s", w.Body.String())
	}

	// 3. ssh_port 显式 0 -> 400（0 不是合法端口，静默改成 22 会掩盖调用方的错误）
	w = post(`{"cred_name":"port-zero","username":"u1","ssh_port":0,"secret":"p"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("explicit ssh_port 0: status = %d, want 400, body = %s", w.Code, w.Body.String())
	}
}

func TestDeviceExtHandler_CredentialFieldLengthLimits(t *testing.T) {
	repo := repository.NewMemBastionRepository()
	router := setupDeviceExtRouter(repo, testBastionAESKey, "ops")

	long := func(n int) string { return strings.Repeat("x", n) }
	cases := []struct {
		name string
		body string
	}{
		{"cred_name_too_long", `{"cred_name":"` + long(65) + `","username":"u1","secret":"p"}`},
		{"username_too_long", `{"cred_name":"len-1","username":"` + long(65) + `","secret":"p"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400, body = %s", w.Code, w.Body.String())
			}
		})
	}

	// 64 个字符恰好是上限：必须通过
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bastion/credentials",
		strings.NewReader(`{"cred_name":"`+long(64)+`","username":"u1","secret":"p"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Errorf("cred_name of exactly 64 chars must be accepted, status = %d, body = %s", w.Code, w.Body.String())
	}
}
