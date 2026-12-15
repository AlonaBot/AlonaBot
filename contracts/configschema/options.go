package configschema

import (
	"reflect"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// BuiltinOptionSources 登记内置选项来源与各来源允许的 filter 键。
var BuiltinOptionSources = map[string][]string{
	"core.adapter_instances": {"adapter_id"},
	"core.chats":             {"chat_type", "adapter_id"},
}

// OptionsFrom 保存配置字段声明的来源名与固定筛选条件。
type OptionsFrom struct {
	Source string
	Filter map[string]string
}

// OptionsFrom 按点分隔的字段路径读取选项来源；list 省略下标，模板包含模板键。
func (s *Schema) OptionsFrom(fieldPath string) (OptionsFrom, bool) {
	parts := strings.Split(fieldPath, ".")
	fields := s.fields
	for i := 0; i < len(parts); i++ {
		f := findField(fields, parts[i])
		if f == nil {
			return OptionsFrom{}, false
		}

		if i == len(parts)-1 {
			from := f.declaration.OptionsFrom
			if from == nil {
				return OptionsFrom{}, false
			}
			result := OptionsFrom{Source: from.Source}
			if filter := from.Filter; filter != nil {
				result.Filter = make(map[string]string, len(filter))
				for _, p := range filter {
					result.Filter[p.name] = p.value.(string)
				}
			}
			return result, true
		}

		fields = f.items
		if f.declaration.Type == TypeTemplate || f.declaration.Type == TypeTemplateList {
			i++
			fields = nil
			for _, template := range f.templates {
				if template.name == parts[i] {
					fields = template.items
					break
				}
			}
		}
	}
	return OptionsFrom{}, false
}

type optionsFromDeclaration struct {
	Source string        `json:"source"`
	Filter orderedObject `json:"filter"`
}

// checkOptionsFrom 解码选项来源，先报告来源错误，再按声明顺序检查筛选条件和未知属性。
func checkOptionsFrom(attributes orderedObject, path string, problems *[]Problem) *optionsFromDeclaration {
	// 1. filter 可以写在 source 之前，先解码所有已知属性。
	from := &optionsFromDeclaration{}
	target := reflect.ValueOf(from).Elem()
	for _, p := range attributes {
		if rule, known := optionsFromRules[p.name]; known {
			rule.decode(target, p.value)
		}
	}

	// 2. 来源决定允许的筛选键；类型错误的属性保留零值。
	source := from.Source
	keys, builtin := BuiltinOptionSources[source]
	validSource := builtin
	if componentID, name, service := strings.Cut(source, "/"); service && validate.IsServiceName(name) {
		_, err := validate.PluginID(componentID)
		validSource = componentID == "@agent" || err == nil
	}
	if !validSource {
		*problems = append(*problems, Problem{joinPath(path, "source"), "expected a known Core source or component_id/service_name"})
	}

	for _, p := range attributes {
		switch p.name {
		case "source":
		case "filter":
			if from.Filter == nil {
				*problems = append(*problems, Problem{joinPath(path, "filter"), "expected a filter object"})
				continue
			}
			for _, entry := range from.Filter {
				filterPath := joinPath(joinPath(path, "filter"), entry.name)
				if _, ok := entry.value.(string); !ok {
					*problems = append(*problems, Problem{filterPath, "expected a string filter value"})
				}
				if builtin && !slices.Contains(keys, entry.name) {
					*problems = append(*problems, Problem{filterPath, "unknown filter key for builtin source"})
				}
			}
		default:
			*problems = append(*problems, Problem{joinPath(path, p.name), "unknown options_from attribute"})
		}
	}
	return from
}
