package configschema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"time"
)

const zeroNumber = json.Number("0")

// valueProblem 共用于配置值、default 与 condition 的检查，错误不包含配置取值。
func valueProblem(f *Field, value any, path string) *Problem {
	valid := false
	empty := false
	switch f.declaration.Type {
	case TypeString, TypeText:
		text, ok := value.(string)
		valid, empty = ok, text == ""
		if options := f.declaration.Options; options != nil && valid {
			valid = false
			for _, option := range options {
				if text == option {
					valid = true
					break
				}
			}
		}
	case TypeDate, TypeTime, TypeDateTime:
		text, ok := value.(string)
		empty = text == ""
		valid = ok && (empty || validTemporal(f.declaration.Type, text))
	case TypeInt, TypeFloat:
		low, high := value, value
		if f.rangeSlider {
			pair, ok := value.([]any)
			if !ok || len(pair) != 2 {
				break
			}
			low, high = pair[0], pair[1]
		}
		valid = validNumber(low, f.declaration.Type) && (!f.rangeSlider || validNumber(high, f.declaration.Type) && compareNumbers(low, high) <= 0)
		if slider := f.declaration.Slider; slider != nil && valid {
			valid = compareNumbers(low, slider.Min) >= 0 && compareNumbers(high, slider.Max) <= 0
		}
	case TypeBool:
		_, valid = value.(bool)
	case TypeObject, TypeDict:
		object, ok := value.(map[string]any)
		valid, empty = ok, len(object) == 0
		if ok && f.declaration.Type == TypeObject {
			if problem := objectProblem(f.items, object, path); problem != nil {
				return problem
			}
		}
	case TypeList, TypeTemplateList:
		values, ok := value.([]any)
		valid, empty = ok, len(values) == 0
		if ok {
			for i, child := range values {
				childPath := fmt.Sprintf("%s[%d]", path, i)
				if f.declaration.Type == TypeTemplateList {
					if problem := templateProblem(f, child, childPath); problem != nil {
						return problem
					}
				} else if f.declaration.Items != nil {
					object, ok := child.(map[string]any)
					if !ok {
						return &Problem{childPath, "expected an object"}
					}
					if problem := objectProblem(f.items, object, childPath); problem != nil {
						return problem
					}
				} else {
					text, ok := child.(string)
					if !ok {
						return &Problem{childPath, "expected a string"}
					}
					if options := f.declaration.Options; options != nil {
						found := false
						for _, option := range options {
							if text == option {
								found = true
								break
							}
						}
						if !found {
							return &Problem{childPath, "value is outside options"}
						}
					}
				}
			}
		}
	case TypeTemplate:
		if problem := templateProblem(f, value, path); problem != nil {
			return problem
		}
		valid = true
	}

	if !valid {
		return &Problem{path, "value does not match the declared type or constraints"}
	}
	if f.declaration.Required && empty {
		return &Problem{path, "required value must not be empty"}
	}
	return nil
}

var dateTimePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

// validTemporal 检查日历与固定精度，排除 time.Parse 额外接受的单数字小时、小数秒和越界偏移。
func validTemporal(typ FieldType, text string) bool {
	layout := time.DateOnly
	switch typ {
	case TypeTime:
		layout = "15:04"
	case TypeDateTime:
		layout = time.RFC3339
		if !dateTimePattern.MatchString(text) {
			return false
		}
	}
	_, err := time.Parse(layout, text)
	return err == nil && (typ != TypeTime || len(text) == len(layout))
}

// templateProblem 检查值是否恰好选中一个已声明的模板，再校验该模板的字段对象。
func templateProblem(f *Field, value any, path string) *Problem {
	object, ok := value.(map[string]any)
	if !ok || len(object) != 1 {
		return &Problem{path, "expected exactly one declared template key"}
	}
	for key, child := range object {
		for _, template := range f.templates {
			if template.name != key {
				continue
			}
			fields, ok := child.(map[string]any)
			if !ok {
				return &Problem{joinPath(path, key), "expected a template object"}
			}
			return objectProblem(template.items, fields, joinPath(path, key))
		}
		return &Problem{joinPath(path, key), "undeclared template key"}
	}
	return nil
}

// conditionMet 报告已补齐的 object 是否满足 f 的显示条件；没有条件时返回 true。
func conditionMet(f *Field, object map[string]any) bool {
	for _, expected := range f.declaration.Condition {
		if !reflect.DeepEqual(plainValue(expected.value), object[expected.name]) {
			return false
		}
	}
	return true
}

// objectProblem 检查已补齐的对象；只有可选 template 允许保持缺失，显示条件不成立的字段不要求必填。
func objectProblem(fields []*Field, object map[string]any, path string) *Problem {
	for _, f := range fields {
		value, present := object[f.name]
		if !present {
			required := f.declaration.Required
			if f.declaration.Type == TypeTemplate && !required {
				continue
			}
			return &Problem{joinPath(path, f.name), "missing declared field"}
		}
		if f.declaration.Required && !conditionMet(f, object) {
			optional := *f
			optional.declaration.Required = false
			f = &optional
		}
		if problem := valueProblem(f, value, joinPath(path, f.name)); problem != nil {
			return problem
		}
	}
	return nil
}
