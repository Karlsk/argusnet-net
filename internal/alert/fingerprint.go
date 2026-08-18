package alert

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// CalculateFingerprintWithConfig 根据自定义配置规则计算确定性 SHA256 指纹。
func CalculateFingerprintWithConfig(
	source, name, entityURI, severity string,
	labels map[string]string,
	fields []string,
	ignoredLabels []string,
) string {
	if len(fields) == 0 {
		fields = []string{"source", "name", "entity_uri"}
	}

	// 构建忽略标签 set
	ignoredSet := make(map[string]bool)
	for _, ign := range ignoredLabels {
		ignoredSet[strings.ToLower(strings.TrimSpace(ign))] = true
	}
	// 默认排除高频易变字段
	ignoredSet["timestamp"] = true
	ignoredSet["time"] = true
	ignoredSet["count"] = true

	h := sha256.New()

	// 1. 写入指定的核心基础字段
	for _, field := range fields {
		switch strings.ToLower(strings.TrimSpace(field)) {
		case "source":
			h.Write([]byte("source=" + strings.ToLower(source) + "|"))
		case "name":
			h.Write([]byte("name=" + strings.ToLower(name) + "|"))
		case "entity_uri":
			h.Write([]byte("uri=" + entityURI + "|"))
		case "severity":
			h.Write([]byte("severity=" + strings.ToLower(severity) + "|"))
		}
	}

	// 2. 写入过滤后的标签键值对
	if len(labels) > 0 {
		keys := make([]string, 0, len(labels))
		for k := range labels {
			lowerK := strings.ToLower(strings.TrimSpace(k))
			if ignoredSet[lowerK] {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			h.Write([]byte(fmt.Sprintf("|%s=%s", k, labels[k])))
		}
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
