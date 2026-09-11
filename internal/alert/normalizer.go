package alert

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AlertNormalizer 负责将多源异构 RawAlert 转换为带有统一 EntityURI 的 NormalizedAlert。
type AlertNormalizer struct{}

// NewAlertNormalizer 创建 AlertNormalizer 实例。
func NewAlertNormalizer() *AlertNormalizer {
	return &AlertNormalizer{}
}

// Normalize 将单条 RawAlert 转换为 NormalizedAlert (使用默认指纹配置)。
func (n *AlertNormalizer) Normalize(raw RawAlert) *NormalizedAlert {
	return n.NormalizeWithDedupRule(raw, nil)
}

// NormalizeWithDedupRule 使用数据源专属去重规则 (若为空则采用默认指纹维度) 将单条 RawAlert 转换为 NormalizedAlert。
func (n *AlertNormalizer) NormalizeWithDedupRule(raw RawAlert, dedupRule *ProviderDedupRule) *NormalizedAlert {
	now := time.Now()
	startedAt := raw.StartedAt
	if startedAt.IsZero() {
		startedAt = now
	}

	entityType, entityURI := n.inferEntityURI(raw)
	severity := raw.Severity
	if severity == "" {
		severity = SeverityWarning
	}

	fingerprintFields := []string{"source", "name", "entity_uri"}
	ignoredLabels := []string{"timestamp", "time", "count", "description", "value", "temp", "pid"}

	if dedupRule != nil {
		if len(dedupRule.FingerprintFields) > 0 {
			fingerprintFields = dedupRule.FingerprintFields
		}
		if len(dedupRule.IgnoredLabels) > 0 {
			ignoredLabels = dedupRule.IgnoredLabels
		}
	}

	fingerprint := CalculateFingerprintWithConfig(
		raw.Source, raw.Name, entityURI, string(severity),
		raw.Labels,
		fingerprintFields,
		ignoredLabels,
	)

	return &NormalizedAlert{
		ID:           "alt-" + uuid.New().String(),
		Fingerprint:  fingerprint,
		ProviderID:   raw.ProviderID,
		ProviderName: raw.ProviderName,
		EntityURI:    entityURI,
		EntityType:   entityType,
		Source:       raw.Source,
		Name:         raw.Name,
		Severity:     severity,
		StartedAt:    startedAt,
		LastSeenAt:   startedAt,
		Count:        1,
		FlapCount:    0,
		Labels:       raw.Labels,
		Description:  raw.Description,
	}
}

// inferEntityURI 推导实体类型与标准 URI。
func (n *AlertNormalizer) inferEntityURI(raw RawAlert) (string, string) {
	labels := raw.Labels
	entityName := strings.TrimSpace(raw.EntityName)
	entityType := strings.TrimSpace(raw.EntityType)

	// 1. 如果 labels 中直接显式指定了 uri
	if uri, ok := labels["uri"]; ok && uri != "" {
		return entityTypeFallback(entityType, "Device"), uri
	}

	// 2. 从 labels 提取常用字段
	device := getFirstNonEmpty(labels, "device", "device_name", "hostname", "host", "node", "instance")
	if device == "" && entityName != "" {
		device = entityName
	}
	ifName := getFirstNonEmpty(labels, "interface", "port", "ifname", "if_name")
	vpnID := getFirstNonEmpty(labels, "vpn_id", "vpn", "vrf")
	sliceID := getFirstNonEmpty(labels, "slice_id", "network_slice")

	// 3. 按照优先级推导实体 URI
	if ifName != "" && device != "" {
		// 接口实体: interface:<device>:<ifName>
		return "Interface", fmt.Sprintf("interface:%s:%s", device, ifName)
	}

	if sliceID != "" {
		return "Network_Slice", fmt.Sprintf("network_slice:%s", sliceID)
	}

	if vpnID != "" {
		return "VPN", fmt.Sprintf("vpn:%s", vpnID)
	}

	if device != "" {
		return "Device", fmt.Sprintf("device:%s", device)
	}

	// 兜底 URI
	if entityType != "" && entityName != "" {
		return entityType, fmt.Sprintf("%s:%s", strings.ToLower(entityType), entityName)
	}

	return "Unknown", fmt.Sprintf("unknown:%s:%s", raw.Source, raw.Name)
}

func getFirstNonEmpty(m map[string]string, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func entityTypeFallback(t, defaultType string) string {
	if t != "" {
		return t
	}
	return defaultType
}
