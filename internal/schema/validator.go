package schema

import (
	"errors"
	"fmt"
	"strings"
)

// validateProps 校验 props 是否符合 EntityType 定义。
// 四阶段校验：必填 → 类型 → 枚举 → stableKeys 非空。
// 所有失败项通过 errors.Join 聚合，支持 errors.Is 链式判断。
// 不修改输入 map。
func validateProps(et *EntityType, props map[string]any) error {
	var errs []error

	// 阶段 1: 必填校验
	for name, spec := range et.Spec.Properties {
		if !spec.Required {
			continue
		}
		val, exists := props[name]
		if !exists || isEmpty(val) {
			errs = append(errs, fmt.Errorf("required field %q is missing or empty", name))
		}
	}

	// 阶段 2: 类型校验（仅对 props 中存在的值）
	for name, spec := range et.Spec.Properties {
		val, exists := props[name]
		if !exists {
			continue
		}
		if err := checkType(name, val, spec.Type); err != nil {
			errs = append(errs, err)
		}
	}

	// 阶段 3: 枚举校验（仅对存在的值 + 有枚举约束，支持大小写不敏感与自动标准格式修正）
	for name, spec := range et.Spec.Properties {
		if len(spec.Enum) == 0 {
			continue
		}
		val, exists := props[name]
		if !exists {
			continue
		}
		strVal, ok := val.(string)
		if !ok {
			errs = append(errs, fmt.Errorf("field %q value %v expected string for enum", name, val))
			continue
		}
		matchedEnum, matchFound := findEnumMatch(spec.Enum, strVal)
		if !matchFound {
			errs = append(errs, fmt.Errorf("field %q value %v not in enum %v", name, val, spec.Enum))
		} else {
			// 自动修正大小写，例如将 "UP" 自动归一化为标准的 "Up"
			props[name] = matchedEnum
		}
	}

	// 阶段 4: stableKeys 非空校验
	for _, key := range et.Spec.Identity.StableKeys {
		val, exists := props[key]
		if !exists || isEmpty(val) {
			errs = append(errs, fmt.Errorf("stableKey %q must not be empty", key))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("validation failed for %s: %w", et.Metadata.Name, errors.Join(errs...))
	}
	return nil
}

// applyDefaults 返回一个新 map，将 schema 中定义的默认值填充到缺失的可选字段。
// 原始 props map 不被修改。
func applyDefaults(et *EntityType, props map[string]any) map[string]any {
	result := make(map[string]any, len(props)+len(et.Spec.Properties))
	for k, v := range props {
		result[k] = v
	}
	for name, spec := range et.Spec.Properties {
		if _, exists := result[name]; !exists && spec.Default != nil {
			result[name] = spec.Default
		}
	}
	return result
}

// checkType 校验 val 的 Go 类型是否与 PropertySpec.Type 匹配。
// "int" 类型额外接受 float64（JSON 反序列化兼容）。
// 未知类型（未定义的 PropertySpec.Type）跳过校验，返回 nil。
func checkType(name string, val any, expectedType string) error {
	switch expectedType {
	case "string":
		if _, ok := val.(string); !ok {
			return fmt.Errorf("field %q expected string, got %T", name, val)
		}
	case "int":
		switch val.(type) {
		case int, int8, int16, int32, int64, float64:
			// acceptable
		default:
			return fmt.Errorf("field %q expected int, got %T", name, val)
		}
	case "float":
		switch val.(type) {
		case float32, float64, int, int8, int16, int32, int64:
			// acceptable
		default:
			return fmt.Errorf("field %q expected float, got %T", name, val)
		}
	case "bool":
		if _, ok := val.(bool); !ok {
			return fmt.Errorf("field %q expected bool, got %T", name, val)
		}
	default:
		// 未知类型，跳过校验（向前兼容）
	}
	return nil
}

// isEmpty 判断值是否为空。仅 nil 和空字符串视为空。
// 数字 0、布尔 false 均为合法值，不视为空。
func isEmpty(val any) bool {
	if val == nil {
		return true
	}
	if s, ok := val.(string); ok && s == "" {
		return true
	}
	return false
}

// containsString 判断切片中是否包含指定字符串。
func containsString(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// findEnumMatch 忽略大小写寻找匹配的枚举值，并返回标准的 Schema 字符串。
func findEnumMatch(slice []string, item string) (string, bool) {
	for _, s := range slice {
		if strings.EqualFold(s, item) {
			return s, true
		}
	}
	return "", false
}
