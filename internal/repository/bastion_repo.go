package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

var (
	// ErrBastionCredentialNotFound 表示指定的 SSH 凭据不存在。
	ErrBastionCredentialNotFound = errors.New("repository: ssh credential not found")
	// ErrBastionCredentialInUse 表示该 SSH 凭据已被设备扩展属性引用且未强制删除。
	ErrBastionCredentialInUse = errors.New("repository: ssh credential is referenced by devices")
	// ErrBastionCredentialDuplicate 表示同名 SSH 凭据已存在。
	ErrBastionCredentialDuplicate = errors.New("repository: ssh credential name already exists")
	// ErrDeviceExtAttrNotFound 表示指定设备的扩展属性记录不存在。
	ErrDeviceExtAttrNotFound = errors.New("repository: device ext attr not found")
	// ErrBastionAuditNotFound 表示指定的 SSH 审计记录不存在。
	ErrBastionAuditNotFound = errors.New("repository: ssh exec audit not found")
)

// SSHCredential 表示受控 SSH 网关使用的凭据记录。
// EncryptedSecret 使用 json:"-" 强制脱敏，任何 HTTP API 均禁止输出密文或明文。
type SSHCredential struct {
	ID              int64     `json:"id"`
	CredName        string    `json:"cred_name"`
	SSHPort         int       `json:"ssh_port"`
	Username        string    `json:"username"`
	AuthType        string    `json:"auth_type"` // PASSWORD | PRIVATE_KEY
	EncryptedSecret string    `json:"-"`         // AES-256-GCM 密文，严禁序列化输出
	HasSecret       bool      `json:"has_secret"`
	PrivilegeLevel  string    `json:"privilege_level"` // READ_ONLY | READ_WRITE
	CreatedBy       string    `json:"created_by"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// DeviceExtAttr 表示与控制器全量同步隔离的设备人工扩展属性。
type DeviceExtAttr struct {
	DeviceUID       string         `json:"device_uid"`
	SSHCredentialID *int64         `json:"ssh_credential_id,omitempty"`
	MgmtIPOverride  string         `json:"mgmt_ip_override"`
	SiteLocation    string         `json:"site_location"`
	OwnerTeam       string         `json:"owner_team"`
	CustomTags      map[string]any `json:"custom_tags"` // 出口始终为非 nil map ({})
	UpdatedBy       string         `json:"updated_by"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// BastionRepository 定义 SSH 凭据与设备人工扩展属性的持久化接口。
type BastionRepository interface {
	CreateCredential(ctx context.Context, cred *SSHCredential) error
	UpdateCredential(ctx context.Context, cred *SSHCredential) error
	DeleteCredential(ctx context.Context, id int64, force bool) error
	GetCredential(ctx context.Context, id int64) (*SSHCredential, error)
	ListCredentials(ctx context.Context) ([]*SSHCredential, error)
	UpsertSyncedCredential(ctx context.Context, cred *SSHCredential) error
	BindSyncedDeviceCredential(ctx context.Context, deviceUID string, credID int64) (bound bool, err error)
	UpsertDeviceExtAttr(ctx context.Context, attr *DeviceExtAttr) error
	GetDeviceExtAttr(ctx context.Context, deviceUID string) (*DeviceExtAttr, error)
	BatchGetDeviceExtAttrs(ctx context.Context, deviceUIDs []string) (map[string]*DeviceExtAttr, error)
	CreateAudit(ctx context.Context, audit *SSHExecAudit) (int64, error)
	UpdateAudit(ctx context.Context, id int64, status string, costMs int, cmdText, castPath string) error
	GetAuditByID(ctx context.Context, id int64) (*SSHExecAudit, error)
	ListAudits(ctx context.Context, filter BastionAuditFilter) ([]SSHExecAudit, int, error)
}

// ---------------------------------------------------------------------------
// PostgreSQL 17 实现
// ---------------------------------------------------------------------------

type pgBastionRepo struct {
	db pgQuerier
}

// NewPGBastionRepository 创建基于 PostgreSQL 17 的 BastionRepository 实现。
func NewPGBastionRepository(pool *pgxpool.Pool) BastionRepository {
	return &pgBastionRepo{db: pool}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (r *pgBastionRepo) CreateCredential(ctx context.Context, cred *SSHCredential) error {
	if cred == nil {
		return errors.New("pg bastion repo: credential must not be nil")
	}
	err := r.db.QueryRow(ctx,
		`INSERT INTO ssh_credentials
		 (cred_name, ssh_port, username, auth_type, encrypted_secret, privilege_level, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 RETURNING id, created_at, updated_at`,
		cred.CredName, cred.SSHPort, cred.Username, cred.AuthType, cred.EncryptedSecret, cred.PrivilegeLevel, cred.CreatedBy,
	).Scan(&cred.ID, &cred.CreatedAt, &cred.UpdatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: %q", ErrBastionCredentialDuplicate, cred.CredName)
		}
		return fmt.Errorf("pg bastion repo: create credential: %w", err)
	}
	cred.HasSecret = cred.EncryptedSecret != ""
	return nil
}

func (r *pgBastionRepo) UpdateCredential(ctx context.Context, cred *SSHCredential) error {
	if cred == nil {
		return errors.New("pg bastion repo: credential must not be nil")
	}

	var err error
	if cred.EncryptedSecret == "" {
		// 入参未提供新密钥时严禁覆盖原 encrypted_secret 列
		err = r.db.QueryRow(ctx,
			`UPDATE ssh_credentials
			 SET cred_name = $1, ssh_port = $2, username = $3, auth_type = $4,
			     privilege_level = $5, updated_at = CURRENT_TIMESTAMP(3)
			 WHERE id = $6
			 RETURNING created_by, created_at, updated_at, (encrypted_secret <> '')`,
			cred.CredName, cred.SSHPort, cred.Username, cred.AuthType, cred.PrivilegeLevel, cred.ID,
		).Scan(&cred.CreatedBy, &cred.CreatedAt, &cred.UpdatedAt, &cred.HasSecret)
	} else {
		err = r.db.QueryRow(ctx,
			`UPDATE ssh_credentials
			 SET cred_name = $1, ssh_port = $2, username = $3, auth_type = $4,
			     encrypted_secret = $5, privilege_level = $6, updated_at = CURRENT_TIMESTAMP(3)
			 WHERE id = $7
			 RETURNING created_by, created_at, updated_at`,
			cred.CredName, cred.SSHPort, cred.Username, cred.AuthType, cred.EncryptedSecret, cred.PrivilegeLevel, cred.ID,
		).Scan(&cred.CreatedBy, &cred.CreatedAt, &cred.UpdatedAt)
		cred.HasSecret = true
	}

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: id=%d", ErrBastionCredentialNotFound, cred.ID)
		}
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: %q", ErrBastionCredentialDuplicate, cred.CredName)
		}
		return fmt.Errorf("pg bastion repo: update credential %d: %w", cred.ID, err)
	}
	return nil
}

