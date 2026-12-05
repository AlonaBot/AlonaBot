package messagecodec

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// jsonField 保留 JSON 字段的原始路径、标签优先级和同级候选数。
type jsonField struct {
	field  reflect.StructField
	tagged bool
	count  int
}

// jsonFields 按 encoding/json 的浅层与显式标签优先规则选择结构体字段，并规范 JSON 标签。
// t 须为结构体；nil 匿名指针可能省略的提升字段标为可选，同级歧义字段省略。
func jsonFields(t reflect.Type) []reflect.StructField {
	// 1. 收集提升字段；显式 JSON 名将嵌入字段保留为独立属性。
	selected := make(map[string]jsonField)
	active := make(map[reflect.Type]bool)
	var collect func(reflect.Type, []int, bool)
	collect = func(current reflect.Type, path []int, optional bool) {
		if active[current] {
			return
		}
		active[current] = true
		defer delete(active, current)

		for i := range current.NumField() {
			field := current.Field(i)
			embedded := field.Type
			if embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if !field.IsExported() && (!field.Anonymous || embedded.Kind() != reflect.Struct) {
				continue
			}
			tag := field.Tag.Get("json")
			if tag == "-" {
				continue
			}

			name, options, _ := strings.Cut(tag, ",")
			if !validJSONName(name) {
				name = ""
			}
			field.Index = append(slices.Clone(path), i)
			if field.Anonymous && name == "" && embedded.Kind() == reflect.Struct {
				collect(embedded, field.Index, optional || field.Type.Kind() == reflect.Pointer)
				continue
			}

			tagged := name != ""
			if name == "" {
				name = field.Name
			}
			if optional {
				options += ",omitempty"
			}
			field.Tag = reflect.StructTag("json:" + strconv.Quote(name+","+options))
			if description, ok := current.Field(i).Tag.Lookup("jsonschema"); ok {
				field.Tag += reflect.StructTag(" jsonschema:" + strconv.Quote(description))
			}

			previous, exists := selected[name]
			switch {
			case !exists || len(field.Index) < len(previous.field.Index) ||
				len(field.Index) == len(previous.field.Index) && tagged && !previous.tagged:
				selected[name] = jsonField{field: field, tagged: tagged, count: 1}
			case len(field.Index) == len(previous.field.Index) && tagged == previous.tagged:
				previous.count++
				selected[name] = previous
			}
		}
	}
	collect(t, nil, false)

	// 2. 排除同级歧义，再恢复字段声明顺序。
	var fields []reflect.StructField
	for _, candidate := range selected {
		if candidate.count == 1 {
			fields = append(fields, candidate.field)
		}
	}
	slices.SortFunc(fields, func(a, b reflect.StructField) int { return slices.Compare(a.Index, b.Index) })
	return fields
}

// validJSONName 使用 encoding/json 允许的标签字符集，空名交由字段名或匿名提升规则处理。
func validJSONName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c) && !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			return false
		}
	}
	return true
}
