package configschema

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// checkProfileFields 递归检查可覆盖字段的声明，累计冲突和不支持的路径。
func checkProfileFields(fields []*Field, path string, allowed, ancestor bool, problems *[]Problem) {
	for _, f := range fields {
		fieldPath := joinPath(path, f.name)
		declared := f.attributes.has("profile")
		if declared {
			secret, _ := f.attributes.get("secret").(bool)
			if !allowed || secret {
				*problems = append(*problems, Problem{joinPath(fieldPath, "profile"), "profile is only allowed on non-secret top-level fields and object children"})
			}
			if ancestor {
				*problems = append(*problems, Problem{joinPath(fieldPath, "profile"), "profile must not occur on both an ancestor and its descendant"})
			}
		}
		checkProfileFields(f.items, joinPath(fieldPath, "items"), allowed && f.typ == typeObject, ancestor || declared, problems)
		for _, template := range f.templates {
			checkProfileFields(template.items, joinPath(joinPath(joinPath(fieldPath, "templates"), template.name), "items"), false, ancestor || declared, problems)
		}
	}
}

// containsSecret 报告字段自身或其子字段是否被标为秘密。
func containsSecret(f *Field) bool {
	var paths [][]string
	secretPaths([]*Field{f}, nil, &paths)
	return len(paths) != 0
}

// ProfilePaths 按声明顺序返回允许按配置文件覆盖的点分字段路径。
func (s *Schema) ProfilePaths() []string {
	paths := []string{}
	var visit func([]*Field, string)
	visit = func(fields []*Field, parent string) {
		for _, f := range fields {
			path := joinPath(parent, f.name)
			if marked, _ := f.attributes.get("profile").(bool); marked {
				paths = append(paths, path)
			}
			if f.typ == typeObject {
				visit(f.items, path)
			}
		}
	}
	visit(s.fields, "")
	return paths
}

// ValidateProfileValue 校验已标记字段的一个完整 JSON 值，不补缺失值。
// 错误包含字段路径，不包含取值。
func (s *Schema) ValidateProfileValue(path string, raw json.RawMessage) error {
	f := s.fieldAt(strings.Split(path, "."))
	if f == nil {
		return profileValueError(path, "field is not marked for profiles")
	}
	if marked, _ := f.attributes.get("profile").(bool); !marked {
		return profileValueError(path, "field is not marked for profiles")
	}
	// 在值校验处拒绝秘密子树，保证已有复合标记仍可读取并列为无效。
	if containsSecret(f) {
		return profileValueError(path, "field contains secrets")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	value, problem := readValue(decoder, path)
	if problem != nil {
		return profileValueError(problem.Path, problem.Message)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return profileValueError(path, "expected exactly one JSON value")
	}
	if problem := valueProblem(f, plainValue(value), path); problem != nil {
		return profileValueError(problem.Path, problem.Message)
	}
	return nil
}

// profileValueError 为无效的 Profile 覆盖值生成含字段路径的错误。
func profileValueError(path, message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "profile validation failed at " + path + ": " + message}
}

// ApplyProfile 在独立基础对象中替换已标记字段，保留其余内容，不补默认值。
func (s *Schema) ApplyProfile(raw json.RawMessage, overrides map[string]json.RawMessage) (json.RawMessage, error) {
	var replace func(map[string]json.RawMessage, []string, json.RawMessage) error
	replace = func(object map[string]json.RawMessage, path []string, value json.RawMessage) error {
		if len(path) == 1 {
			object[path[0]] = value
			return nil
		}

		child := map[string]json.RawMessage{}
		if previous, ok := object[path[0]]; ok {
			if err := json.Unmarshal(previous, &child); err != nil {
				return err
			}
		}
		if err := replace(child, path[1:], value); err != nil {
			return err
		}

		encoded, err := json.Marshal(child)
		if err != nil {
			return err
		}
		object[path[0]] = encoded
		return nil
	}

	// 1. 先把原始配置解码为可更新的对象，输入 JSON 保持原样。
	object := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}

	// 2. 逐条验证覆盖值并写入属性路径，全部成功后才编码结果。
	for path, value := range overrides {
		if err := s.ValidateProfileValue(path, value); err != nil {
			return nil, err
		}
		if err := replace(object, strings.Split(path, "."), value); err != nil {
			return nil, err
		}
	}

	return json.Marshal(object)
}

// fieldAt 按配置路径定位字段，支持带 * 的列表成员路径，无法匹配时返回 nil。
func (s *Schema) fieldAt(path []string) *Field {
	if len(path) == 0 {
		return nil
	}

	current := findField(s.fields, path[0])
	for _, part := range path[1:] {
		if current == nil {
			return nil
		}

		switch current.typ {
		case typeObject:
			current = findField(current.items, part)
		case typeList:
			if part != "*" {
				return nil
			}

			if current.attributes.has("items") {
				current = &Field{typ: typeObject, items: current.items}
			} else {
				attributes := orderedObject{}
				if current.attributes.has("options") {
					attributes = append(attributes, property{"options", current.attributes.get("options")})
				}
				current = &Field{typ: typeString, attributes: attributes}
			}
		case typeTemplateList:
			if part != "*" {
				return nil
			}

			current = &Field{typ: typeTemplate, templates: current.templates}
		case typeTemplate:
			var selected *Field
			for _, template := range current.templates {
				if template.name == part {
					selected = &Field{typ: typeObject, items: template.items}
					break
				}
			}

			current = selected
		default:
			return nil
		}
	}
	return current
}
