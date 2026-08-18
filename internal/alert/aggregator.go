package alert

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrIncidentNotFound = errors.New("incident not found")
)

// AlertAggregator 告警去重、抑制与事件化聚合引擎。
type AlertAggregator struct {
	mu         sync.RWMutex
	cfg        AggregatorConfig
	normalizer *AlertNormalizer

	// 告警指纹缓存 (用于滑动窗口去重与计数): fingerprint -> NormalizedAlert
	activeAlerts map[string]*NormalizedAlert

	// 聚合事件缓存: incident_id -> Incident
	incidents map[string]*Incident
}

// NewAlertAggregator 创建 AlertAggregator 实例。
func NewAlertAggregator(cfg AggregatorConfig) *AlertAggregator {
	if cfg.DedupWindowMinutes <= 0 {
		cfg.DedupWindowMinutes = 3
	}
	if cfg.GroupWindowMinutes <= 0 {
		cfg.GroupWindowMinutes = 5
	}
	if len(cfg.FingerprintFields) == 0 {
		cfg.FingerprintFields = []string{"source", "name", "entity_uri"}
	}
	if cfg.MaxAlerts <= 0 {
		cfg.MaxAlerts = 2000
	}

	return &AlertAggregator{
		cfg:          cfg,
		normalizer:   NewAlertNormalizer(),
		activeAlerts: make(map[string]*NormalizedAlert),
		incidents:    make(map[string]*Incident),
	}
}

// GetConfig 获取当前告警治理与去重配置。
func (a *AlertAggregator) GetConfig() AggregatorConfig {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

// UpdateConfig 动态更新告警治理与去重配置。
func (a *AlertAggregator) UpdateConfig(cfg AggregatorConfig) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if cfg.DedupWindowMinutes <= 0 {
		cfg.DedupWindowMinutes = 3
	}
	if cfg.GroupWindowMinutes <= 0 {
		cfg.GroupWindowMinutes = 5
	}
	if len(cfg.FingerprintFields) == 0 {
		cfg.FingerprintFields = []string{"source", "name", "entity_uri"}
	}
	if cfg.MaxAlerts <= 0 {
		cfg.MaxAlerts = 2000
	}
	a.cfg = cfg
}

// Ingest 批量接收原始告警，执行归一化、去重与 Incident 聚合。
func (a *AlertAggregator) Ingest(rawAlerts []RawAlert) ([]*NormalizedAlert, []*Incident, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	var normalizedList []*NormalizedAlert
	incidentMap := make(map[string]*Incident)
	dedupWindow := time.Duration(a.cfg.DedupWindowMinutes) * time.Minute

	for _, raw := range rawAlerts {
		norm := a.normalizer.NormalizeWithConfig(raw, a.cfg)
		now := norm.StartedAt
		if now.IsZero() {
			now = time.Now()
		}

		// 1. 滑动窗口去重与计数
		existing, found := a.activeAlerts[norm.Fingerprint]
		if found && now.Sub(existing.LastSeenAt) <= dedupWindow {
			// 在去重窗口内：累加计数与更新最近时间
			existing.Count++
			existing.LastSeenAt = now
			if existing.Severity != norm.Severity {
				// 状态或严重级别发生变更，视为 Flap 震荡
				existing.FlapCount++
				existing.Severity = norm.Severity
			}
			norm = existing
		} else {
			// 新告警或已超出旧窗口：重置/加入 activeAlerts
			if found && now.Sub(existing.LastSeenAt) > dedupWindow {
				norm.FlapCount = existing.FlapCount + 1 // 再次复发增加翻转计数
			}
			a.activeAlerts[norm.Fingerprint] = norm
		}
		normalizedList = append(normalizedList, norm)

		// 2. 聚合成 Incident
		inc := a.groupIntoIncidentLocked(norm, now)
		incidentMap[inc.ID] = inc
	}

	// 转换为列表
	var affectedIncidents []*Incident
	for _, inc := range incidentMap {
		affectedIncidents = append(affectedIncidents, inc)
	}

	// 按时间倒序排序
	sort.Slice(affectedIncidents, func(i, j int) bool {
		return affectedIncidents[i].UpdatedAt.After(affectedIncidents[j].UpdatedAt)
	})

	return normalizedList, affectedIncidents, nil
}

