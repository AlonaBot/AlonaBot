package configenv

import (
	"github.com/AlonaBot/AlonaBot/contracts/configschema"
)

// Field 保存环境引用和配置文件校正需要的字段声明。
type Field struct {
	Type      configschema.FieldType `json:"type"`
	Items     map[string]Field       `json:"items"`
	Templates map[string]Template    `json:"templates"`
	Secret    bool                   `json:"secret"`
}

// Template 保存已声明模板的子字段。
type Template struct {
	Items map[string]Field `json:"items"`
}

// Element 返回列表或模板列表的元素声明。
func (f Field) Element() Field {
	switch {
	case f.Type == configschema.TypeTemplateList:
		return Field{Type: configschema.TypeTemplate, Templates: f.Templates}
	case f.Items != nil:
		return Field{Type: configschema.TypeObject, Items: f.Items}
	default:
		return Field{Type: configschema.TypeString}
	}
}

// ExpandDeclared 原地展开声明字段的环境引用，保留未知字段及其子值。
// 字典中的值均可展开。出错前已成功展开的值保留在 config 中。
func ExpandDeclared(fields []*configschema.Field, config map[string]any) error {
	for _, field := range fields {
		key := field.Name()
		value, known := config[key]
		if !known {
			continue
		}
		expanded, err := expandValue(value, field, field.Type())
		if err != nil {
			return err
		}
		config[key] = expanded
	}
	return nil
}

// expandValue 按声明决定访问哪些子值。字段类型由后续校验检查。
func expandValue(value any, field *configschema.Field, typ configschema.FieldType) (any, error) {
	if text, ok := value.(string); ok {
		return ExpandString(text)
	}
	switch typ {
	case configschema.TypeObject:
		if object, ok := value.(map[string]any); ok {
			return object, ExpandDeclared(field.Items(), object)
		}
	case configschema.TypeTemplate:
		if object, ok := value.(map[string]any); ok {
			for key, child := range object {
				if fields, ok := child.(map[string]any); ok {
					if err := ExpandDeclared(field.TemplateItems(key), fields); err != nil {
						return nil, err
					}
				}
			}
		}
	case configschema.TypeDict:
		return Expand(value)
	case configschema.TypeList, configschema.TypeTemplateList:
		if values, ok := value.([]any); ok {
			var items []*configschema.Field
			element := configschema.TypeString
			if typ == configschema.TypeTemplateList {
				element = configschema.TypeTemplate
			} else {
				items = field.Items()
			}
			for index, child := range values {
				if object, ok := child.(map[string]any); ok && items != nil {
					if err := ExpandDeclared(items, object); err != nil {
						return nil, err
					}
					continue
				}
				expanded, err := expandValue(child, field, element)
				if err != nil {
					return nil, err
				}
				values[index] = expanded
			}
		}
	}
	return value, nil
}
