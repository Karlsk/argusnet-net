package graph

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// validatePropBatch 在写入 PG 或发布内存图之前拒绝无法安全隔离的属性。
func validatePropBatch(nodes []assembler.Node, rels []assembler.Relation) error {
	for _, n := range nodes {
		if err := validateProps(n.Props); err != nil {
			return fmt.Errorf("node %q: %w", n.URI, err)
		}
	}
	for _, r := range rels {
		if err := validateProps(r.Props); err != nil {
			return fmt.Errorf("relation %q: %w", r.Type, err)
		}
	}
	return nil
}

func validateProps(props map[string]any) error {
	for k, v := range props {
		if k == "_db" {
			continue
		}
		switch v.(type) {
		case nil, string, bool, int, int64, float64, []string, map[string]string:
			continue
		}
		if err := validateContainer(reflect.ValueOf(v), make(map[propRef]bool)); err != nil {
			return fmt.Errorf("property %q: %w", k, err)
		}
	}
	return nil
}

// 同一引用在遍历中再次出现为环，遍历完成后再次出现为合法共享子树。
func validateContainer(v reflect.Value, visited map[propRef]bool) error {
	switch v.Kind() {
	case reflect.Interface:
		return validateContainer(v.Elem(), visited)
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if v.IsNil() {
			return nil
		}
		key := containerRef(v)
		if complete, ok := visited[key]; ok {
			if !complete {
				return fmt.Errorf("cyclic graph property of type %s", v.Type())
			}
			return nil
		}
		visited[key] = false
		if err := validateContents(v, visited); err != nil {
			return err
		}
		visited[key] = true
	case reflect.Struct, reflect.Array:
		return validateContents(v, visited)
	case reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return fmt.Errorf("unsupported graph property type %s", v.Type())
	}
	return nil
}

func validateContents(v reflect.Value, visited map[propRef]bool) error {
	switch v.Kind() {
	case reflect.Pointer:
		return validateContainer(v.Elem(), visited)
	case reflect.Map:
		k := v.Type().Key().Kind()
		if k != reflect.String && (k < reflect.Int || k > reflect.Uintptr) {
			return fmt.Errorf("unsupported graph property map key %s", v.Type().Key())
		}
		it := v.MapRange()
		for it.Next() {
			if err := validateContainer(it.Value(), visited); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		if scalarElements(v) {
			return nil
		}
		for i := range v.Len() {
			if err := validateContainer(v.Index(i), visited); err != nil {
				return err
			}
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			return nil
		}
		for i := range v.NumField() {
			if !v.Field(i).CanInterface() {
				return fmt.Errorf("opaque graph property type %s", v.Type())
			}
			if err := validateContainer(v.Field(i), visited); err != nil {
				return err
			}
		}
	}
	return nil
}

func scalarElements(v reflect.Value) bool {
	elem := v.Type().Elem().Kind()
	return elem == reflect.String || (elem >= reflect.Bool && elem <= reflect.Complex128)
}

func containerRef(v reflect.Value) propRef {
	key := propRef{typ: v.Type(), ptr: v.Pointer()}
	if v.Kind() == reflect.Slice {
		key.len = v.Len()
	}
	return key
}

// cloneProps 仅剔除图驱动的顶层 _db；嵌套同名字段属于业务数据。
func cloneProps(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		if k != "_db" {
			dst[k] = clonePropValue(v)
		}
	}
	return dst
}

func cloneOptionalProps(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	return cloneProps(src)
}

// clonePropValue 保留数值精度及具体容器类型，不经 JSON 往返转换。
func clonePropValue(value any) any {
	switch value.(type) {
	case nil, string, bool, int, int64, float64:
		return value
	default:
		return copyProp(value, make(map[propRef]reflect.Value))
	}
}

// 常见 JSON 容器直接遍历；其他具体类型由 cloneContainer 保留原类型。
func copyProp(value any, seen map[propRef]reflect.Value) any {
	switch v := value.(type) {
	case nil, string, bool, int, int64, float64:
		return value
	case []string:
		return slices.Clone(v)
	case map[string]string:
		return maps.Clone(v)
	case map[string]any:
		if v == nil {
			return v
		}
		key := propRef{typ: reflect.TypeOf(v), ptr: reflect.ValueOf(v).Pointer()}
		if dst, ok := seen[key]; ok {
			return dst.Interface()
		}
		dst := make(map[string]any, len(v))
		seen[key] = reflect.ValueOf(dst)
		for k, item := range v {
			dst[k] = copyProp(item, seen)
		}
		return dst
	case []any:
		if v == nil {
			return v
		}
		key := propRef{typ: reflect.TypeOf(v), ptr: reflect.ValueOf(v).Pointer(), len: len(v)}
		if dst, ok := seen[key]; ok {
			return dst.Interface()
		}
		dst := make([]any, len(v))
		seen[key] = reflect.ValueOf(dst)
		for i, item := range v {
			dst[i] = copyProp(item, seen)
		}
		return dst
	default:
		return cloneContainer(reflect.ValueOf(value), seen).Interface()
	}
}

// 记录已分配的副本，避免在 PG 序列化拒绝循环数据之前无限递归。
// 同一起点的切片可以有不同长度，不能只用地址标识。
type propRef struct {
	typ reflect.Type
	ptr uintptr
	len int
}

func cloneContainer(v reflect.Value, seen map[propRef]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			return cloneContainer(v.Elem(), seen)
		}
	case reflect.Map, reflect.Slice, reflect.Pointer:
		if v.IsNil() {
			return v
		}
		key := containerRef(v)
		if dst, ok := seen[key]; ok {
			return dst
		}
		return cloneReference(v, key, seen)
	case reflect.Array:
		dst := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			dst.Index(i).Set(cloneContainer(v.Index(i), seen))
		}
		return dst
	case reflect.Struct:
		// 非导出字段按值保留（如 time.Time），只遍历公开属性。
		dst := reflect.New(v.Type()).Elem()
		dst.Set(v)
		for i := range v.NumField() {
			if dst.Field(i).CanSet() {
				dst.Field(i).Set(cloneContainer(v.Field(i), seen))
			}
		}
		return dst
	}
	return v
}

func cloneReference(v reflect.Value, key propRef, seen map[propRef]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Map:
		dst := reflect.MakeMapWithSize(v.Type(), v.Len())
		seen[key] = dst
		it := v.MapRange()
		for it.Next() {
			dst.SetMapIndex(it.Key(), cloneContainer(it.Value(), seen))
		}
		return dst
	case reflect.Slice:
		dst := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		seen[key] = dst
		if scalarElements(v) {
			reflect.Copy(dst, v)
			return dst
		}
		for i := range v.Len() {
			dst.Index(i).Set(cloneContainer(v.Index(i), seen))
		}
		return dst
	default: // 指针，包括自定义指针类型。
		dst := reflect.New(v.Type().Elem()).Convert(v.Type())
		seen[key] = dst
		dst.Elem().Set(cloneContainer(v.Elem(), seen))
		return dst
	}
}
