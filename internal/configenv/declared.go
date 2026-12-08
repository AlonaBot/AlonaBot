package configenv

import (
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
)

// Field 保存环境引用和配置文件校正需要的字段声明。
type Field struct {
	Type      string              `json:"type"`
	Items     map[string]Field    `json:"items"`
	Templates map[string]Template `json:"templates"`
	Secret    bool                `json:"secret"`
}

// Template 保存已声明模板的子字段。
type Template struct {
	Items map[string]Field `json:"items"`
}

// Element 返回列表或模板列表的元素声明。
func (f Field) Element() Field {
	switch {
	case f.Type == "template_list":
		return Field{Type: "template", Templates: f.Templates}
	case f.Items != nil:
		return Field{Type: "object", Items: f.Items}
	default:
		return Field{Type: "string"}
	}
}

// ExpandDeclared 原地展开声明字段的环境引用，保留未知字段及其子值。
// 字典中的值均可展开。出错前已成功展开的值保留在 config 中。
func ExpandDeclared(schema *configschema.Schema, config map[string]any) error {
	var fields map[string]Field
	if err := json.Unmarshal(schema.Canonical(), &fields); err != nil {
		return fmt.Errorf("read configuration fields: %w", err)
	}
	return expandFields(config, fields)
}

// expandFields 只展开对象中有声明的现有成员。
func expandFields(object map[string]any, fields map[string]Field) error {
	for key, value := range object {
		field, known := fields[key]
		if !known {
			continue
		}
		expanded, err := expandValue(value, field)
		if err != nil {
			return err
		}
		object[key] = expanded
	}
	return nil
}

// expandValue 按声明决定访问哪些子值。字段类型由后续校验检查。
func expandValue(value any, field Field) (any, error) {
	if text, ok := value.(string); ok {
		return ExpandString(text)
	}

	switch field.Type {
	case "object":
		if object, ok := value.(map[string]any); ok {
			return object, expandFields(object, field.Items)
		}
	case "template":
		if object, ok := value.(map[string]any); ok {
			for key, child := range object {
				template, known := field.Templates[key]
				if fields, ok := child.(map[string]any); known && ok {
					if err := expandFields(fields, template.Items); err != nil {
						return nil, err
					}
				}
			}
		}
	case "dict":
		return Expand(value)
	case "list", "template_list":
		if values, ok := value.([]any); ok {
			element := field.Element()
			for index, child := range values {
				expanded, err := expandValue(child, element)
				if err != nil {
					return nil, err
				}
				values[index] = expanded
			}
		}
	}
	return value, nil
}
