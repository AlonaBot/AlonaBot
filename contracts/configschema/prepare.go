package configschema

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// Complete 给缺失或 null 的声明字段补默认值或零值，递归补齐对象、列表和模板。
// 其他显式值和未知键保持原样；未选择且无默认值的 template 保持缺失。
func (s *Schema) Complete(config map[string]any) {
	completeFields(s.fields, config)
}

// Validate 检查补齐后的配置，失败返回带配置 JSON 路径的 INVALID_ARGUMENT。
// 错误不包含取值；未知键保留，不参与声明字段校验。
func (s *Schema) Validate(config map[string]any) error {
	if problem := objectProblem(s.fields, config, "$"); problem != nil {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "config validation failed at " + problem.Path + ": " + problem.Message}
	}
	return nil
}

// completeFields 原地补齐缺失或为 null 的已声明字段及其子对象，保留未知键。
func completeFields(fields []*Field, config map[string]any) {
	for _, f := range fields {
		value, present := config[f.name]
		if !present || value == nil {
			if f.declaration.Type == TypeTemplate && f.declaration.Default == nil {
				delete(config, f.name)
				continue
			}
			value = missingValue(f)
			config[f.name] = value
		}
		completeValue(f, value)
	}
}

// missingValue 返回显式默认值或类型零值；没有默认值的模板返回 nil。
func missingValue(f *Field) any {
	if f.declaration.Default != nil {
		return plainValue(f.declaration.Default.value)
	}
	switch f.declaration.Type {
	case TypeString, TypeText, TypeDate, TypeTime, TypeDateTime:
		return ""
	case TypeInt, TypeFloat:
		if f.rangeSlider {
			slider := f.declaration.Slider
			return []any{slider.Min, slider.Max}
		}
		return zeroNumber
	case TypeBool:
		return false
	case TypeObject, TypeDict:
		return map[string]any{}
	case TypeList, TypeTemplateList:
		return []any{}
	}
	return nil // template 没有零值，缺失时由调用方保持未选择状态。
}

// completeValue 保留类型不符的输入，交给随后 Validate 定位，避免补值掩盖原始错误。
func completeValue(f *Field, value any) {
	switch f.declaration.Type {
	case TypeObject:
		if object, ok := value.(map[string]any); ok {
			completeFields(f.items, object)
		}
	case TypeList:
		if values, ok := value.([]any); ok && f.declaration.Items != nil {
			for _, child := range values {
				if object, ok := child.(map[string]any); ok {
					completeFields(f.items, object)
				}
			}
		}
	case TypeTemplate:
		completeTemplate(f, value)
	case TypeTemplateList:
		if values, ok := value.([]any); ok {
			for _, child := range values {
				completeTemplate(f, child)
			}
		}
	}
}

// completeTemplate 对已选模板的子对象应用缺省值。
func completeTemplate(f *Field, value any) {
	if object, ok := value.(map[string]any); ok {
		for _, template := range f.templates {
			if fields, ok := object[template.name].(map[string]any); ok {
				completeFields(template.items, fields)
			}
		}
	}
}
