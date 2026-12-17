package service

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"slices"
	"strings"
	"unicode/utf8"

	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

type manualDevice = repository.ManualCMDBDevice
type rowError struct {
	Row     int    `json:"row"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// BatchImportPreview contains normalized rows and all validation errors.
type BatchImportPreview struct {
	Items     []manualDevice `json:"items"`
	RowErrors []rowError     `json:"row_errors"`
	lines     []int
}

// BatchImportResult counts committed records.
type BatchImportResult struct {
	Inserted int `json:"inserted"`
	Updated  int `json:"updated"`
}

// CMDBImportService validates and commits assets through the shared graph pipeline.
type CMDBImportService struct {
	normalizer  *normalizer.Normalizer
	syncSvc     *SyncService
	repo, purge repository.ManualCMDBRepository
	bastion     repository.BastionRepository
	overwrite   bool
}

const maxCMDBRows = 2000

func deviceProps(d manualDevice) map[string]any {
	return map[string]any{"serial_number": d.SerialNumber, "hostname": d.Hostname, "management_ip": d.ManagementIP, "vendor": d.Vendor, "model": d.Model, "device_type": d.DeviceType, "os_version": d.OSVersion}
}
func normalizeManual(n *normalizer.Normalizer, d manualDevice) (*normalizer.NormalizedResource, error) {
	return n.Normalize(connector.Resource{ID: d.SerialNumber, Kind: "Device", Properties: deviceProps(d)})
}
func newPreview() *BatchImportPreview {
	return &BatchImportPreview{Items: []manualDevice{}, RowErrors: []rowError{}}
}
func (p *BatchImportPreview) invalid(line int, field, msg string) {
	p.RowErrors = append(p.RowErrors, rowError{line, field, msg})
}
func (s *CMDBImportService) validate(p *BatchImportPreview, line int, d manualDevice, seen map[string]bool) {
	start := len(p.RowErrors)
	d.SerialNumber = utils.NormalizeDeviceUID(d.SerialNumber)
	d.Hostname = strings.TrimSpace(d.Hostname)
	d.ManagementIP = strings.TrimSpace(d.ManagementIP)
	if d.DeviceType == "" {
		d.DeviceType = "Edge"
	}
	d.DeviceURI = "device:" + d.SerialNumber
	if !utf8.ValidString(d.SerialNumber) || d.SerialNumber == "" || strings.HasPrefix(d.SerialNumber, "device:") || strings.ContainsAny(d.SerialNumber, "/\x00") || utf8.RuneCountInString(d.SerialNumber) > 121 {
		p.invalid(line, "serial_number", "请输入 1 至 121 个字符的有效标识")
	} else if seen[d.DeviceURI] {
		p.invalid(line, "serial_number", "批次内标识重复")
	}
	seen[d.DeviceURI] = true
	if d.Hostname == "" {
		p.invalid(line, "hostname", "主机名不能为空")
	}
	if ip, e := netip.ParseAddr(d.ManagementIP); e != nil || ip.Zone() != "" {
		p.invalid(line, "management_ip", "管理地址无效")
	}
	props := deviceProps(d)
	for _, k := range []string{"hostname", "vendor", "model", "os_version", "device_type"} {
		v := props[k].(string)
		limit := 64
		if k == "hostname" {
			limit = 128
		}
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) || utf8.RuneCountInString(v) > limit {
			p.invalid(line, k, "字段内容或长度不合法")
		}
	}
	for _, k := range d.LockedFields {
		if _, ok := props[k]; !ok || k == "serial_number" {
			p.invalid(line, "locked_fields", "只能锁定可编辑的基础字段")
		}
	}
	if _, e := normalizeManual(s.normalizer, d); e != nil && start == len(p.RowErrors) {
		p.invalid(line, "device_type", "设备类型不符合本体定义")
	}
	if start == len(p.RowErrors) {
		if d.LockedFields == nil {
			d.LockedFields = []string{}
		}
		d.ExtraProps = map[string]any{}
		p.Items = append(p.Items, d)
		p.lines = append(p.lines, line)
	}
}

const csvFields = "serial_number,hostname,management_ip,vendor,model,device_type,os_version"

// ParseAndValidateCSV accepts UTF-8 CSV, including files with a BOM.
func (s *CMDBImportService) ParseAndValidateCSV(r io.Reader) (*BatchImportPreview, error) {
	br := bufio.NewReader(r)
	if prefix, e := br.Peek(3); e == nil && string(prefix) == "\ufeff" {
		if _, err := br.Discard(3); err != nil {
			return nil, err
		}
	}
	c := csv.NewReader(br)
	c.FieldsPerRecord = -1
	header, e := c.Read()
	if e != nil {
		return nil, fmt.Errorf("read csv header: %w", e)
	}
	cols := map[string]int{}
	for i, k := range header {
		k = strings.TrimSpace(k)
		if _, ok := cols[k]; ok || k == "" || !slices.Contains(strings.Split(csvFields, ","), k) {
			return nil, errors.New("invalid csv column")
		}
		cols[k] = i
	}
	for _, k := range []string{"serial_number", "hostname", "management_ip"} {
		if _, ok := cols[k]; !ok {
			return nil, fmt.Errorf("missing column %s", k)
		}
	}
	p := newPreview()
	seen := map[string]bool{}
	for count := 0; ; count++ {
		row, err := c.Read()
		if errors.Is(err, io.EOF) {
			if count == 0 {
				return nil, errors.New("empty csv")
			}
			return p, nil
		}
		if err != nil || count >= maxCMDBRows {
			return nil, errors.New("invalid csv or too many rows")
		}
		line, _ := c.FieldPos(0)
		if len(row) != len(header) {
			p.invalid(line, "row", "列数不匹配")
			continue
		}
		get := func(k string) string {
			if i, ok := cols[k]; ok {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		s.validate(p, line, manualDevice{SerialNumber: get("serial_number"), Hostname: get("hostname"), ManagementIP: get("management_ip"), Vendor: get("vendor"), Model: get("model"), DeviceType: get("device_type"), OSVersion: get("os_version"), SourceMode: "CSV_IMPORT"}, seen)
	}
}
func (s *CMDBImportService) parseJSON(r io.Reader) (*BatchImportPreview, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var ds []manualDevice
	if err := dec.Decode(&ds); err != nil || len(ds) == 0 || len(ds) > maxCMDBRows || !errors.Is(dec.Decode(new(any)), io.EOF) {
		return nil, errors.New("invalid json batch")
	}
	p := newPreview()
	seen := map[string]bool{}
	for i, d := range ds {
		if len(d.ExtraProps) > 0 {
			return nil, errors.New("unexpected import properties")
		}
		d.SourceMode = "JSON_IMPORT"
		d.ID = 0
		d.CreatedBy = ""
		s.validate(p, i+1, d, seen)
	}
	return p, nil
}

func (s *CMDBImportService) parse(r io.Reader, isJSON bool) (*BatchImportPreview, error) {
	if isJSON {
		return s.parseJSON(r)
	}
	return s.ParseAndValidateCSV(r)
}

// Preview checks existing graph and ledger identities without mutating either.
func (s *CMDBImportService) Preview(ctx context.Context, r io.Reader, isJSON, overwrite bool) (*BatchImportPreview, error) {
	p, err := s.parse(r, isJSON)
	if err != nil {
		return nil, fs.ErrInvalid
	}
	if overwrite {
		return p, nil
	}
	rows, _, err := s.List(ctx, repository.ManualCMDBFilter{})
	if err != nil {
		return nil, err
	}
	existing := make(map[string]bool, len(rows))
	for _, d := range rows {
		existing[d.DeviceURI] = true
	}
	for i, d := range p.Items {
		if existing[d.DeviceURI] {
			p.invalid(p.lines[i], "serial_number", "标识已存在，请确认是否覆盖手工记录")
		}
	}
	return p, nil
}

// Import re-parses the submitted file. No preview token or client-side validation is trusted.
func (s CMDBImportService) Import(ctx context.Context, r io.Reader, isJSON, overwrite bool, operator string) (*BatchImportResult, error) {
	p, e := s.parse(r, isJSON)
	if e != nil || len(p.RowErrors) > 0 {
		return nil, fs.ErrInvalid
	}
	s.overwrite = overwrite
	return s.CommitImport(ctx, p.Items, operator)
}

// CommitImport validates the entire batch and publishes a single change set.
func (s *CMDBImportService) CommitImport(ctx context.Context, items []repository.ManualCMDBDevice, operator string) (*BatchImportResult, error) {
	if len(items) == 0 || len(items) > maxCMDBRows {
		return nil, fs.ErrInvalid
	}
	p := newPreview()
	seen := map[string]bool{}
	for i, d := range items {
		if d.Ext != nil || len(d.ExtraProps) > 0 || (d.SourceMode != "CSV_IMPORT" && d.SourceMode != "JSON_IMPORT") {
			return nil, fs.ErrInvalid
		}
		d.CreatedBy = operator
		s.validate(p, i+1, d, seen)
	}
	if len(p.RowErrors) > 0 {
		return nil, fs.ErrInvalid
	}
	return s.mutate(ctx, p.Items, changeSet{batch: true, overwrite: s.overwrite})
}
