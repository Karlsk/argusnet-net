package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

// DeviceExtHandler 提供 Bastion SSH 凭据 CRUD 与设备人工扩展属性管理 API。
type DeviceExtHandler struct {
	repo   repository.BastionRepository
	aesKey []byte
}

// NewDeviceExtHandler 创建 DeviceExtHandler 实例。
func NewDeviceExtHandler(repo repository.BastionRepository, cfg config.BastionConfig) *DeviceExtHandler {
	return &DeviceExtHandler{
		repo:   repo,
		aesKey: []byte(cfg.AESKey),
	}
}

// credentialFieldMaxRunes 是凭据名与用户名的字符数上限，与 ssh_credentials 表的 VARCHAR(64) 一致。
// 入口处拦截，避免超长值在落库时才被数据库拒绝（返回 500）。
const credentialFieldMaxRunes = 64

type credentialRequest struct {
	CredName string `json:"cred_name"`
	// SSHPort 用指针区分「未传 / null」（取默认 22）与「显式传 0」（非法，返回 400）。
	SSHPort        *int   `json:"ssh_port"`
	Username       string `json:"username"`
	AuthType       string `json:"auth_type"`
	Secret         string `json:"secret"`
	PrivilegeLevel string `json:"privilege_level"`
}

type deviceExtRequest struct {
	SSHCredentialID *int64         `json:"ssh_credential_id"`
	MgmtIPOverride  string         `json:"mgmt_ip_override"`
	SiteLocation    string         `json:"site_location"`
	OwnerTeam       string         `json:"owner_team"`
	CustomTags      map[string]any `json:"custom_tags"`
}

func validateCredentialInput(req *credentialRequest, requireSecret bool) (string, bool) {
	req.CredName = strings.TrimSpace(req.CredName)
	req.Username = strings.TrimSpace(req.Username)
	if req.CredName == "" {
		return "cred_name must not be empty", false
	}
	if req.Username == "" {
		return "username must not be empty", false
	}
	if utf8.RuneCountInString(req.CredName) > credentialFieldMaxRunes {
		return "cred_name must not exceed 64 characters", false
	}
	if utf8.RuneCountInString(req.Username) > credentialFieldMaxRunes {
		return "username must not exceed 64 characters", false
	}
	if requireSecret && req.Secret == "" {
		return "secret must not be empty", false
	}
	sshPort := 22
	if req.SSHPort != nil {
		sshPort = *req.SSHPort
	}
	if sshPort < 1 || sshPort > 65535 {
		return "ssh_port must be between 1 and 65535", false
	}
	req.SSHPort = &sshPort
	if req.AuthType == "" {
		req.AuthType = "PASSWORD"
	}
	if req.AuthType != "PASSWORD" && req.AuthType != "PRIVATE_KEY" {
		return "auth_type must be PASSWORD or PRIVATE_KEY", false
	}
	if req.PrivilegeLevel == "" {
		req.PrivilegeLevel = "READ_ONLY"
	}
	if req.PrivilegeLevel != "READ_ONLY" && req.PrivilegeLevel != "READ_WRITE" {
		return "privilege_level must be READ_ONLY or READ_WRITE", false
	}
	return "", true
}

func parseCredentialID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid credential id")
		return 0, false
	}
	return id, true
}

// ListCredentials 查询所有 SSH 凭据列表（强制脱敏，仅返回 has_secret）。
//
// @Summary 查询 SSH 凭据列表
// @Description 返回所有已配置的 SSH 凭据元数据，严禁返回明文或密文，仅返回 has_secret 标记
// @Tags bastion
// @Produce json
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/bastion/credentials [get]
func (h *DeviceExtHandler) ListCredentials(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}
	list, err := h.repo.ListCredentials(c.Request.Context())
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}
	response.OK(c, list)
}