func (r *pgBastionRepo) DeleteCredential(ctx context.Context, id int64, force bool) error {
	if !force {
		var refCount int64
		if err := r.db.QueryRow(ctx,
			`SELECT COUNT(*) FROM device_ext_attrs WHERE ssh_credential_id = $1`, id,
		).Scan(&refCount); err != nil {
			return fmt.Errorf("pg bastion repo: check credential references %d: %w", id, err)
		}
		if refCount > 0 {
			return fmt.Errorf("%w: id=%d referenced by %d device(s)", ErrBastionCredentialInUse, id, refCount)
		}
	}

	tag, err := r.db.Exec(ctx, `DELETE FROM ssh_credentials WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("pg bastion repo: delete credential %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: id=%d", ErrBastionCredentialNotFound, id)
	}
	return nil
}

func (r *pgBastionRepo) GetCredential(ctx context.Context, id int64) (*SSHCredential, error) {
	c := &SSHCredential{}
	err := r.db.QueryRow(ctx,
		`SELECT id, cred_name, ssh_port, username, auth_type, encrypted_secret,
		        privilege_level, created_by, created_at, updated_at
		 FROM ssh_credentials WHERE id = $1`, id,
	).Scan(
		&c.ID, &c.CredName, &c.SSHPort, &c.Username, &c.AuthType, &c.EncryptedSecret,
		&c.PrivilegeLevel, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: id=%d", ErrBastionCredentialNotFound, id)
		}
		return nil, fmt.Errorf("pg bastion repo: get credential %d: %w", id, err)
	}
	c.HasSecret = c.EncryptedSecret != ""
	return c, nil
}

func (r *pgBastionRepo) ListCredentials(ctx context.Context) ([]*SSHCredential, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, cred_name, ssh_port, username, auth_type, encrypted_secret,
		        privilege_level, created_by, created_at, updated_at
		 FROM ssh_credentials ORDER BY id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("pg bastion repo: list credentials: %w", err)
	}
	defer rows.Close()

	list := make([]*SSHCredential, 0)
	for rows.Next() {
		c := &SSHCredential{}
		if err := rows.Scan(
			&c.ID, &c.CredName, &c.SSHPort, &c.Username, &c.AuthType, &c.EncryptedSecret,
			&c.PrivilegeLevel, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("pg bastion repo: scan credential: %w", err)
		}
		c.HasSecret = c.EncryptedSecret != ""
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg bastion repo: iterate credentials: %w", err)
	}
	return list, nil
}

func (r *pgBastionRepo) UpsertDeviceExtAttr(ctx context.Context, attr *DeviceExtAttr) error {
	if attr == nil {
		return errors.New("pg bastion repo: device ext attr must not be nil")
	}
	uid := utils.NormalizeDeviceUID(attr.DeviceUID)
	if uid == "" {
		return errors.New("pg bastion repo: device_uid must not be empty")
	}
	attr.DeviceUID = uid
	if attr.CustomTags == nil {
		attr.CustomTags = map[string]any{}
	}

	tagsJSON, err := json.Marshal(attr.CustomTags)
	if err != nil {
		return fmt.Errorf("pg bastion repo: marshal custom_tags: %w", err)
	}

	err = r.db.QueryRow(ctx,
		`INSERT INTO device_ext_attrs
		 (device_uid, ssh_credential_id, mgmt_ip_override, site_location, owner_team, custom_tags_jsonb, updated_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (device_uid) DO UPDATE SET
		   ssh_credential_id = EXCLUDED.ssh_credential_id,
		   mgmt_ip_override  = EXCLUDED.mgmt_ip_override,
		   site_location     = EXCLUDED.site_location,
		   owner_team        = EXCLUDED.owner_team,
		   custom_tags_jsonb = EXCLUDED.custom_tags_jsonb,
		   updated_by        = EXCLUDED.updated_by,
		   updated_at        = CURRENT_TIMESTAMP(3)
		 RETURNING created_at, updated_at`,
		attr.DeviceUID, attr.SSHCredentialID, attr.MgmtIPOverride,
		attr.SiteLocation, attr.OwnerTeam, tagsJSON, attr.UpdatedBy,
	).Scan(&attr.CreatedAt, &attr.UpdatedAt)
	if err != nil {
		return fmt.Errorf("pg bastion repo: upsert device ext attr %q: %w", attr.DeviceUID, err)
	}
	return nil
}

func (r *pgBastionRepo) GetDeviceExtAttr(ctx context.Context, deviceUID string) (*DeviceExtAttr, error) {
	uid := utils.NormalizeDeviceUID(deviceUID)
	if uid == "" {
		return nil, fmt.Errorf("%w: empty device_uid", ErrDeviceExtAttrNotFound)
	}

	attr := &DeviceExtAttr{}
	var tagsRaw []byte
	err := r.db.QueryRow(ctx,
		`SELECT device_uid, ssh_credential_id, mgmt_ip_override, site_location,
		        owner_team, custom_tags_jsonb, updated_by, created_at, updated_at
		 FROM device_ext_attrs WHERE device_uid = $1`, uid,
	).Scan(
		&attr.DeviceUID, &attr.SSHCredentialID, &attr.MgmtIPOverride, &attr.SiteLocation,
		&attr.OwnerTeam, &tagsRaw, &attr.UpdatedBy, &attr.CreatedAt, &attr.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: %q", ErrDeviceExtAttrNotFound, uid)
		}
		return nil, fmt.Errorf("pg bastion repo: get device ext attr %q: %w", uid, err)
	}
	attr.CustomTags = unmarshalTagsMap(tagsRaw)
	return attr, nil
}

func (r *pgBastionRepo) BatchGetDeviceExtAttrs(ctx context.Context, deviceUIDs []string) (map[string]*DeviceExtAttr, error) {
	uids := normalizeUniqueUIDs(deviceUIDs)
	res := make(map[string]*DeviceExtAttr, len(uids))
	if len(uids) == 0 {
		return res, nil
	}

	rows, err := r.db.Query(ctx,
		`SELECT device_uid, ssh_credential_id, mgmt_ip_override, site_location,
		        owner_team, custom_tags_jsonb, updated_by, created_at, updated_at
		 FROM device_ext_attrs WHERE device_uid = ANY($1)`, uids,
	)
	if err != nil {
		return nil, fmt.Errorf("pg bastion repo: batch get device ext attrs: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		attr := &DeviceExtAttr{}
		var tagsRaw []byte
		if err := rows.Scan(
			&attr.DeviceUID, &attr.SSHCredentialID, &attr.MgmtIPOverride, &attr.SiteLocation,
			&attr.OwnerTeam, &tagsRaw, &attr.UpdatedBy, &attr.CreatedAt, &attr.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("pg bastion repo: scan device ext attr: %w", err)
		}
		attr.CustomTags = unmarshalTagsMap(tagsRaw)
		res[attr.DeviceUID] = attr
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg bastion repo: iterate device ext attrs: %w", err)
	}
	return res, nil
}

const syncedCredentialOwner = "controller_sync"

func (r *pgBastionRepo) UpsertSyncedCredential(ctx context.Context, cred *SSHCredential) error {
	if cred == nil {
		return errors.New("pg bastion repo: credential must not be nil")
	}
	err := r.db.QueryRow(ctx,
		`INSERT INTO ssh_credentials
		 (cred_name, ssh_port, username, auth_type, encrypted_secret, privilege_level, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, 'controller_sync')
		 ON CONFLICT (cred_name) DO UPDATE SET
		   ssh_port         = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.ssh_port ELSE ssh_credentials.ssh_port END,
		   username         = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.username ELSE ssh_credentials.username END,
		   auth_type        = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.auth_type ELSE ssh_credentials.auth_type END,
		   encrypted_secret = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.encrypted_secret ELSE ssh_credentials.encrypted_secret END,
		   privilege_level  = CASE WHEN ssh_credentials.created_by = 'controller_sync' THEN EXCLUDED.privilege_level ELSE ssh_credentials.privilege_level END,
		   updated_at       = CURRENT_TIMESTAMP(3)
		 RETURNING id, created_at, updated_at`,
		cred.CredName, cred.SSHPort, cred.Username, cred.AuthType, cred.EncryptedSecret, cred.PrivilegeLevel,
	).Scan(&cred.ID, &cred.CreatedAt, &cred.UpdatedAt)
	if err != nil {
		return fmt.Errorf("pg bastion repo: upsert synced credential %q: %w", cred.CredName, err)
	}
	cred.CreatedBy = syncedCredentialOwner
	cred.HasSecret = cred.EncryptedSecret != ""
	return nil
}

func (r *pgBastionRepo) BindSyncedDeviceCredential(ctx context.Context, deviceUID string, credID int64) (bool, error) {
	uid := utils.NormalizeDeviceUID(deviceUID)
	if uid == "" {
		return false, errors.New("pg bastion repo: device_uid must not be empty")
	}
	var returnedUID string
	err := r.db.QueryRow(ctx,
		`INSERT INTO device_ext_attrs (device_uid, ssh_credential_id, updated_by)
		 VALUES ($1, $2, 'controller_sync')
		 ON CONFLICT (device_uid) DO UPDATE SET
		   ssh_credential_id = EXCLUDED.ssh_credential_id,
		   updated_by        = CASE
		                         WHEN device_ext_attrs.updated_by = '' THEN 'controller_sync'
		                         ELSE device_ext_attrs.updated_by
		                       END,
		   updated_at        = CURRENT_TIMESTAMP(3)
		 WHERE device_ext_attrs.ssh_credential_id IS NULL
		    OR device_ext_attrs.updated_by IN ('', 'controller_sync')
		 RETURNING device_uid`,
		uid, credID,
	).Scan(&returnedUID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("pg bastion repo: bind synced device credential %q: %w", uid, err)
	}
	return true, nil
}

// ---------------------------------------------------------------------------
// 内存实现（无 PG 时降级 & 单元测试）
// ---------------------------------------------------------------------------

type memBastionRepo struct {
	mu          sync.RWMutex
	nextID      int64
	nextAuditID int64
	creds       map[int64]*SSHCredential
	extAttrs    map[string]*DeviceExtAttr
	audits      map[int64]*SSHExecAudit
}

// NewMemBastionRepository 创建并发安全的内存版 BastionRepository。
func NewMemBastionRepository() BastionRepository {
	return &memBastionRepo{
		nextID:      1,
		nextAuditID: 1,
		creds:       make(map[int64]*SSHCredential),
		extAttrs:    make(map[string]*DeviceExtAttr),
		audits:      make(map[int64]*SSHExecAudit),
	}
}

func (r *memBastionRepo) CreateCredential(_ context.Context, cred *SSHCredential) error {
	if cred == nil {
		return errors.New("mem bastion repo: credential must not be nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, existing := range r.creds {
		if existing.CredName == cred.CredName {
			return fmt.Errorf("%w: %q", ErrBastionCredentialDuplicate, cred.CredName)
		}
	}

	now := time.Now().UTC()
	cred.ID = r.nextID
	r.nextID++
	cred.CreatedAt = now
	cred.UpdatedAt = now
	cred.HasSecret = cred.EncryptedSecret != ""

	r.creds[cred.ID] = cloneSSHCredential(cred)
	return nil
}

func (r *memBastionRepo) UpdateCredential(_ context.Context, cred *SSHCredential) error {
	if cred == nil {
		return errors.New("mem bastion repo: credential must not be nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, ok := r.creds[cred.ID]
	if !ok {
		return fmt.Errorf("%w: id=%d", ErrBastionCredentialNotFound, cred.ID)
	}
	for id, other := range r.creds {
		if id != cred.ID && other.CredName == cred.CredName {
			return fmt.Errorf("%w: %q", ErrBastionCredentialDuplicate, cred.CredName)
		}
	}

	secret := cred.EncryptedSecret
	if secret == "" {
		secret = existing.EncryptedSecret
	}

	updated := &SSHCredential{
		ID:              existing.ID,
		CredName:        cred.CredName,
		SSHPort:         cred.SSHPort,
		Username:        cred.Username,
		AuthType:        cred.AuthType,
		EncryptedSecret: secret,
		HasSecret:       secret != "",
		PrivilegeLevel:  cred.PrivilegeLevel,
		CreatedBy:       existing.CreatedBy,
		CreatedAt:       existing.CreatedAt,
		UpdatedAt:       time.Now().UTC(),
	}
	r.creds[cred.ID] = updated
	*cred = *cloneSSHCredential(updated)
	return nil
}

func (r *memBastionRepo) DeleteCredential(_ context.Context, id int64, force bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.creds[id]; !ok {
		return fmt.Errorf("%w: id=%d", ErrBastionCredentialNotFound, id)
	}
	if !force {
		for _, attr := range r.extAttrs {
			if attr.SSHCredentialID != nil && *attr.SSHCredentialID == id {
				return fmt.Errorf("%w: id=%d", ErrBastionCredentialInUse, id)
			}
		}
	} else {
		// 模拟 PG 外键 ON DELETE SET NULL
		for _, attr := range r.extAttrs {
			if attr.SSHCredentialID != nil && *attr.SSHCredentialID == id {
				attr.SSHCredentialID = nil
				attr.UpdatedAt = time.Now().UTC()
			}
		}
	}

	delete(r.creds, id)
	return nil
}

func (r *memBastionRepo) GetCredential(_ context.Context, id int64) (*SSHCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	c, ok := r.creds[id]
	if !ok {
		return nil, fmt.Errorf("%w: id=%d", ErrBastionCredentialNotFound, id)
	}
	return cloneSSHCredential(c), nil
}

func (r *memBastionRepo) ListCredentials(_ context.Context) ([]*SSHCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	list := make([]*SSHCredential, 0, len(r.creds))
	for _, c := range r.creds {
		list = append(list, cloneSSHCredential(c))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, nil
}

func (r *memBastionRepo) UpsertDeviceExtAttr(_ context.Context, attr *DeviceExtAttr) error {
	if attr == nil {
		return errors.New("mem bastion repo: device ext attr must not be nil")
	}
	uid := utils.NormalizeDeviceUID(attr.DeviceUID)
	if uid == "" {
		return errors.New("mem bastion repo: device_uid must not be empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().UTC()
	createdAt := now
	if existing, ok := r.extAttrs[uid]; ok {
		createdAt = existing.CreatedAt
	}

	attr.DeviceUID = uid
	if attr.CustomTags == nil {
		attr.CustomTags = map[string]any{}
	}
	attr.CreatedAt = createdAt
	attr.UpdatedAt = now

	r.extAttrs[uid] = cloneDeviceExtAttr(attr)
	return nil
}

func (r *memBastionRepo) GetDeviceExtAttr(_ context.Context, deviceUID string) (*DeviceExtAttr, error) {
	uid := utils.NormalizeDeviceUID(deviceUID)
	if uid == "" {
		return nil, fmt.Errorf("%w: empty device_uid", ErrDeviceExtAttrNotFound)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	attr, ok := r.extAttrs[uid]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrDeviceExtAttrNotFound, uid)
	}
	return cloneDeviceExtAttr(attr), nil
}

func (r *memBastionRepo) BatchGetDeviceExtAttrs(_ context.Context, deviceUIDs []string) (map[string]*DeviceExtAttr, error) {
	uids := normalizeUniqueUIDs(deviceUIDs)
	res := make(map[string]*DeviceExtAttr, len(uids))
	if len(uids) == 0 {
		return res, nil
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, uid := range uids {
		if attr, ok := r.extAttrs[uid]; ok {
			res[uid] = cloneDeviceExtAttr(attr)
		}
	}
	return res, nil
}

func (r *memBastionRepo) UpsertSyncedCredential(_ context.Context, cred *SSHCredential) error {
	if cred == nil {
		return errors.New("mem bastion repo: credential must not be nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().UTC()
	for _, existing := range r.creds {
		if existing.CredName == cred.CredName {
			if existing.CreatedBy == syncedCredentialOwner {
				existing.SSHPort = cred.SSHPort
				existing.Username = cred.Username
				existing.AuthType = cred.AuthType
				existing.EncryptedSecret = cred.EncryptedSecret
				existing.HasSecret = cred.EncryptedSecret != ""
				existing.PrivilegeLevel = cred.PrivilegeLevel
				existing.UpdatedAt = now
			}
			*cred = *cloneSSHCredential(existing)
			return nil
		}
	}

	cred.ID = r.nextID
	r.nextID++
	cred.CreatedBy = syncedCredentialOwner
	cred.CreatedAt = now
	cred.UpdatedAt = now
	cred.HasSecret = cred.EncryptedSecret != ""
	r.creds[cred.ID] = cloneSSHCredential(cred)
	return nil
}

func (r *memBastionRepo) BindSyncedDeviceCredential(_ context.Context, deviceUID string, credID int64) (bool, error) {
	uid := utils.NormalizeDeviceUID(deviceUID)
	if uid == "" {
		return false, errors.New("mem bastion repo: device_uid must not be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().UTC()
	existing, ok := r.extAttrs[uid]
	if !ok {
		cid := credID
		r.extAttrs[uid] = &DeviceExtAttr{
			DeviceUID:       uid,
			SSHCredentialID: &cid,
			CustomTags:      map[string]any{},
			UpdatedBy:       syncedCredentialOwner,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		return true, nil
	}

	// 运维手工绑定了凭据（ssh_credential_id != nil 且 updated_by 非 controller_sync）时绝不覆盖
	if existing.SSHCredentialID != nil && existing.UpdatedBy != "" && existing.UpdatedBy != syncedCredentialOwner {
		return false, nil
	}

	cid := credID
	existing.SSHCredentialID = &cid
	if existing.UpdatedBy == "" {
		existing.UpdatedBy = syncedCredentialOwner
	}
	existing.UpdatedAt = now
	return true, nil
}

// ---------------------------------------------------------------------------
// 内部辅助函数
// ---------------------------------------------------------------------------

func cloneSSHCredential(c *SSHCredential) *SSHCredential {
	if c == nil {
		return nil
	}
	cp := *c
	cp.HasSecret = cp.EncryptedSecret != ""
	return &cp
}

func cloneDeviceExtAttr(a *DeviceExtAttr) *DeviceExtAttr {
	if a == nil {
		return nil
	}
	cp := *a
	if a.SSHCredentialID != nil {
		v := *a.SSHCredentialID
		cp.SSHCredentialID = &v
	}
	if a.CustomTags != nil {
		cp.CustomTags = maps.Clone(a.CustomTags)
	} else {
		cp.CustomTags = map[string]any{}
	}
	return &cp
}

func unmarshalTagsMap(raw []byte) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func normalizeUniqueUIDs(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		uid := utils.NormalizeDeviceUID(s)
		if uid == "" {
			continue
		}
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		out = append(out, uid)
	}
	return out
}
