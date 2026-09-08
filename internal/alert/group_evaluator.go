package alert

import (
	"fmt"
	"regexp"
	"strings"
)

// GroupKeyEvaluator 动态 GroupKey 表达式与模板求值引擎
type GroupKeyEvaluator struct{}

var defaultEvaluator = &GroupKeyEvaluator{}

// EvaluateGroupKey 根据规则表达式与归一化告警动态计算唯一聚合收敛键 (GroupKey)
func EvaluateGroupKey(ruleID string, expr string, norm *NormalizedAlert) string {
	return defaultEvaluator.Evaluate(ruleID, expr, norm)
}

// Evaluate 执行动态求值
func (e *GroupKeyEvaluator) Evaluate(ruleID string, expr string, norm *NormalizedAlert) string {
	expr = strings.TrimSpace(expr)
	if norm == nil {
		return ""
	}

	var rawKey string

	// 1. 若包含 Mustache/Jinja 风格模板语法: {{ ... }}
	if strings.Contains(expr, "{{") && strings.Contains(expr, "}}") {
		rawKey = e.evaluateTemplate(expr, norm)
	} else {
		// 2. 声明式字段提取列表 (如 "device", "datacenter, rack", "label:dc, label:rack")
		rawKey = e.evaluateFields(expr, norm)
	}

	if strings.TrimSpace(rawKey) == "" {
		// Fallback: 若无法提取有效维度，使用精准实体 URI 作为唯一收敛键
		rawKey = norm.EntityURI
		if rawKey == "" {
			rawKey = fmt.Sprintf("%s:%s", norm.Source, norm.Name)
		}
	}

	return strings.ToLower(strings.TrimSpace(rawKey))
}

// evaluateFields 解析声明式字段组合
func (e *GroupKeyEvaluator) evaluateFields(expr string, norm *NormalizedAlert) string {
	if expr == "" {
		expr = "exact_entity"
	}

	items := strings.Split(expr, ",")
	var parts []string

	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}

		val := e.extractFieldValue(item, norm)
		if val != "" {
			parts = append(parts, val)
		}
	}

	return strings.Join(parts, ":")
}

// extractFieldValue 提取单个维度的值
func (e *GroupKeyEvaluator) extractFieldValue(field string, norm *NormalizedAlert) string {
	fieldLower := strings.ToLower(field)

	// 内置网络拓扑/实体快捷维度
	switch fieldLower {
	case "device", "topology":
		root := extractDeviceRootURI(norm.EntityURI)
		if root != "" {
			return root
		}
		return norm.EntityURI

	case "exact_entity", "interface", "entity_uri":
		if norm.EntityURI != "" {
			return norm.EntityURI
		}
		return norm.Name

	case "slice":
		if norm.Labels != nil {
			if s, ok := norm.Labels["slice_id"]; ok && strings.TrimSpace(s) != "" {
				return "slice:" + strings.TrimSpace(s)
			}
			if s, ok := norm.Labels["vpn"]; ok && strings.TrimSpace(s) != "" {
				return "vpn:" + strings.TrimSpace(s)
			}
		}
		return norm.EntityURI

	case "name", "alert_name":
		return norm.Name

	case "source":
		return norm.Source

	case "provider_id":
		return norm.ProviderID

	case "severity":
		return string(norm.Severity)
	}

	// 处理动态 Label 标签 (如 "label:datacenter", "tag:rack", "labels.env", "datacenter")
	cleanKey := field
	for _, prefix := range []string{"label:", "Label:", "labels:", "Labels:", "tag:", "Tag:", "labels.", "Labels."} {
		cleanKey = strings.TrimPrefix(cleanKey, prefix)
	}
	cleanKey = strings.TrimSpace(cleanKey)

	if norm.Labels != nil {
		if val, ok := norm.Labels[cleanKey]; ok && strings.TrimSpace(val) != "" {
			return fmt.Sprintf("%s=%s", cleanKey, strings.TrimSpace(val))
		}
	}

	return ""
}

var templateRegex = regexp.MustCompile(`\{\{\s*([^}]+)\s*\}\}`)

// evaluateTemplate 解析类似 {{ labels.dc }}-{{ labels.rack | lower }} 的模板
func (e *GroupKeyEvaluator) evaluateTemplate(tpl string, norm *NormalizedAlert) string {
	result := templateRegex.ReplaceAllStringFunc(tpl, func(match string) string {
		inner := strings.TrimSuffix(strings.TrimPrefix(match, "{{"), "}}")
		inner = strings.TrimSpace(inner)

		// 支持管道操作符，例如 "entity_uri | root_device | lower"
		pipeParts := strings.Split(inner, "|")
		var val string
		for idx, part := range pipeParts {
			part = strings.TrimSpace(part)
			if idx == 0 {
				val = e.resolveTemplateVar(part, norm)
			} else {
				val = e.applyFilter(part, val)
			}
		}
		return val
	})
	return strings.TrimSpace(result)
}

// resolveTemplateVar 解析模板变量名
func (e *GroupKeyEvaluator) resolveTemplateVar(varName string, norm *NormalizedAlert) string {
	v := strings.TrimSpace(varName)
	vLower := strings.ToLower(v)

	switch {
	case vLower == "entity_uri" || vLower == "uri":
		return norm.EntityURI
	case vLower == "name" || vLower == "alert_name":
		return norm.Name
	case vLower == "source":
		return norm.Source
	case vLower == "provider_id":
		return norm.ProviderID
	case vLower == "severity":
		return string(norm.Severity)
	case strings.HasPrefix(vLower, "labels.") || strings.HasPrefix(vLower, "label:"):
		key := strings.TrimPrefix(v, "labels.")
		key = strings.TrimPrefix(key, "Labels.")
		key = strings.TrimPrefix(key, "label:")
		key = strings.TrimPrefix(key, "Label:")
		if norm.Labels != nil {
			return norm.Labels[key]
		}
	default:
		if norm.Labels != nil {
			if val, ok := norm.Labels[v]; ok {
				return val
			}
		}
	}
	return ""
}

// applyFilter 应用管道过滤器
func (e *GroupKeyEvaluator) applyFilter(filterName, val string) string {
	f := strings.ToLower(strings.TrimSpace(filterName))
	switch f {
	case "root_device", "device_root", "device":
		return extractDeviceRootURI(val)
	case "lower":
		return strings.ToLower(val)
	case "upper":
		return strings.ToUpper(val)
	case "trim":
		return strings.TrimSpace(val)
	default:
		return val
	}
}