// CreateCredential 创建 AES-256-GCM 加密的 SSH 凭据。
//
// @Summary 创建 SSH 凭据
// @Description 使用 AES-256-GCM 加密 SSH 密码或私钥后持久化存储，响应不返回任何密钥字段
// @Tags bastion
// @Accept json
// @Produce json
// @Param body body credentialRequest true "SSH 凭据信息"
// @Success 201 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 503 {object} response.Response
// @Router /api/v1/bastion/credentials [post]
func (h *DeviceExtHandler) CreateCredential(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}
	var req credentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid request body: "+err.Error())
		return
	}
	if msg, ok := validateCredentialInput(&req, true); !ok {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, msg)
		return
	}

	cipherB64, err := crypto.EncryptAESGCM(h.aesKey, req.Secret)
	if err != nil {
		if errors.Is(err, crypto.ErrInvalidAESKeyLength) {
			slog.Warn("bastion credential write rejected: invalid AES-256 key length")
			response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion AES-256 key is not configured (must be 32 bytes)")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "encrypt credential failed")
		return
	}

	cred := &repository.SSHCredential{
		CredName:        req.CredName,
		SSHPort:         *req.SSHPort,
		Username:        req.Username,
		AuthType:        req.AuthType,
		EncryptedSecret: cipherB64,
		PrivilegeLevel:  req.PrivilegeLevel,
		CreatedBy:       currentUsername(c),
	}
	if err := h.repo.CreateCredential(c.Request.Context(), cred); err != nil {
		if errors.Is(err, repository.ErrBastionCredentialDuplicate) {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "credential name already exists")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	slog.Info("ssh credential created", "id", cred.ID, "cred_name", cred.CredName, "operator", cred.CreatedBy)
	response.Created(c, cred)
}

// UpdateCredential 更新 SSH 凭据元数据；入参 secret 为空时保留原密文。
//
// @Summary 更新 SSH 凭据
// @Description 更新凭据配置，当 secret 为空时保留数据库原密文不覆盖
// @Tags bastion
// @Accept json
// @Produce json
// @Param id path int true "凭据 ID"
// @Param body body credentialRequest true "更新内容"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 404 {object} response.Response
// @Router /api/v1/bastion/credentials/{id} [put]
func (h *DeviceExtHandler) UpdateCredential(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}
	id, ok := parseCredentialID(c)
	if !ok {
		return
	}
	var req credentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid request body: "+err.Error())
		return
	}
	if msg, ok := validateCredentialInput(&req, false); !ok {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, msg)
		return
	}

	var cipherB64 string
	if req.Secret != "" {
		var err error
		cipherB64, err = crypto.EncryptAESGCM(h.aesKey, req.Secret)
		if err != nil {
			if errors.Is(err, crypto.ErrInvalidAESKeyLength) {
				slog.Warn("bastion credential update rejected: invalid AES-256 key length")
				response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion AES-256 key is not configured (must be 32 bytes)")
				return
			}
			response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "encrypt credential failed")
			return
		}
	}

	cred := &repository.SSHCredential{
		ID:              id,
		CredName:        req.CredName,
		SSHPort:         *req.SSHPort,
		Username:        req.Username,
		AuthType:        req.AuthType,
		EncryptedSecret: cipherB64,
		PrivilegeLevel:  req.PrivilegeLevel,
	}
	if err := h.repo.UpdateCredential(c.Request.Context(), cred); err != nil {
		switch {
		case errors.Is(err, repository.ErrBastionCredentialNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeBastionCredentialNotFound, "ssh credential not found")
		case errors.Is(err, repository.ErrBastionCredentialDuplicate):
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "credential name already exists")
		default:
			response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		}
		return
	}

	slog.Info("ssh credential updated", "id", cred.ID, "cred_name", cred.CredName, "operator", currentUsername(c))
	response.OK(c, cred)
}

