package configschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

// ReloadMode 指定有效配置变化的应用方式。
type ReloadMode string

const (
	// ReloadNone 表示有效值保持不变。
	ReloadNone ReloadMode = "none"
	// ReloadHot 表示全部变化均声明为热更新。
	ReloadHot ReloadMode = "hot"
	// ReloadRestart 表示至少一项变化需要重启。
	ReloadRestart ReloadMode = "restart"
)

// HasHot 报告声明是否包含需要配置变更回调的字段。
func (s *Schema) HasHot() bool {
	var visit func([]*Field) bool
	visit = func(fields []*Field) bool {
		for _, f := range fields {
			if f.declaration.Reload == ReloadHot || visit(f.items) {
				return true
			}
			for _, t := range f.templates {
				if visit(t.items) {
					return true
				}
			}
		}
		return false
	}
	return visit(s.fields)
}

// Changes 比较已准备且已解析秘密的有效配置，返回应用方式和排序后的字段路径。
// 对象忽略键顺序，数字按数值比较，集合保留顺序；未知字段变化要求重启。
func (s *Schema) Changes(old, next []byte) (ReloadMode, []string, error) {
	// 1. 解码两份配置并保留数字精度，供等价比较。
	decode := func(raw []byte) (map[string]any, error) {
		var object map[string]any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if err := d.Decode(&object); err != nil {
			return nil, err
		}
		if object == nil {
			return nil, fmt.Errorf("config must be a JSON object")
		}
		return object, nil
	}

	before, err := decode(old)
	if err != nil {
		return ReloadNone, nil, err
	}
	after, err := decode(next)
	if err != nil {
		return ReloadNone, nil, err
	}

	// 2. 按 Schema 遍历变化字段，递归展开对象和同一模板，取影响最强的重载模式。
	mode, paths := ReloadNone, []string{}
	var visit func([]*Field, map[string]any, map[string]any, string)
	visit = func(fields []*Field, a, b map[string]any, parent string) {
		keys := map[string]bool{}
		for k := range a {
			keys[k] = true
		}
		for k := range b {
			keys[k] = true
		}

		for key := range keys {
			x, oldOK := a[key]
			y, newOK := b[key]
			if oldOK == newOK && EqualValues(x, y) {
				continue
			}

			path, f := joinPath(parent, key), findField(fields, key)
			if f != nil && oldOK && newOK {
				left, lok := x.(map[string]any)
				right, rok := y.(map[string]any)
				if f.declaration.Type == TypeObject && lok && rok {
					visit(f.items, left, right, path)
					continue
				}
				if f.declaration.Type == TypeTemplate && lok && rok && len(left) == 1 && len(right) == 1 {
					matched := false
					for _, t := range f.templates {
						lv, la := left[t.name].(map[string]any)
						rv, ra := right[t.name].(map[string]any)
						if la && ra {
							visit(t.items, lv, rv, joinPath(path, t.name))
							matched = true
							break
						}
					}
					if matched {
						continue
					}
				}
			}

			paths = append(paths, path)
			if f == nil || f.declaration.Reload != ReloadHot {
				mode = ReloadRestart
			} else if mode == ReloadNone {
				mode = ReloadHot
			}
		}
	}
	visit(s.fields, before, after, "")

	// 3. 排序变化路径后返回，消除 map 遍历顺序对结果的影响。
	slices.Sort(paths)
	return mode, paths, nil
}

// EqualValues 比较从 JSON 读出的两个配置值。
// 请用 [json.Decoder.UseNumber] 解码 a 和 b。否则大整数可能在比较前被舍入。
// 数字按实际值比较，所以 1 和 1.0 相等。
// 数组按顺序比较。对象里的键顺序不影响结果。
// 一个键不存在，不等于这个键的值为 null。
func EqualValues(a, b any) bool {
	if x, ok := a.(json.Number); ok {
		y, ok := b.(json.Number)
		return ok && compareNumbers(x, y) == 0
	}

	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}

		for k, v := range x {
			other, found := y[k]
			if !found || !EqualValues(v, other) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}

		for i, v := range x {
			if !EqualValues(v, y[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a, b)
	}
}
