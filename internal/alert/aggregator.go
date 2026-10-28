package alert

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/schema"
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

// 内部常量保底 (限制内存中最多保留活跃告警条数，防 OOM)
const defaultMaxAlerts = 2000

// NewAlertAggregator 创建 AlertAggregator 实例（无 Schema 集成，URI 使用旧格式兜底）。
// 向后兼容保留；新代码请优先使用 NewAlertAggregatorWithSchema。
func NewAlertAggregator(cfg AggregatorConfig) *AlertAggregator {
	return &AlertAggregator{
		cfg:          cfg,
		normalizer:   NewAlertNormalizer(),
		activeAlerts: make(map[string]*NormalizedAlert),
		incidents:    make(map[string]*Incident),
	}
}

// NewAlertAggregatorWithSchema 创建注入了 SchemaRegistry 的 AlertAggregator。
// URI 生成格式将严格跟随 ontology/*.yaml 中的 uriTemplate，确保告警 EntityURI 与图节点 URI 一致。
//
// keyMapper 可传 nil（直接使用告警 labels 中的值作为 stableKey 值）。
// 若告警携带的是 hostname 而图中以 serial_number 作为 stableKey，需注册 keyMapper 做转换。
func NewAlertAggregatorWithSchema(cfg AggregatorConfig, registry schema.SchemaRegistry, keyMapper AlertKeyMapper) *AlertAggregator {
	return &AlertAggregator{
		cfg:          cfg,
		normalizer:   NewAlertNormalizerWithSchema(registry, keyMapper),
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
	a.cfg = cfg
}

// DismissAlert 将指定告警实例标记为 Dismiss（软屏蔽）。
// identifier 可以是告警唯一实例 ID (优先)，也可兼容传入 Fingerprint。
// by 是操作人标识（可为空字符串）。
func (a *AlertAggregator) DismissAlert(identifier, by string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var target *NormalizedAlert
	// 1. 优先按告警唯一 ID 在 activeAlerts 中查找
	for _, alt := range a.activeAlerts {
		if alt != nil && alt.ID == identifier {
			target = alt
			break
		}
	}
	// 2. 按告警唯一 ID 在 incident.Alerts 中查找
	if target == nil {
		for _, inc := range a.incidents {
			for _, a2 := range inc.Alerts {
				if a2 != nil && a2.ID == identifier {
					target = a2
					break
				}
			}
			if target != nil {
				break
			}
		}
	}
	// 3. 兜底兼容: 按指纹 Fingerprint 查找
	if target == nil {
		if alt, ok := a.activeAlerts[identifier]; ok {
			target = alt
		} else {
			for _, inc := range a.incidents {
				for _, a2 := range inc.Alerts {
					if a2 != nil && a2.Fingerprint == identifier {
						target = a2
						break
					}
				}
				if target != nil {
					break
				}
			}
		}
	}

	if target == nil {
		return ErrAlertNotFound
	}

	now := time.Now()
	target.DismissedAt = &now
	target.DismissedBy = by
	slog.Info("alert dismissed", "id", target.ID, "fingerprint", target.Fingerprint, "by", by)
	return nil
}

// RestoreAlert 取消指定告警的 Dismiss 状态，使其重新出现在 Feed 中。
// identifier 支持告警唯一实例 ID (优先) 或 Fingerprint。
func (a *AlertAggregator) RestoreAlert(identifier string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var target *NormalizedAlert
	// 1. 优先按 ID 在 activeAlerts 中查找
	for _, alt := range a.activeAlerts {
		if alt != nil && alt.ID == identifier {
			target = alt
			break
		}
	}
	// 2. 按 ID 在 incident.Alerts 中查找
	if target == nil {
		for _, inc := range a.incidents {
			for _, a2 := range inc.Alerts {
				if a2 != nil && a2.ID == identifier {
					target = a2
					break
				}
			}
			if target != nil {
				break
			}
		}
	}
	// 3. 兜底兼容: 按指纹 Fingerprint 查找
	if target == nil {
		if alt, ok := a.activeAlerts[identifier]; ok {
			target = alt
		} else {
			for _, inc := range a.incidents {
				for _, a2 := range inc.Alerts {
					if a2 != nil && a2.Fingerprint == identifier {
						target = a2
						break
					}
				}
				if target != nil {
					break
				}
			}
		}
	}

	if target == nil {
		return ErrAlertNotFound
	}

	target.DismissedAt = nil
	target.DismissedBy = ""
	slog.Info("alert restored", "id", target.ID, "fingerprint", target.Fingerprint)
	return nil
}

// BatchDismissAlerts 批量标记指定告警为 Dismiss。
func (a *AlertAggregator) BatchDismissAlerts(identifiers []string, by string) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(identifiers) == 0 {
		return 0
	}

	idSet := make(map[string]struct{}, len(identifiers))
	for _, id := range identifiers {
		idSet[id] = struct{}{}
	}

	now := time.Now()
	count := 0

	updateTarget := func(alt *NormalizedAlert) {
		if alt != nil && alt.DismissedAt == nil {
			alt.DismissedAt = &now
			alt.DismissedBy = by
			count++
		}
	}

	for _, alt := range a.activeAlerts {
		if alt == nil {
			continue
		}
		if _, ok := idSet[alt.ID]; ok {
			updateTarget(alt)
		} else if _, ok := idSet[alt.Fingerprint]; ok {
			updateTarget(alt)
		}
	}

	for _, inc := range a.incidents {
		for _, alt := range inc.Alerts {
			if alt == nil {
				continue
			}
			if _, ok := idSet[alt.ID]; ok {
				updateTarget(alt)
			} else if _, ok := idSet[alt.Fingerprint]; ok {
				updateTarget(alt)
			}
		}
	}

	slog.Info("batch alerts dismissed", "requested", len(identifiers), "updated", count, "by", by)
	return count
}