// DeleteCredential 删除 SSH 凭据；若已被设备绑定且未传 force=true 则返回 400062。
//
// @Summary 删除 SSH 凭据
// @Description 删除指定 SSH 凭据，若已被设备绑定需传 force=true 强制删除并解除设备外键绑定
// @Tags bastion
// @Produce json
// @Param id path int true "凭据 ID"
// @Param force query bool false "是否强制删除已被设备绑定的凭据"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 404 {object} response.Response
// @Router /api/v1/bastion/credentials/{id} [delete]
func (h *DeviceExtHandler) DeleteCredential(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}
	id, ok := parseCredentialID(c)
	if !ok {
		return
	}
	force := strings.EqualFold(c.Query("force"), "true")

	if err := h.repo.DeleteCredential(c.Request.Context(), id, force); err != nil {
		switch {
		case errors.Is(err, repository.ErrBastionCredentialInUse):
			response.Fail(c, http.StatusBadRequest, response.CodeBastionCredentialInUse, "ssh credential is in use by devices; pass force=true to unbind and delete")
		case errors.Is(err, repository.ErrBastionCredentialNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeBastionCredentialNotFound, "ssh credential not found")
		default:
			response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		}
		return
	}

	slog.Info("ssh credential deleted", "id", id, "force", force, "operator", currentUsername(c))
	response.OK(c, gin.H{"id": id, "deleted": true})
}

// GetDeviceExt 获取指定设备的人工扩展属性（自动剥离 device: 前缀）。
//
// @Summary 获取设备人工扩展属性
// @Description 查询 PG17 中独立于控制器全量同步的设备扩展属性（机房、责任人、凭据绑定与自定义标签）
// @Tags bastion
// @Produce json
// @Param uid path string true "设备唯一标识（自动剥离 device: 前缀）"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Router /api/v1/devices/{uid}/ext [get]
func (h *DeviceExtHandler) GetDeviceExt(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}
	uid := utils.NormalizeDeviceUID(c.Param("uid"))
	if uid == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing device uid")
		return
	}

	attr, err := h.repo.GetDeviceExtAttr(c.Request.Context(), uid)
	if err != nil {
		if errors.Is(err, repository.ErrDeviceExtAttrNotFound) {
			response.OK(c, &repository.DeviceExtAttr{
				DeviceUID:  uid,
				CustomTags: map[string]any{},
			})
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}
	response.OK(c, attr)
}

// UpsertDeviceExt 写入或更新指定设备的人工扩展属性（自动剥离 device: 前缀）。
//
// @Summary 更新设备人工扩展属性
// @Description 持久化保存设备的 SSH 凭据绑定、管理 IP 覆写、机房位置、责任人与自定义标签
// @Tags bastion
// @Accept json
// @Produce json
// @Param uid path string true "设备唯一标识（自动剥离 device: 前缀）"
// @Param body body deviceExtRequest true "扩展属性内容"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 404 {object} response.Response
// @Router /api/v1/devices/{uid}/ext [put]
func (h *DeviceExtHandler) UpsertDeviceExt(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}
	uid := utils.NormalizeDeviceUID(c.Param("uid"))
	if uid == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing device uid")
		return
	}

	var req deviceExtRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid request body: "+err.Error())
		return
	}

	if req.SSHCredentialID != nil {
		if *req.SSHCredentialID <= 0 {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid ssh_credential_id")
			return
		}
		if _, err := h.repo.GetCredential(c.Request.Context(), *req.SSHCredentialID); err != nil {
			if errors.Is(err, repository.ErrBastionCredentialNotFound) {
				response.Fail(c, http.StatusNotFound, response.CodeBastionCredentialNotFound, "ssh credential not found")
				return
			}
			response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
			return
		}
	}

	tags := req.CustomTags
	if tags == nil {
		tags = map[string]any{}
	}

	attr := &repository.DeviceExtAttr{
		DeviceUID:       uid,
		SSHCredentialID: req.SSHCredentialID,
		MgmtIPOverride:  strings.TrimSpace(req.MgmtIPOverride),
		SiteLocation:    strings.TrimSpace(req.SiteLocation),
		OwnerTeam:       strings.TrimSpace(req.OwnerTeam),
		CustomTags:      tags,
		UpdatedBy:       currentUsername(c),
	}
	if err := h.repo.UpsertDeviceExtAttr(c.Request.Context(), attr); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	slog.Info("device ext attr upserted", "device_uid", attr.DeviceUID, "operator", attr.UpdatedBy)
	response.OK(c, attr)
}
