package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ManualCMDBDevice records the manual side of a device, never its credentials.
type ManualCMDBDevice struct {
	ID             int64          `json:"id"`
	DeviceURI      string         `json:"device_uri"`
	SerialNumber   string         `json:"serial_number"`
	Hostname       string         `json:"hostname"`
	ManagementIP   string         `json:"management_ip"`
	Vendor         string         `json:"vendor"`
	Model          string         `json:"model"`
	DeviceType     string         `json:"device_type"`
	OSVersion      string         `json:"os_version"`
	SourceMode     string         `json:"source_mode"`
	IsManualLocked bool           `json:"is_manual_locked"`
	LockedFields   []string       `json:"locked_fields"`
	ExtraProps     map[string]any `json:"extra_props_jsonb"`
	CreatedBy      string         `json:"created_by"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	// Ext is an optional write-through to the separate extension table.
	Ext *DeviceExtAttr `json:"-"`
}

func (d *ManualCMDBDevice) defaults() {
	d.DeviceURI = "device:" + d.SerialNumber
	if d.DeviceType == "" {
		d.DeviceType = "Edge"
	}
	if d.SourceMode == "" {
		d.SourceMode = "MANUAL"
	}
	if d.LockedFields == nil {
		d.LockedFields = []string{}
	}
	if d.ExtraProps == nil {
		d.ExtraProps = map[string]any{}
	}
}

// ManualCMDBFilter applies to the ledger, before any graph projection.
type ManualCMDBFilter struct {
	SourceMode    string
	Offset, Limit int
}

// ManualCMDBRepository persists the manual ledger.
type ManualCMDBRepository interface {
	List(context.Context, ManualCMDBFilter) ([]ManualCMDBDevice, int, error)
	GetByURI(context.Context, string) (*ManualCMDBDevice, error)
	Upsert(context.Context, *ManualCMDBDevice) error
	BatchUpsert(context.Context, []ManualCMDBDevice) (inserted, updated int, err error)
	Delete(context.Context, string) error
}

type pgManualCMDB struct {
	pool interface {
		pgQuerier
		Begin(context.Context) (pgx.Tx, error)
	}
	removeExtension bool
}

// NewPGManualCMDBRepository uses the optional purge flag only for manual-only deletions.
func NewPGManualCMDBRepository(pool *pgxpool.Pool, removeExtension ...bool) ManualCMDBRepository {
	return &pgManualCMDB{pool: pool, removeExtension: len(removeExtension) > 0 && removeExtension[0]}
}

const manualColumns = `id,device_uri,serial_number,hostname,management_ip,vendor,model,device_type,os_version,source_mode,is_manual_locked,locked_fields,extra_props_jsonb,created_by,created_at,updated_at`

func scanManual(row pgx.Row) (ManualCMDBDevice, error) {
	var d ManualCMDBDevice
	err := row.Scan(&d.ID, &d.DeviceURI, &d.SerialNumber, &d.Hostname, &d.ManagementIP, &d.Vendor, &d.Model, &d.DeviceType, &d.OSVersion, &d.SourceMode, &d.IsManualLocked, &d.LockedFields, &d.ExtraProps, &d.CreatedBy, &d.CreatedAt, &d.UpdatedAt)
	return d, err
}
func (r *pgManualCMDB) List(ctx context.Context, f ManualCMDBFilter) ([]ManualCMDBDevice, int, error) {
	const filter = ` FROM manual_cmdb_devices WHERE ($1::text='' OR source_mode=$1)`
	var total int
	if err := r.pool.QueryRow(ctx, "SELECT count(*)"+filter, f.SourceMode).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count manual devices: %w", err)
	}
	rows, err := r.pool.Query(ctx, "SELECT "+manualColumns+filter+` ORDER BY device_uri LIMIT NULLIF($2::int,0) OFFSET $3`, f.SourceMode, max(0, f.Limit), max(0, f.Offset))
	if err != nil {
		return nil, 0, fmt.Errorf("list manual devices: %w", err)
	}
	defer rows.Close()
	out := []ManualCMDBDevice{}
	for rows.Next() {
		d, e := scanManual(rows)
		if e != nil {
			return nil, 0, fmt.Errorf("scan manual device: %w", e)
		}
		out = append(out, d)
	}
	return out, total, rows.Err()
}
func (r *pgManualCMDB) GetByURI(ctx context.Context, uri string) (*ManualCMDBDevice, error) {
	d, e := scanManual(r.pool.QueryRow(ctx, "SELECT "+manualColumns+" FROM manual_cmdb_devices WHERE device_uri=$1", uri))
	if e != nil {
		return nil, fmt.Errorf("get manual device: %w", e)
	}
	return &d, nil
}

const writeManual = `INSERT INTO manual_cmdb_devices
(device_uri,serial_number,hostname,management_ip,vendor,model,device_type,os_version,source_mode,is_manual_locked,locked_fields,extra_props_jsonb,created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
ON CONFLICT (device_uri) DO UPDATE SET
hostname=EXCLUDED.hostname,management_ip=EXCLUDED.management_ip,vendor=EXCLUDED.vendor,
model=EXCLUDED.model,device_type=EXCLUDED.device_type,os_version=EXCLUDED.os_version,
source_mode=EXCLUDED.source_mode,is_manual_locked=EXCLUDED.is_manual_locked,
locked_fields=EXCLUDED.locked_fields,extra_props_jsonb=EXCLUDED.extra_props_jsonb,
updated_at=CURRENT_TIMESTAMP(3)
RETURNING id,created_at,updated_at,created_by,(xmax=0)`

func (r *pgManualCMDB) Upsert(ctx context.Context, d *ManualCMDBDevice) error {
	batch := []ManualCMDBDevice{*d}
	if _, _, err := r.BatchUpsert(ctx, batch); err != nil {
		return err
	}
	*d = batch[0]
	return nil
}
func (r *pgManualCMDB) BatchUpsert(ctx context.Context, devs []ManualCMDBDevice) (int, int, error) {
	inserted := 0
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		b := &pgx.Batch{}
		for i := range devs {
			d := &devs[i]
			d.defaults()
			b.Queue(writeManual, d.DeviceURI, d.SerialNumber, d.Hostname, d.ManagementIP, d.Vendor, d.Model, d.DeviceType, d.OSVersion, d.SourceMode, d.IsManualLocked, d.LockedFields, d.ExtraProps, d.CreatedBy).QueryRow(func(row pgx.Row) error {
				var added bool
				if err := row.Scan(&d.ID, &d.CreatedAt, &d.UpdatedAt, &d.CreatedBy, &added); err != nil {
					return err
				}
				if added {
					inserted++
				}
				return nil
			})
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil {
			return fmt.Errorf("write manual batch: %w", err)
		}
		ext := &pgBastionRepo{db: tx}
		for _, d := range devs {
			if d.Ext != nil {
				d.Ext.DeviceUID = d.SerialNumber
				// A credential-only bind must leave existing team, tags and override untouched.
				if d.Ext.SSHCredentialID != nil && d.Ext.SiteLocation == "" && d.Ext.OwnerTeam == "" && d.Ext.MgmtIPOverride == "" && len(d.Ext.CustomTags) == 0 {
					_, err := tx.Exec(ctx, `INSERT INTO device_ext_attrs(device_uid,ssh_credential_id,updated_by)
 VALUES ($1,$2,$3) ON CONFLICT(device_uid) DO UPDATE SET
 ssh_credential_id=EXCLUDED.ssh_credential_id,updated_by=EXCLUDED.updated_by,updated_at=CURRENT_TIMESTAMP(3)`, d.SerialNumber, d.Ext.SSHCredentialID, d.Ext.UpdatedBy)
					if err != nil {
						return fmt.Errorf("bind manual credential: %w", err)
					}
					continue
				}
				if err := ext.UpsertDeviceExtAttr(ctx, d.Ext); err != nil {
					return fmt.Errorf("bind device extension: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, fmt.Errorf("commit manual devices: %w", err)
	}
	return inserted, len(devs) - inserted, nil
}
func (r *pgManualCMDB) Delete(ctx context.Context, uri string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var uid string
		if err := tx.QueryRow(ctx, "DELETE FROM manual_cmdb_devices WHERE device_uri=$1 RETURNING serial_number", uri).Scan(&uid); err != nil {
			return fmt.Errorf("delete manual device: %w", err)
		}
		if r.removeExtension {
			if _, err := tx.Exec(ctx, "DELETE FROM device_ext_attrs WHERE device_uid=$1", uid); err != nil {
				return fmt.Errorf("delete device extension: %w", err)
			}
		}
		return nil
	})
}