// BatchRestoreAlerts 批量恢复已标记为 Dismiss 的告警。
func (a *AlertAggregator) BatchRestoreAlerts(identifiers []string) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(identifiers) == 0 {
		return 0
	}

	idSet := make(map[string]struct{}, len(identifiers))
	for _, id := range identifiers {
		idSet[id] = struct{}{}
	}

	count := 0
	updateTarget := func(alt *NormalizedAlert) {
		if alt != nil && alt.DismissedAt != nil {
			alt.DismissedAt = nil
			alt.DismissedBy = ""
			count++
		}
	}

	for _, alt := range a.activeAlerts {
		if alt == nil {
			continue
		}
		if _, ok := idSet[alt.ID]; ok {
			updateTarget(alt)
		} else if _, ok := idSet[alt.Fingerprint]; ok {
			updateTarget(alt)
		}
	}

	for _, inc := range a.incidents {
		for _, alt := range inc.Alerts {
			if alt == nil {
				continue
			}
			if _, ok := idSet[alt.ID]; ok {
				updateTarget(alt)
			} else if _, ok := idSet[alt.Fingerprint]; ok {
				updateTarget(alt)
			}
		}
	}

	slog.Info("batch alerts restored", "requested", len(identifiers), "updated", count)
	return count
}

// Ingest 批量接收原始告警，执行归一化、去重与 Incident 聚合。
func (a *AlertAggregator) Ingest(rawAlerts []RawAlert) ([]*NormalizedAlert, []*Incident, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	var normalizedList []*NormalizedAlert
	incidentMap := make(map[string]*Incident)

	for _, raw := range rawAlerts {
		// 第 0 阶段：前置过滤与动作判定 (Drop or Silence)
		action, ruleName := matchFilterRule(raw, a.cfg.FilterRules)
		if strings.EqualFold(action, "drop") {
			slog.Info("alert filtered and dropped by rule",
				"rule", ruleName,
				"name", raw.Name,
				"severity", raw.Severity,
				"entity", raw.EntityName,
			)
			continue
		}

		isSilenced := strings.EqualFold(action, "silence")
		if isSilenced {
			slog.Info("alert matched silence rule, will be recorded in feed but excluded from incident grouping",
				"rule", ruleName,
				"name", raw.Name,
				"severity", raw.Severity,
				"entity", raw.EntityName,
			)
		}

		// 确定当前告警的去重与指纹配置 (优先使用 Provider 专属定制策略，未配置时采用 3分钟/标准维度 兜底)
		effectiveDedupWindow := 3 * time.Minute
		var matchedDedupRule *ProviderDedupRule

		if raw.ProviderID != "" {
			for i := range a.cfg.ProviderDedupRules {
				pRule := &a.cfg.ProviderDedupRules[i]
				if pRule.Enabled && strings.EqualFold(pRule.ProviderID, raw.ProviderID) {
					matchedDedupRule = pRule
					if pRule.DedupWindowMinutes > 0 {
						effectiveDedupWindow = time.Duration(pRule.DedupWindowMinutes) * time.Minute
					}
					break
				}
			}
		}

		norm := a.normalizer.NormalizeWithDedupRule(raw, matchedDedupRule)
		if isSilenced {
			if norm.Labels == nil {
				norm.Labels = make(map[string]string)
			}
			norm.Labels["silenced"] = "true"
			norm.Labels["silence_rule"] = ruleName
		}

		now := norm.StartedAt
		if now.IsZero() {
			now = time.Now()
		}

		// 1. 滑动窗口去重与计数 (使用当前告警对应的有效去重时间窗口)
		existing, found := a.activeAlerts[norm.Fingerprint]
		if found && now.Sub(existing.LastSeenAt) <= effectiveDedupWindow {
			// 在去重窗口内：累加计数与更新最近时间
			existing.Count++
			existing.LastSeenAt = now
			if existing.Severity != norm.Severity {
				// 状态或严重级别发生变更，视为 Flap 震荡
				existing.FlapCount++
				existing.Severity = norm.Severity
			}
			if isSilenced {
				if existing.Labels == nil {
					existing.Labels = make(map[string]string)
				}
				existing.Labels["silenced"] = "true"
				existing.Labels["silence_rule"] = ruleName
			}
			norm = existing
		} else {
			// 新告警或已超出旧窗口：重置/加入 activeAlerts
			if found && now.Sub(existing.LastSeenAt) > effectiveDedupWindow {
				norm.FlapCount = existing.FlapCount + 1 // 再次复发增加翻转计数
			}
			a.activeAlerts[norm.Fingerprint] = norm
		}
		normalizedList = append(normalizedList, norm)

		// 2. 聚合成 Incident（若命中了静默规则，则跳过事件聚合与报警，仅保留告警记录）
		if isSilenced {
			continue
		}

		inc := a.groupIntoIncidentLocked(norm, now)
		if inc != nil {
			incidentMap[inc.ID] = inc
		}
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

	// 1. 查找匹配的自定义关联收敛规则 (Keep Rules 风格)
	var matchedRule *CorrelationRule
	for i := range a.cfg.Rules {
		r := &a.cfg.Rules[i]
		if !r.Enabled {
			continue
		}
		// 检查适用数据源 (若配置了特定 ProviderIDs)
		if len(r.ProviderIDs) > 0 {
			providerMatched := false
			for _, pid := range r.ProviderIDs {
				if strings.EqualFold(pid, norm.ProviderID) {
					providerMatched = true
					break
				}
			}
			if !providerMatched {
				continue
			}
		}
		for _, name := range r.AlertNames {
			if matchAlertName(name, norm.Name) {
				matchedRule = r
				break
			}
		}
		if matchedRule != nil {
			break
		}
	}

	// 1.1 若未命中任何关联规则，且配置为「场景驱动模式 (StrategyIgnore)」，则直接跳过事件生成（仅在 Feed 留存）
	if matchedRule == nil && a.cfg.UnmatchedAlertStrategy == StrategyIgnore {
		slog.Debug("alert skipped incident creation due to unmatched strategy=ignore",
			"name", norm.Name,
			"entity", norm.EntityURI,
			"severity", norm.Severity,
		)
		// 显式清理关联，确保未聚合告警不会残留旧事件信息
		norm.IncidentID = ""
		norm.IncidentTitle = ""
		return nil
	}

	// 2. 确定时间窗口与收敛表达式
	groupWindow := 5 * time.Minute
	groupByExpr := "device"
	ruleID := ""
	incidentPrefix := ""

	if matchedRule != nil {
		ruleID = matchedRule.ID
		incidentPrefix = strings.TrimSpace(matchedRule.IncidentPrefix)
		if matchedRule.WindowMinutes > 0 {
			groupWindow = time.Duration(matchedRule.WindowMinutes) * time.Minute
		}
		if matchedRule.GroupBy != "" {
			groupByExpr = matchedRule.GroupBy
		}
	}

	// 3. 通用动态计算当前告警的 GroupKey
	groupKey := EvaluateGroupKey(ruleID, groupByExpr, norm)

	// 4. 查找是否存在时间重叠且 GroupKey 匹配的未关闭 Incident (优先归入最近活跃事件)
	var bestMatch *Incident
	for _, inc := range a.incidents {
		if inc.Status == IncidentStatusResolved {
			continue
		}
		// 检查时间窗口重叠
		if now.Sub(inc.WindowEnd) > groupWindow || inc.WindowStart.Sub(now) > groupWindow {
			continue
		}

		matched := false
		// 核心判定：GroupKey 命中
		if inc.GroupKey != "" && inc.GroupKey == groupKey {
			matched = true
		} else if inc.GroupKey == "" && (inc.PrimaryURI == targetURI || (deviceRootURI != "" && inc.PrimaryURI == deviceRootURI)) {
			// 兼容兜底：对于没有 GroupKey 的历史遗留事件，按主 URI 精确关联
			matched = true
		}

		if matched {
			// 若存在多个满足条件的事件，优先选择最近活跃更新 (UpdatedAt 最新) 的事件
			if bestMatch == nil || inc.UpdatedAt.After(bestMatch.UpdatedAt) {
				bestMatch = inc
			}
		}
	}

	if bestMatch != nil {
		a.appendAlertToIncident(bestMatch, norm, now)
		return bestMatch
	}

	// 5. 无匹配关联事件，创建全新 Incident
	newInc := &Incident{
		ID:           generateUUID(),
		Title:        generateIncidentTitle(norm, incidentPrefix),
		Severity:     norm.Severity,
		PrimaryURI:   targetURI,
		AffectedURIs: []string{targetURI},
		Alerts:       []*NormalizedAlert{norm},
		RuleID:       ruleID,
		GroupKey:     groupKey,
		CreatedAt:    now,
		UpdatedAt:    now,
		WindowStart:  now,
		WindowEnd:    now,
		Status:       IncidentStatusOpen,
	}
	if deviceRootURI != "" && deviceRootURI != targetURI {
		newInc.AffectedURIs = append(newInc.AffectedURIs, deviceRootURI)
	}

	// 正向绑定告警与生成的事件
	norm.IncidentID = newInc.ID
	norm.IncidentTitle = newInc.Title

	a.incidents[newInc.ID] = newInc
	return newInc
}

// appendAlertToIncident 向已有 Incident 追加告警并更新窗口与级别。
func (a *AlertAggregator) appendAlertToIncident(inc *Incident, norm *NormalizedAlert, now time.Time) {
	// 正向绑定告警与事件
	norm.IncidentID = inc.ID
	norm.IncidentTitle = inc.Title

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

// ListIncidentsPaged 分页并多维过滤查询聚合事件
func (a *AlertAggregator) ListIncidentsPaged(query IncidentQueryParams) *IncidentPageResult {
	a.mu.RLock()
	defer a.mu.RUnlock()

	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	severityWeight := func(s Severity) int {
		switch s {
		case SeverityCritical:
			return 1
		case SeverityMajor:
			return 2
		case SeverityMinor:
			return 3
		case SeverityWarning:
			return 4
		case SeverityInfo:
			return 5
		default:
			return 6
		}
	}

	kw := strings.ToLower(strings.TrimSpace(query.Keyword))

	var filtered []*Incident
	for _, inc := range a.incidents {
		if query.Status != "" && inc.Status != query.Status {
			continue
		}
		if query.Severity != "" && inc.Severity != query.Severity {
			continue
		}
		if query.PrimaryURI != "" && inc.PrimaryURI != query.PrimaryURI {
			continue
		}
		if query.StartTime != nil && inc.CreatedAt.Before(*query.StartTime) {
			continue
		}
		if query.EndTime != nil && inc.CreatedAt.After(*query.EndTime) {
			continue
		}
		if query.HasRCA != nil {
			if *query.HasRCA && !inc.HasRCAReport {
				continue
			}
			if !*query.HasRCA && inc.HasRCAReport {
				continue
			}
		}
		if kw != "" {
			matchTitle := strings.Contains(strings.ToLower(inc.Title), kw)
			matchURI := strings.Contains(strings.ToLower(inc.PrimaryURI), kw)
			matchID := strings.Contains(strings.ToLower(inc.ID), kw)
			matchAffected := false
			for _, uri := range inc.AffectedURIs {
				if strings.Contains(strings.ToLower(uri), kw) {
					matchAffected = true
					break
				}
			}
			if !matchTitle && !matchURI && !matchID && !matchAffected {
				continue
			}
		}
		filtered = append(filtered, inc)
	}

	sort.Slice(filtered, func(i, j int) bool {
		iResolved := filtered[i].Status == IncidentStatusResolved
		jResolved := filtered[j].Status == IncidentStatusResolved
		if iResolved != jResolved {
			return !iResolved
		}
		if filtered[i].Severity != filtered[j].Severity {
			return severityWeight(filtered[i].Severity) < severityWeight(filtered[j].Severity)
		}
		return filtered[i].UpdatedAt.After(filtered[j].UpdatedAt)
	})

	total := len(filtered)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	items := filtered[start:end]
	if items == nil {
		items = []*Incident{}
	}

	return &IncidentPageResult{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}
}

// ListIncidents 列出所有聚合事件（支持数量限制与状态过滤）。
func (a *AlertAggregator) ListIncidents(limit int, status string) []*Incident {
	res := a.ListIncidentsPaged(IncidentQueryParams{
		Page:     1,
		PageSize: limit,
		Status:   IncidentStatus(status),
	})
	return res.Items
}

// GetStats 汇总当前内存中所有活跃事件的宏观统计指标与降噪成效。
func (a *AlertAggregator) GetStats() *IncidentStats {
	a.mu.RLock()
	defer a.mu.RUnlock()

	stats := &IncidentStats{}
	for _, inc := range a.incidents {
		if inc.Status == IncidentStatusResolved {
			continue
		}
		stats.TotalOpen++
		switch inc.Severity {
		case SeverityCritical:
			stats.CriticalCount++
		case SeverityMajor:
			stats.MajorCount++
		case SeverityWarning:
			stats.WarningCount++
		case SeverityInfo:
			stats.InfoCount++
		}

		if len(inc.Alerts) > 0 {
			for _, alt := range inc.Alerts {
				if alt != nil && alt.Count > 0 {
					stats.TotalRawAlerts += alt.Count
				} else {
					stats.TotalRawAlerts++
				}
			}
		} else {
			stats.TotalRawAlerts++
		}
	}

	if stats.TotalRawAlerts > 0 && stats.TotalRawAlerts > stats.TotalOpen {
		stats.NoiseReductionRate = float64(stats.TotalRawAlerts-stats.TotalOpen) / float64(stats.TotalRawAlerts) * 100.0
	} else if stats.TotalOpen == 0 {
		stats.NoiseReductionRate = 100.0
	} else {
		stats.NoiseReductionRate = 0.0
	}

	return stats
}

// ListAlertsPaged 分页与多维检索查询所有已归一化告警流（Alerts Feed）。
func (a *AlertAggregator) ListAlertsPaged(query AlertQueryParams) *AlertPageResult {
	a.mu.RLock()
	defer a.mu.RUnlock()

	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	alertMap := make(map[string]*NormalizedAlert)
	for fp, alt := range a.activeAlerts {
		if alt != nil {
			cp := *alt
			if cp.IncidentID != "" {
				if inc, exists := a.incidents[cp.IncidentID]; exists {
					cp.IncidentTitle = inc.Title
				} else {
					// 关联的 Incident 已被删除，清除失效关联
					cp.IncidentID = ""
					cp.IncidentTitle = ""
				}
			}
			alertMap[fp] = &cp
		}
	}
	for _, inc := range a.incidents {
		for _, alt := range inc.Alerts {
			if alt != nil {
				if existing, ok := alertMap[alt.Fingerprint]; !ok || alt.LastSeenAt.After(existing.LastSeenAt) {
					cp := *alt
					// 若从事件中回填，保持其事件属性
					if cp.IncidentID == "" {
						cp.IncidentID = inc.ID
					}
					cp.IncidentTitle = inc.Title
					alertMap[alt.Fingerprint] = &cp
				}
			}
		}
	}

	var activeTotal, dismissedTotal int
	for _, alt := range alertMap {
		if alt.DismissedAt != nil {
			dismissedTotal++
		} else {
			activeTotal++
		}
	}

	kw := strings.ToLower(strings.TrimSpace(query.Keyword))
	sev := strings.ToLower(strings.TrimSpace(string(query.Severity)))
	pid := strings.ToLower(strings.TrimSpace(query.ProviderID))

	dismissedFilter := strings.ToLower(strings.TrimSpace(query.Dismissed))
	if query.DismissedOnly {
		dismissedFilter = "only"
	} else if query.IncludeDismissed && dismissedFilter == "" {
		dismissedFilter = "all"
	}
	if dismissedFilter == "" {
		dismissedFilter = "false" // 默认仅活跃告警
	}

	var filtered []*NormalizedAlert
	for _, alt := range alertMap {
		// 三态过滤: "only"/"true"(仅已忽略), "all"(全部), "false"(仅活跃)
		switch dismissedFilter {
		case "only", "true":
			if alt.DismissedAt == nil {
				continue
			}
		case "all":
			// 全部展示
		default:
			if alt.DismissedAt != nil {
				continue
			}
		}
		if sev != "" && strings.ToLower(string(alt.Severity)) != sev {
			continue
		}
		if pid != "" && strings.ToLower(alt.ProviderID) != pid && strings.ToLower(alt.ProviderName) != pid {
			continue
		}
		if query.FlappingOnly && alt.FlapCount <= 0 {
			continue
		}
		if query.StartTime != nil && alt.LastSeenAt.Before(*query.StartTime) {
			continue
		}
		if query.EndTime != nil && alt.LastSeenAt.After(*query.EndTime) {
			continue
		}
		if kw != "" {
			matchName := strings.Contains(strings.ToLower(alt.Name), kw)
			matchURI := strings.Contains(strings.ToLower(alt.EntityURI), kw)
			matchFP := strings.Contains(strings.ToLower(alt.Fingerprint), kw)
			matchDesc := strings.Contains(strings.ToLower(alt.Description), kw)
			matchLabels := false
			for k, v := range alt.Labels {
				if strings.Contains(strings.ToLower(k+":"+v), kw) {
					matchLabels = true
					break
				}
			}
			if !matchName && !matchURI && !matchFP && !matchDesc && !matchLabels {
				continue
			}
		}
		filtered = append(filtered, alt)
	}

	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].LastSeenAt.After(filtered[j].LastSeenAt)
	})

	total := len(filtered)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	items := filtered[start:end]
	if items == nil {
		items = []*NormalizedAlert{}
	}

	return &AlertPageResult{
		Items:          items,
		Total:          total,
		ActiveTotal:    activeTotal,
		DismissedTotal: dismissedTotal,
		Page:           page,
		PageSize:       pageSize,
	}
}

