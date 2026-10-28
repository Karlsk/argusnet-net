package alert

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// kvRegex 匹配 msg 中括号内的键值对，如 LocalAddress=192.168.169.1
var kvRegex = regexp.MustCompile(`([a-zA-Z0-9_]+)=([^,\]]+)`)

// ParseKafkaAlertMessage 解析来自 Kafka 的原始告警 JSON 消息。
// 支持自适应识别两种格式：
// 1. 第三方 SNMP/网管/设备告警 JSON (包含 category, msg, level, source, component, serialNo, originTime 等)
// 2. 平台标准 RawAlert JSON
// 同时兼容单条 JSON 对象与 JSON 数组。
func ParseKafkaAlertMessage(payload []byte) ([]RawAlert, error) {
	if len(payload) == 0 {
		return nil, nil
	}

	trimmed := strings.TrimSpace(string(payload))
	if trimmed == "" {
		return nil, nil
	}

	var results []RawAlert

	if strings.HasPrefix(trimmed, "[") {
		// 数组格式
		var rawArray []map[string]any
		if err := json.Unmarshal(payload, &rawArray); err != nil {
			return nil, fmt.Errorf("unmarshal alert array: %w", err)
		}
		for _, item := range rawArray {
			alert, err := convertMapToRawAlert(item)
			if err == nil && alert.Name != "" {
				results = append(results, alert)
			}
		}
	} else {
		// 单条对象格式
		var rawMap map[string]any
		if err := json.Unmarshal(payload, &rawMap); err != nil {
			return nil, fmt.Errorf("unmarshal alert object: %w", err)
		}
		alert, err := convertMapToRawAlert(rawMap)
		if err != nil {
			return nil, err
		}
		if alert.Name != "" {
			results = append(results, alert)
		}
	}

	return results, nil
}

