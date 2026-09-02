package alert

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// CalculateFingerprintWithConfig 严格根据白名单 fields 维度计算确定性 SHA256 指纹。
// 支持核心字段 (source, name, entity_uri, severity) 及任意自定义 Label 键 (如 component, device, region 等)。
func CalculateFingerprintWithConfig(
	source, name, entityURI, severity string,
	labels map[string]string,
	fields []string,
	_ []string,
) string {
	if len(fields) == 0 {
		fields = []string{"source", "name", "entity_uri"}
	}

	// 统一字段取值器：优先匹配核心结构体属性，其次匹配自定义扩展 Label
	getVal := func(key string) string {
		switch key {
		case "source":
			return source
		case "name":
			return name
		case "entity_uri", "uri":
			return entityURI
		case "severity", "level":
			return severity
		default:
			if labels != nil {
				if val, ok := labels[key]; ok {
					return val
				}
			}
			return ""
		}
	}

	h := sha256.New()
	for _, field := range fields {
		k := strings.ToLower(strings.TrimSpace(field))
		val := strings.ToLower(strings.TrimSpace(getVal(k)))
		h.Write([]byte(k + "=" + val + "|"))
	}

	return hex.EncodeToString(h.Sum(nil))
}

// CalculateFingerprint 默认规则指纹计算。
func CalculateFingerprint(source, name, entityURI string, labels map[string]string) string {
	return CalculateFingerprintWithConfig(
		source, name, entityURI, "",
		labels,
		[]string{"source", "name", "entity_uri"},
		[]string{"timestamp", "time", "count", "description", "value"},
	)
}
