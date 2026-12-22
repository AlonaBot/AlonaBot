package messagecodec

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// descriptionTag is the field description tag that google/jsonschema-go reads when inferring schemas.
const descriptionTag = "jsonschema"

// jsonField records a candidate field's original path, tag precedence and ambiguity count.
type jsonField struct {
	field  reflect.StructField
	tagged bool
	count  int
}

// jsonFields selects a struct's JSON fields using encoding/json's depth and explicit tag precedence.
// Pass a struct type. Fields promoted through an anonymous pointer are optional, and ambiguous candidates are omitted.
func jsonFields(t reflect.Type) []reflect.StructField {
	// 1. Collect field candidates. An explicit JSON name keeps an embedded field as its own property.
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
			if description, ok := current.Field(i).Tag.Lookup(descriptionTag); ok {
				field.Tag += reflect.StructTag(" " + descriptionTag + ":" + strconv.Quote(description))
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

	// 2. Drop ambiguous candidates and restore declaration order for schema inference.
	var fields []reflect.StructField
	for _, candidate := range selected {
		if candidate.count == 1 {
			fields = append(fields, candidate.field)
		}
	}
	slices.SortFunc(fields, func(a, b reflect.StructField) int { return slices.Compare(a.Index, b.Index) })
	return fields
}

// validJSONName checks the characters allowed by encoding/json. An invalid or empty name falls back to default naming or promotion.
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