// ListAlerts 查询所有已归一化告警流（兼容旧包装器）。
func (a *AlertAggregator) ListAlerts(limit int, severity, providerID, keyword string) []*NormalizedAlert {
	res := a.ListAlertsPaged(AlertQueryParams{
		Page:       1,
		PageSize:   limit,
		Severity:   Severity(severity),
		ProviderID: providerID,
		Keyword:    keyword,
	})
	return res.Items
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
		// 恢复 activeAlerts 缓存，保障去重窗口连续并正向设置关联
		for _, alt := range inc.Alerts {
			if alt != nil && alt.Fingerprint != "" {
				alt.IncidentID = inc.ID
				alt.IncidentTitle = inc.Title
				a.activeAlerts[alt.Fingerprint] = alt
			}
		}
	}
}

// LoadAlerts 从外部持久化存储中预热恢复最近的活跃告警流（包含未聚类独立告警）。
func (a *AlertAggregator) LoadAlerts(alerts []*NormalizedAlert) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, alt := range alerts {
		if alt != nil && alt.Fingerprint != "" {
			if existing, ok := a.activeAlerts[alt.Fingerprint]; !ok || alt.LastSeenAt.After(existing.LastSeenAt) {
				cp := *alt
				a.activeAlerts[alt.Fingerprint] = &cp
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

// DeleteIncident 从内存缓存中删除指定 Incident。
func (a *AlertAggregator) DeleteIncident(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.incidents[id]; !ok {
		return ErrIncidentNotFound
	}
	delete(a.incidents, id)
	for _, alt := range a.activeAlerts {
		if alt != nil && alt.IncidentID == id {
			alt.IncidentID = ""
			alt.IncidentTitle = ""
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// 辅助函数
// ---------------------------------------------------------------------------

func extractDeviceRootURI(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) >= 2 {
		switch parts[0] {
		case "device":
			return fmt.Sprintf("device:%s", parts[1])
		case "iface":
			// 支持本体规范 iface:{device_serial}_{if_name}
			if idx := strings.LastIndex(parts[1], "_"); idx > 0 {
				return fmt.Sprintf("device:%s", parts[1][:idx])
			}
			return fmt.Sprintf("device:%s", parts[1])
		case "interface", "isis", "bgp", "ospf", "tunnel", "segment_list", "port":
			return fmt.Sprintf("device:%s", parts[1])
		}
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

func generateIncidentTitle(norm *NormalizedAlert, prefix string) string {
	if prefix != "" {
		// 格式化例如: "[骨干风暴] [interface:pe-01:ge-0-0-1] LinkDown"
		return fmt.Sprintf("%s [%s] %s", prefix, norm.EntityURI, norm.Name)
	}
	return fmt.Sprintf("[%s] %s 异常告警", norm.EntityURI, norm.Name)
}

func generateUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// matchFilterRule 匹配第一条命中的前置过滤/静默规则，并返回拦截动作 (drop/silence) 及规则名称
func matchFilterRule(raw RawAlert, rules []FilterRule) (action string, ruleName string) {
	for _, r := range rules {
		if !r.Enabled {
			continue
		}

		// 防御：若规则未配置任何有效匹配条件，则视为无效规则跳过，防止空规则全量误杀
		hasCondition := len(r.ProviderIDs) > 0 || len(r.Sources) > 0 || len(r.AlertNames) > 0 || len(r.Severities) > 0 || r.EntityPattern != "" || len(r.LabelMatch) > 0
		if !hasCondition {
			continue
		}

		// 0. 匹配数据源 Provider ID (若配置)
		if len(r.ProviderIDs) > 0 {
			matched := false
			for _, pid := range r.ProviderIDs {
				if strings.EqualFold(pid, raw.ProviderID) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}

		// 1. 匹配数据源技术标识 (若配置)
		if len(r.Sources) > 0 {
			matched := false
			for _, s := range r.Sources {
				if strings.EqualFold(s, raw.Source) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}

		// 2. 匹配告警名称 (若配置)
		if len(r.AlertNames) > 0 {
			matched := false
			for _, name := range r.AlertNames {
				if matchAlertName(name, raw.Name) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}

		// 3. 匹配严重级别 (若配置)
		if len(r.Severities) > 0 {
			matched := false
			for _, sev := range r.Severities {
				if strings.EqualFold(string(sev), string(raw.Severity)) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}

		// 4. 匹配实体名称/URI 包含 (若配置)
		if r.EntityPattern != "" {
			pattern := strings.ToLower(r.EntityPattern)
			if !strings.Contains(strings.ToLower(raw.EntityName), pattern) &&
				!strings.Contains(strings.ToLower(raw.Labels["uri"]), pattern) &&
				!strings.Contains(strings.ToLower(raw.Labels["device"]), pattern) &&
				!strings.Contains(strings.ToLower(raw.Labels["hostname"]), pattern) {
				continue
			}
		}

		// 5. 匹配标签键值 (若配置，要求配置的所有键值全匹配)
		if len(r.LabelMatch) > 0 {
			allMatch := true
			for k, v := range r.LabelMatch {
				if raw.Labels == nil || !strings.EqualFold(raw.Labels[k], v) {
					allMatch = false
					break
				}
			}
			if !allMatch {
				continue
			}
		}

		// 命中规则：获取动作与规则名称
		act := strings.ToLower(strings.TrimSpace(r.Action))
		if act == "" {
			act = "drop"
		}
		name := r.Name
		if name == "" {
			name = r.ID
		}
		return act, name
	}
	return "", ""
}

// matchAlertName 智能匹配告警名称（支持忽略大小写精确匹配与通配符 * 匹配，如 "Link*"、"*Drop*"）
func matchAlertName(pattern, alertName string) bool {
	p := strings.TrimSpace(pattern)
	a := strings.TrimSpace(alertName)
	if p == "" || a == "" {
		return false
	}
	// 1. 完全相等（忽略大小写）
	if strings.EqualFold(p, a) {
		return true
	}
	// 2. 通配符 glob 匹配 (如 "Link*", "*Flap*", "*Drop*")
	if strings.Contains(p, "*") {
		matched, err := path.Match(strings.ToLower(p), strings.ToLower(a))
		if err == nil && matched {
			return true
		}
	}
	return false
}