// convertMapToRawAlert 将通用 map 映射为标准的 RawAlert。
func convertMapToRawAlert(m map[string]any) (RawAlert, error) {
	var alert RawAlert
	alert.Labels = make(map[string]string)

	// 1. 告警名称 (Name)
	if cat, ok := m["category"].(string); ok && strings.TrimSpace(cat) != "" {
		alert.Name = strings.TrimSpace(cat)
	} else if name, ok := m["name"].(string); ok && strings.TrimSpace(name) != "" {
		alert.Name = strings.TrimSpace(name)
	} else if msg, ok := m["msg"].(string); ok && strings.TrimSpace(msg) != "" {
		alert.Name = strings.TrimSpace(msg)
	}

	// 2. 严重级别 (Severity)
	levelStr := ""
	if lvl, ok := m["level"].(string); ok {
		levelStr = lvl
	} else if sev, ok := m["severity"].(string); ok {
		levelStr = sev
	}
	alert.Severity = mapSeverity(levelStr)

	// 3. 关联实体识别 (EntityName / Device)
	if entity, ok := m["entity_name"].(string); ok && strings.TrimSpace(entity) != "" {
		alert.EntityName = strings.TrimSpace(entity)
		alert.Labels["device"] = alert.EntityName
	} else if dev, ok := m["device"].(string); ok && strings.TrimSpace(dev) != "" {
		alert.EntityName = strings.TrimSpace(dev)
		alert.Labels["device"] = alert.EntityName
	} else if host, ok := m["host"].(string); ok && strings.TrimSpace(host) != "" {
		alert.EntityName = strings.TrimSpace(host)
		alert.Labels["device"] = alert.EntityName
	} else if src, ok := m["source"].(string); ok && strings.TrimSpace(src) != "" {
		// 第三方告警格式中，source 字段为产生告警的源设备名称 (如 "NJ-SCT-R01")
		alert.EntityName = strings.TrimSpace(src)
		alert.Labels["device"] = alert.EntityName
	}
	if comp, ok := m["component"].(string); ok && strings.TrimSpace(comp) != "" {
		alert.Labels["component"] = strings.TrimSpace(comp)
		if alert.EntityName == "" {
			alert.EntityName = strings.TrimSpace(comp)
		}
	}

	// 3.1 接口识别 (Interface / Port)
	if iface, ok := m["interface"].(string); ok && strings.TrimSpace(iface) != "" {
		alert.Labels["interface"] = strings.TrimSpace(iface)
	} else if port, ok := m["port"].(string); ok && strings.TrimSpace(port) != "" {
		alert.Labels["interface"] = strings.TrimSpace(port)
	} else if ifname, ok := m["if_name"].(string); ok && strings.TrimSpace(ifname) != "" {
		alert.Labels["interface"] = strings.TrimSpace(ifname)
	} else if mod, ok := m["module"].(string); ok && (strings.EqualFold(mod, "interface") || strings.EqualFold(mod, "port")) {
		if comp, ok := m["component"].(string); ok && strings.TrimSpace(comp) != "" {
			alert.Labels["interface"] = strings.TrimSpace(comp)
		}
	}

	// 4. 数据源接入通道/协议类型 (Source)
	if ds, ok := m["data_source"].(string); ok && strings.TrimSpace(ds) != "" {
		alert.Source = strings.TrimSpace(ds)
	} else if collector, ok := m["collector"].(string); ok && strings.TrimSpace(collector) != "" {
		alert.Source = strings.TrimSpace(collector)
	} else if entity, ok := m["entity_name"].(string); ok && strings.TrimSpace(entity) != "" {
		// 标准格式下：当存在明确的 entity_name 时，source 字段代表数据源技术类型 (如 prometheus / syslog)
		if src, ok := m["source"].(string); ok && strings.TrimSpace(src) != "" {
			alert.Source = strings.TrimSpace(src)
		} else {
			alert.Source = "kafka"
		}
	} else {
		alert.Source = "kafka"
	}
	if serialNo, ok := m["serialNo"].(string); ok && strings.TrimSpace(serialNo) != "" {
		alert.Labels["serial_number"] = strings.TrimSpace(serialNo)
	}
	if subID, ok := m["subId"].(string); ok && strings.TrimSpace(subID) != "" {
		alert.Labels["sub_id"] = strings.TrimSpace(subID)
	}
	if tenant, ok := m["tenant"].(string); ok && strings.TrimSpace(tenant) != "" {
		alert.Labels["tenant"] = strings.TrimSpace(tenant)
	}
	if traceID, ok := m["traceId"].(string); ok && strings.TrimSpace(traceID) != "" {
		alert.Labels["trace_id"] = strings.TrimSpace(traceID)
	}

	// 5. 告警描述与消息中键值对提取 (msg 属性提取)
	if msg, ok := m["msg"].(string); ok {
		alert.Description = msg
		// 提取如 [LocalAddress=192.168.169.1,LocalPort=179,RemoteAddress=192.168.169.2,TcpProtocol=BGP]
		matches := kvRegex.FindAllStringSubmatch(msg, -1)
		for _, match := range matches {
			if len(match) == 3 {
				k := strings.ToLower(strings.TrimSpace(match[1]))
				v := strings.TrimSpace(match[2])
				alert.Labels[k] = v
			}
		}
	}

	// 如果原始 map 中已有 labels 字典，则进行合并
	if customLabels, ok := m["labels"].(map[string]any); ok {
		for k, v := range customLabels {
			alert.Labels[k] = fmt.Sprintf("%v", v)
		}
	}

	// 5.5 数据源识别 (ProviderID / ProviderName)
	if pid, ok := m["provider_id"].(string); ok && strings.TrimSpace(pid) != "" {
		alert.ProviderID = strings.TrimSpace(pid)
	}
	if pName, ok := m["provider_name"].(string); ok && strings.TrimSpace(pName) != "" {
		alert.ProviderName = strings.TrimSpace(pName)
	}

	// 6. 发生时间 (StartedAt): 统一采用系统实时摄入时间，确保滑动窗口与去重基准绝对精准
	alert.StartedAt = time.Now()

	// 将上游原始发生时间保存在 Labels 中用于排查追溯
	timeFields := []string{"originTime", "time", "started_at", "timestamp"}
	for _, field := range timeFields {
		if val, ok := m[field].(string); ok && strings.TrimSpace(val) != "" {
			alert.Labels["origin_time"] = strings.TrimSpace(val)
			break
		}
	}

	return alert, nil
}

// mapSeverity 将任意大小写的严重级别映射为标准 Severity。
func mapSeverity(lvl string) Severity {
	s := strings.ToUpper(strings.TrimSpace(lvl))
	switch s {
	case "CRITICAL", "FATAL", "EMERGENCY":
		return SeverityCritical
	case "MAJOR", "ERROR":
		return SeverityMajor
	case "MINOR":
		return SeverityMinor
	case "WARNING", "WARN":
		return SeverityWarning
	case "INFO", "INFORMATIONAL", "NOTICE":
		return SeverityInfo
	default:
		return SeverityWarning
	}
}

// parseTimeFlexible 支持多种时间格式解析。
func parseTimeFlexible(val string) (time.Time, error) {
	val = strings.TrimSpace(val)
	formats := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05.999999999",
		"2006/01/02 15:04:05",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, val); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized time format: %s", val)
}