// groupIntoIncidentLocked 根据拓扑实体与时间窗口查找或创建聚合事件。
func (a *AlertAggregator) groupIntoIncidentLocked(norm *NormalizedAlert, now time.Time) *Incident {
	targetURI := norm.EntityURI
	deviceRootURI := extractDeviceRootURI(targetURI)
	groupWindow := time.Duration(a.cfg.GroupWindowMinutes) * time.Minute

	// 1. 查找是否存在时间重叠且实体关联的未关闭 Incident
	for _, inc := range a.incidents {
		if inc.Status == IncidentStatusResolved {
			continue
		}
		// 检查时间窗口重叠
		if now.Sub(inc.WindowEnd) > groupWindow || inc.WindowStart.Sub(now) > groupWindow {
			continue
		}

		// 检查实体关联性（属于同一设备、同一接口或已有受影响集合包含）
		isRelated := false
		if inc.PrimaryURI == targetURI || inc.PrimaryURI == deviceRootURI {
			isRelated = true
		} else {
			for _, aff := range inc.AffectedURIs {
				if aff == targetURI || aff == deviceRootURI || extractDeviceRootURI(aff) == deviceRootURI {
					isRelated = true
					break
				}
			}
		}

		if isRelated {
			// 归入此 Incident
			a.appendAlertToIncident(inc, norm, now)
			return inc
		}
	}

	// 2. 无匹配关联事件，创建全新 Incident
	newInc := &Incident{
		ID:           generateUUID(),
		Title:        generateIncidentTitle(norm),
		Severity:     norm.Severity,
		PrimaryURI:   targetURI,
		AffectedURIs: []string{targetURI},
		Alerts:       []*NormalizedAlert{norm},
		CreatedAt:    now,
		UpdatedAt:    now,
		WindowStart:  now,
		WindowEnd:    now,
		Status:       IncidentStatusOpen,
	}
	if deviceRootURI != "" && deviceRootURI != targetURI {
		newInc.AffectedURIs = append(newInc.AffectedURIs, deviceRootURI)
	}

	a.incidents[newInc.ID] = newInc
	return newInc
}

// appendAlertToIncident 向已有 Incident 追加告警并更新窗口与级别。
func (a *AlertAggregator) appendAlertToIncident(inc *Incident, norm *NormalizedAlert, now time.Time) {
	// 更新时间窗口
	if now.After(inc.WindowEnd) {
		inc.WindowEnd = now
	}
	if now.Before(inc.WindowStart) {
		inc.WindowStart = now
	}
	inc.UpdatedAt = now

	// 升级 Incident 严重级别
	if severityWeight(norm.Severity) > severityWeight(inc.Severity) {
		inc.Severity = norm.Severity
	}

	// 检查是否已经在 Alerts 列表中（基于 Fingerprint）
	found := false
	for i, existing := range inc.Alerts {
		if existing.Fingerprint == norm.Fingerprint {
			inc.Alerts[i] = norm // 更新最新引用
			found = true
			break
		}
	}
	if !found {
		inc.Alerts = append(inc.Alerts, norm)
	}

	// 追加受影响 URI
	addUniqueURI(&inc.AffectedURIs, norm.EntityURI)
	deviceRootURI := extractDeviceRootURI(norm.EntityURI)
	if deviceRootURI != "" {
		addUniqueURI(&inc.AffectedURIs, deviceRootURI)
	}

	// 更新标题（包含聚合告警数量）
	if len(inc.Alerts) > 1 {
		inc.Title = fmt.Sprintf("[%s] %s 等 %d 项关联异常", inc.PrimaryURI, norm.Name, len(inc.Alerts))
	}
}

// ListIncidents 列出所有聚合事件（支持数量限制与状态过滤）。
func (a *AlertAggregator) ListIncidents(limit int, status string) []*Incident {
	a.mu.RLock()
	defer a.mu.RUnlock()

	var result []*Incident
	for _, inc := range a.incidents {
		if status != "" && string(inc.Status) != status {
			continue
		}
		result = append(result, inc)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})

	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result
}

// GetIncident 获取单个事件详情。
func (a *AlertAggregator) GetIncident(id string) (*Incident, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	inc, ok := a.incidents[id]
	if !ok {
		return nil, ErrIncidentNotFound
	}
	return inc, nil
}

// LoadIncidents 从外部持久化存储中预热恢复未解决的 Incident 列表。
func (a *AlertAggregator) LoadIncidents(incidents []*Incident) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, inc := range incidents {
		if inc == nil {
			continue
		}
		a.incidents[inc.ID] = inc
		// 恢复 activeAlerts 缓存，保障去重窗口连续
		for _, alt := range inc.Alerts {
			if alt != nil && alt.Fingerprint != "" {
				a.activeAlerts[alt.Fingerprint] = alt
			}
		}
	}
}

// ResolveIncident 标记 Incident 为已解决。
func (a *AlertAggregator) ResolveIncident(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	inc, ok := a.incidents[id]
	if !ok {
		return ErrIncidentNotFound
	}
	inc.Status = IncidentStatusResolved
	inc.UpdatedAt = time.Now()
	return nil
}

// ---------------------------------------------------------------------------
// 辅助函数
// ---------------------------------------------------------------------------

func extractDeviceRootURI(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) >= 3 && parts[0] == "interface" {
		return fmt.Sprintf("device:%s", parts[1])
	}
	if len(parts) >= 2 && parts[0] == "device" {
		return uri
	}
	return ""
}

func addUniqueURI(list *[]string, uri string) {
	if uri == "" {
		return
	}
	for _, item := range *list {
		if item == uri {
			return
		}
	}
	*list = append(*list, uri)
}

func severityWeight(s Severity) int {
	switch s {
	case SeverityCritical:
		return 5
	case SeverityMajor:
		return 4
	case SeverityMinor:
		return 3
	case SeverityWarning:
		return 2
	case SeverityInfo:
		return 1
	default:
		return 0
	}
}

func generateIncidentTitle(norm *NormalizedAlert) string {
	return fmt.Sprintf("[%s] %s 异常告警", norm.EntityURI, norm.Name)
}

func generateUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
