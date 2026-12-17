package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"slices"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

// NewCMDBImportService shares the pipeline and publication lock with FullSync.
// purge is a ledger scoped to remove extensions for manual-only deletions.
func NewCMDBImportService(syncSvc *SyncService, repo, purge repository.ManualCMDBRepository, bastion repository.BastionRepository) *CMDBImportService {
	return &CMDBImportService{syncSvc: syncSvc, normalizer: syncSvc.normalizer, repo: repo, purge: purge, bastion: bastion}
}

type assetRow struct {
	DeviceURI  string         `json:"device_uri"`
	SourceMode string         `json:"source_mode"`
	Controller bool           `json:"controller"`
	Manual     *manualDevice  `json:"manual,omitempty"`
	Effective  map[string]any `json:"effective"`
}

func readLedger(ctx context.Context, r repository.ManualCMDBRepository) (map[string]manualDevice, error) {
	rows, _, err := r.List(ctx, repository.ManualCMDBFilter{})
	if err != nil {
		return nil, fmt.Errorf("list ledger: %w", err)
	}
	out := make(map[string]manualDevice, len(rows))
	for _, d := range rows {
		out[d.DeviceURI] = d
	}
	return out, nil
}

// List joins by stable URI before filtering and pagination.
func (s *CMDBImportService) List(ctx context.Context, f repository.ManualCMDBFilter) ([]assetRow, int, error) {
	switch f.SourceMode {
	case "", "ALL", "CONTROLLER", "MANUAL":
	default:
		return nil, 0, fs.ErrInvalid
	}
	if f.Offset < 0 || f.Limit < 0 {
		return nil, 0, fs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s.syncSvc.lock.RLock()
	defer s.syncSvc.lock.RUnlock()
	records, err := readLedger(ctx, s.repo)
	if err != nil {
		return nil, 0, err
	}
	nodes, _, err := s.syncSvc.graph.ListNodes(ctx, "default", "Device", 0, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("list active devices: %w", err)
	}
	all := make(map[string]assetRow, len(nodes))
	for _, n := range nodes {
		if n.Props["source_mode"] == "MANUAL" {
			if _, ok := records[n.URI]; !ok {
				continue
			}
		}
		effective := map[string]any{}
		for _, k := range []string{"serial_number", "hostname", "management_ip", "vendor", "model", "device_type", "os_version", "status"} {
			if v, ok := n.Props[k]; ok {
				effective[k] = v
			}
		}
		all[n.URI] = assetRow{DeviceURI: n.URI, Controller: n.Props["source_mode"] != "MANUAL", SourceMode: "CONTROLLER", Effective: effective}
	}
	for uri, d := range records {
		row := all[uri]
		row.DeviceURI = uri
		row.Manual = &d
		row.SourceMode = d.SourceMode
		if row.Effective == nil {
			row.Effective = deviceProps(d)
		}
		all[uri] = row
	}
	keys := make([]string, 0, len(all))
	for uri, row := range all {
		if (f.SourceMode == "MANUAL" && row.Manual == nil) || (f.SourceMode == "CONTROLLER" && !row.Controller) {
			continue
		}
		keys = append(keys, uri)
	}
	slices.Sort(keys)
	total := len(keys)
	keys = keys[min(total, f.Offset):]
	if f.Limit > 0 {
		keys = keys[:min(f.Limit, len(keys))]
	}
	out := make([]assetRow, 0, len(keys))
	for _, k := range keys {
		out = append(out, all[k])
	}
	return out, total, nil
}

func (s *CMDBImportService) Save(ctx context.Context, d manualDevice, uid, operator string, overwrite bool) (*manualDevice, error) {
	if uid != "" && d.SerialNumber == "" {
		d.SerialNumber = uid
	}
	d.CreatedBy = operator
	d.SourceMode = "MANUAL"
	p := newPreview()
	s.validate(p, 1, d, map[string]bool{})
	if len(p.RowErrors) > 0 || len(d.ExtraProps) > 0 {
		return nil, fs.ErrInvalid
	}
	d = p.Items[0]
	if uid != "" && uid != d.SerialNumber {
		return nil, fs.ErrInvalid
	}
	if d.Ext != nil {
		if uid != "" || operator == "controller_sync" || s.bastion == nil {
			return nil, fs.ErrInvalid
		}
		ext := d.Ext
		if ext.MgmtIPOverride != "" {
			if _, e := netip.ParseAddr(ext.MgmtIPOverride); e != nil {
				return nil, fs.ErrInvalid
			}
		}
		if ext.SSHCredentialID != nil {
			if *ext.SSHCredentialID <= 0 {
				return nil, fs.ErrInvalid
			}
			if _, err := s.bastion.GetCredential(ctx, *ext.SSHCredentialID); err != nil {
				if errors.Is(err, repository.ErrBastionCredentialNotFound) {
					return nil, fs.ErrInvalid
				}
				return nil, fmt.Errorf("validate credential: %w", err)
			}
		}
		ext.DeviceUID = d.SerialNumber
		ext.UpdatedBy = operator
	}
	ds := []manualDevice{d}
	_, err := s.mutate(ctx, ds, changeSet{edit: uid != "", overwrite: overwrite})
	if err != nil {
		return nil, err
	}
	return &ds[0], nil
}
func (s *CMDBImportService) Delete(ctx context.Context, uid string) error {
	if uid == "" || utils.NormalizeDeviceUID(uid) != uid {
		return fs.ErrInvalid
	}
	_, err := s.mutate(ctx, []manualDevice{{DeviceURI: "device:" + uid}}, changeSet{remove: true})
	return err
}

type changeSet struct{ edit, remove, overwrite, batch bool }

func (s *CMDBImportService) mutate(ctx context.Context, ds []manualDevice, op changeSet) (*BatchImportResult, error) {
	syncSvc := s.syncSvc
	before, err := syncSvc.graphBaseline(ctx)
	if err != nil {
		return nil, fmt.Errorf("read graph: %w", err)
	}
	current := make(map[string]assembler.Node, len(before.Nodes))
	for _, n := range before.Nodes {
		current[n.URI] = n
	}
	// Refresh authoritative values outside the write lock only for overlapping devices.
	var auto []normalizer.NormalizedResource
	for _, d := range ds {
		if n, ok := current[d.DeviceURI]; ok && n.Props["source_mode"] != "MANUAL" {
			if !op.edit && !op.remove && !op.overwrite {
				return nil, fs.ErrExist
			}
			auto, _, err = syncSvc.collectNormalized(ctx, true)
			if err != nil {
				return nil, fmt.Errorf("refresh controller: %w", err)
			}
			break
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	syncSvc.lock.Lock()
	defer syncSvc.lock.Unlock()
	if err = syncSvc.verifyBaseline(ctx, before); err != nil {
		return nil, err
	}
	records, err := readLedger(ctx, s.repo)
	if err != nil {
		return nil, err
	}
	byURI := map[string]normalizer.NormalizedResource{}
	for _, n := range auto {
		byURI[n.URI] = n
	}
	var selected []normalizer.NormalizedResource
	for i, d := range ds {
		prev, exists := records[d.DeviceURI]
		if (op.remove || op.edit) && !exists {
			return nil, fs.ErrNotExist
		}
		if exists && !op.edit && !op.remove && !op.overwrite {
			return nil, fs.ErrExist
		}
		if op.edit {
			ds[i].SourceMode = prev.SourceMode
			ds[i].CreatedBy = prev.CreatedBy
			ds[i].ExtraProps = prev.ExtraProps
		}
		if n, ok := current[d.DeviceURI]; ok && n.Props["source_mode"] != "MANUAL" {
			original, found := byURI[d.DeviceURI]
			if !found {
				return nil, errors.New("controller device no longer available")
			}
			selected = append(selected, original)
		}
	}
	pureDelete := op.remove && len(selected) == 0
	target, ok := syncSvc.graph.(graphReplacer)
	if !ok {
		return nil, errors.New("missing graph rollback capability")
	}
	if pureDelete {
		if s.purge == nil {
			return nil, errors.New("missing extension cleanup repository")
		}
		err = syncSvc.graph.DeleteByURIs(ctx, "default", []string{ds[0].DeviceURI})
	} else {
		inputs := ds
		if op.remove {
			inputs = nil
		}
		merged, e := mergeManual(s.normalizer, selected, inputs)
		if e != nil {
			return nil, e
		}
		model, _, e := syncSvc.assembler.Assemble(merged)
		if e != nil {
			return nil, fmt.Errorf("assemble manual devices: %w", e)
		}
		if len(model.Nodes) != len(ds) {
			return nil, errors.New("incomplete device projection")
		}
		if len(selected) == 0 {
			err = syncSvc.graph.Upsert(ctx, "default", model.Nodes, nil)
		} else {
			// Incremental property merges cannot remove previously locked optional keys.
			next := slices.Clone(before.Nodes)
			positions := map[string]int{}
			for i, n := range next {
				positions[n.URI] = i
			}
			for _, n := range model.Nodes {
				if i, found := positions[n.URI]; found {
					next[i] = n
				} else {
					next = append(next, n)
				}
			}
			err = target.ReplaceGraph(ctx, "default", next, before.Relations)
		}
	}
	result := &BatchImportResult{}
	if err == nil {
		switch {
		case pureDelete:
			err = s.purge.Delete(ctx, ds[0].DeviceURI)
		case op.remove:
			err = s.repo.Delete(ctx, ds[0].DeviceURI)
		case op.batch:
			result.Inserted, result.Updated, err = s.repo.BatchUpsert(ctx, ds)
		default:
			err = s.repo.Upsert(ctx, &ds[0])
		}
	}
	if err != nil {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer stop()
		if restoreErr := target.ReplaceGraph(cleanup, "default", before.Nodes, before.Relations); restoreErr != nil {
			slog.Error("cmdb graph compensation failed", "count", len(ds))
			return nil, errors.Join(err, fmt.Errorf("restore graph: %w", restoreErr))
		}
		return nil, fmt.Errorf("apply device change: %w", err)
	}
	return result, nil
}
