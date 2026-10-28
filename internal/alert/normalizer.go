package alert

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"gitlab.com/pml/network-digital-twin/internal/schema"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

// AlertKeyMapper 将告警标签中的"友好标识"（如 hostname）映射为图中 stableKey 使用的值（如 serial_number）。
// 若无需转换（如告警中直接携带 serial_number），可不注册对应 entityType 的 mapper，直接使用原始值。
//
// 函数签名：entityType → labels → stableKey → 返回实际值；找不到则返回空字符串（回退到原始 labels 值）。
type AlertKeyMapper func(entityType, stableKey string, labels map[string]string) string

// AlertNormalizer 负责将多源异构 RawAlert 转换为带有统一 EntityURI 的 NormalizedAlert。
// 通过注入 SchemaRegistry，URI 生成格式与图数据库严格一致（基于 uriTemplate）。
type AlertNormalizer struct {
	registry  schema.SchemaRegistry // 可选；nil 时回退到硬编码默认模板
	keyMapper AlertKeyMapper        // 可选；将 hostname 等友好标识映射为 stableKey 值
}

// NewAlertNormalizer 创建 AlertNormalizer 实例（无 Schema 集成，URI 使用旧格式兜底）。
// 向后兼容保留；新代码请优先使用 NewAlertNormalizerWithSchema。
func NewAlertNormalizer() *AlertNormalizer {
	return &AlertNormalizer{}
}

// NewAlertNormalizerWithSchema 创建注入了 SchemaRegistry 的 AlertNormalizer。
// URI 格式将严格跟随 ontology/*.yaml 中的 uriTemplate，确保与图中节点 URI 一致。
//
// keyMapper 可传 nil（此时直接使用告警 labels 中提取到的原始值作为 stableKey 的值）。
// 若告警携带的是 hostname 而图中用 serial_number 作 stableKey，需注册 keyMapper 做转换。
func NewAlertNormalizerWithSchema(registry schema.SchemaRegistry, keyMapper AlertKeyMapper) *AlertNormalizer {
	return &AlertNormalizer{
		registry:  registry,
		keyMapper: keyMapper,
	}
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
// 优先使用 SchemaRegistry 中的 uriTemplate 生成与图数据库一致的 URI；
// SchemaRegistry 未注入或对应类型未找到时，回退到硬编码格式（向后兼容）。
func (n *AlertNormalizer) inferEntityURI(raw RawAlert) (string, string) {
	labels := raw.Labels
	entityName := strings.TrimSpace(raw.EntityName)
	entityType := strings.TrimSpace(raw.EntityType)

	// 1. 如果 labels 中直接显式指定了 uri，直接使用（最高优先级）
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

	// 3. 按照优先级推导，优先使用 SchemaRegistry 生成标准 URI
	if ifName != "" && device != "" {
		if uri, ok := n.buildURIFromSchema("Interface", map[string]string{
			"device_serial": device,
			"if_name":       ifName,
		}); ok {
			return "Interface", uri
		}
		// 回退：保持旧格式（向后兼容）
		return "Interface", fmt.Sprintf("interface:%s:%s", device, ifName)
	}

	if sliceID != "" {
		if uri, ok := n.buildURIFromSchema("Network_Slice", map[string]string{
			"slice_id": sliceID,
		}); ok {
			return "Network_Slice", uri
		}
		return "Network_Slice", fmt.Sprintf("slice:%s", sliceID)
	}

	if vpnID != "" {
		if uri, ok := n.buildURIFromSchema("VPN", map[string]string{
			"vpn_id": vpnID,
		}); ok {
			return "VPN", uri
		}
		return "VPN", fmt.Sprintf("vpn:%s", vpnID)
	}

	if device != "" {
		if uri, ok := n.buildURIFromSchema("Device", map[string]string{
			"serial_number": device,
		}); ok {
			return "Device", uri
		}
		return "Device", fmt.Sprintf("device:%s", device)
	}

	// 4. 兜底 URI
	if entityType != "" && entityName != "" {
		if uri, ok := n.buildURIFromSchema(entityType, map[string]string{
			strings.ToLower(entityType): entityName,
		}); ok {
			return entityType, uri
		}
		return entityType, fmt.Sprintf("%s:%s", strings.ToLower(entityType), entityName)
	}

	return "Unknown", fmt.Sprintf("unknown:%s:%s", raw.Source, raw.Name)
}

// buildURIFromSchema 尝试通过 SchemaRegistry 生成符合 uriTemplate 的 URI。
//
// candidateProps 是告警侧提取的字段值（key = stableKey 名, value = 原始值）。
// 若注入了 keyMapper，会先对每个 stableKey 调用 mapper 转换（如 hostname → serial_number），
// 转换失败则使用 candidateProps 中的原始值。
//
// 返回 (uri, true) 表示生成成功；(_, false) 表示 Schema 未找到或 stableKey 缺失，应回退。
func (n *AlertNormalizer) buildURIFromSchema(entityType string, candidateProps map[string]string) (string, bool) {
	if n.registry == nil {
		return "", false
	}

	et, err := n.registry.GetEntityType(entityType)
	if err != nil {
		return "", false
	}
	if et.Spec.URITemplate == "" || len(et.Spec.Identity.StableKeys) == 0 {
		return "", false
	}

	// 构建 props map，优先使用 keyMapper 的转换结果
	props := make(map[string]any, len(et.Spec.Identity.StableKeys))
	for _, key := range et.Spec.Identity.StableKeys {
		var val string

		// 先尝试 keyMapper 转换（如 hostname → serial_number）
		if n.keyMapper != nil {
			// 将 candidateProps 转为 map[string]string 传给 mapper
			labelsCopy := make(map[string]string, len(candidateProps))
			for k, v := range candidateProps {
				labelsCopy[k] = v
			}
			val = n.keyMapper(entityType, key, labelsCopy)
		}

		// mapper 未返回有效值则使用 candidateProps 中同名或任意值
		if val == "" {
			if v, ok := candidateProps[key]; ok {
				val = v
			}
		}
		if val == "" {
			// stableKey 无法满足，回退
			return "", false
		}
		props[key] = val
	}

	uri, err := utils.GenerateURI(et.Spec.URITemplate, et.Spec.Identity.StableKeys, props)
	if err != nil {
		return "", false
	}
	return uri, true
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
