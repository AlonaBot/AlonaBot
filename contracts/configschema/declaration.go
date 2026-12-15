package configschema

import (
	"encoding/json"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// parseFields 按 JSON 顺序解析字段及嵌套模板，将无效声明追加到 problems。
func parseFields(object orderedObject, path string, problems *[]Problem) []*Field {
	fields := make([]*Field, 0, len(object))
	for _, p := range object {
		// 1. 先检查字段键、描述形状与类型；跳过无法建立字段的声明。
		fieldPath := joinPath(path, p.name)
		if !validKey(p.name) {
			*problems = append(*problems, Problem{fieldPath, "expected a nonempty ASCII field key using letters, digits, '_' or '-'"})
			continue
		}
		attributes, ok := p.value.(orderedObject)
		if !ok {
			*problems = append(*problems, Problem{fieldPath, "expected a field description object"})
			continue
		}
		// 显式 null 也参与缺项和互斥检查；items 影响排在它之前的选项。
		declared := make(map[string]bool, len(attributes))
		var typ FieldType
		for _, attribute := range attributes {
			declared[attribute.name] = true
			if attribute.name == "type" {
				name, _ := attribute.value.(string)
				typ = FieldType(name)
			}
		}
		if !slices.Contains([]FieldType{TypeString, TypeText, TypeDate, TypeTime, TypeDateTime, TypeInt, TypeFloat, TypeBool, TypeObject, TypeList, TypeDict, TypeTemplate, TypeTemplateList}, typ) {
			*problems = append(*problems, Problem{joinPath(fieldPath, "type"), "expected a supported field type"})
			continue
		}

		// 2. 采集当前字段的属性问题，再解析同一声明中的子字段与模板。
		f := &Field{name: p.name}
		f.declaration.Type = typ
		checkAttributes(f, attributes, declared, fieldPath, problems)
		f.rangeSlider = f.declaration.Slider != nil && f.declaration.Slider.Range
		if f.declaration.Items != nil && (typ == TypeObject || typ == TypeList) {
			f.items = parseFields(f.declaration.Items, joinPath(fieldPath, "items"), problems)
		}
		if typ == TypeTemplate || typ == TypeTemplateList {
			for _, t := range f.declaration.Templates {
				templatePath := joinPath(joinPath(fieldPath, "templates"), t.name)
				if !validKey(t.name) {
					*problems = append(*problems, Problem{templatePath, "expected a nonempty ASCII template key using letters, digits, '_' or '-'"})
					continue
				}
				attributes, ok := t.value.(orderedObject)
				if !ok {
					*problems = append(*problems, Problem{templatePath, "expected a template description object"})
					continue
				}

				template := schemaTemplate{name: t.name}
				checkTemplate(&template, attributes, templatePath, problems)
				if template.declaration.Items != nil {
					template.items = parseFields(template.declaration.Items, joinPath(templatePath, "items"), problems)
				}
				f.templates = append(f.templates, template)
			}
		}

		fields = append(fields, f)
	}
	return fields
}

// fieldDeclaration 以字段类型约束属性值，保留依赖声明上下文的原始有序 JSON 值。
type fieldDeclaration struct {
	Reload         ReloadMode              `json:"reload"`
	Type           FieldType               `json:"type"`
	Description    string                  `json:"description"`
	Hint           string                  `json:"hint"`
	Invisible      bool                    `json:"invisible"`
	ObviousHint    bool                    `json:"obvious_hint"`
	Profile        *bool                   `json:"profile"`
	EditorMode     bool                    `json:"editor_mode" types:"string,text"`
	Secret         bool                    `json:"secret" types:"string,text"`
	EditorLanguage string                  `json:"editor_language" types:"string,text"`
	Required       bool                    `json:"required" types:"string,text,date,time,datetime,list,dict,template,template_list"`
	Default        *rawValue               `json:"default" excluded:"object"`
	Items          orderedObject           `json:"items" types:"object,list"`
	Templates      orderedObject           `json:"templates" types:"template,template_list"`
	Options        []string                `json:"options" types:"string,list" scalar:"true"`
	Labels         []string                `json:"labels" types:"string,list" scalar:"true"`
	OptionsFrom    *optionsFromDeclaration `json:"options_from" types:"string,list" scalar:"true"`
	Slider         *sliderDeclaration      `json:"slider" types:"int,float"`
	Example        *rawValue               `json:"example"`
	Condition      orderedObject           `json:"condition"`
}

// rawValue 区分显式 null 和缺失属性，保留数字原文与对象顺序。
type rawValue struct{ value any }

type templateDeclaration struct {
	Name           string        `json:"name"`
	Hint           string        `json:"hint"`
	DisplayItem    *string       `json:"display_item"`
	HideHintInList bool          `json:"hide_hint_in_list"`
	Items          orderedObject `json:"items"`
}

type sliderDeclaration struct {
	Min   json.Number `json:"min"`
	Max   json.Number `json:"max"`
	Step  json.Number `json:"step"`
	Range bool        `json:"range"`
}

type attributeRule struct {
	index    int
	types    []FieldType
	excluded FieldType
	scalar   bool
}

var (
	optionsFromRules = declarationRules[optionsFromDeclaration]()
	fieldRules       = declarationRules[fieldDeclaration]()
	sliderRules      = declarationRules[sliderDeclaration]()
	templateRules    = declarationRules[templateDeclaration]()
)

// declarationRules 在包初始化时读取属性名、目标字段位置和适用范围。
func declarationRules[T any]() map[string]attributeRule {
	t := reflect.TypeFor[T]()
	rules := make(map[string]attributeRule, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		tags := t.Field(i).Tag
		rule := attributeRule{index: i, excluded: FieldType(tags.Get("excluded")), scalar: tags.Get("scalar") == "true"}
		if types := tags.Get("types"); types != "" {
			for name := range strings.SplitSeq(types, ",") {
				rule.types = append(rule.types, FieldType(name))
			}
		}
		rules[tags.Get("json")] = rule
	}
	return rules
}

// decode 只接受显式声明的两种重载模式。
func (mode *ReloadMode) decode(value any) bool {
	text, _ := value.(string)
	*mode = ReloadMode(text)
	return *mode == ReloadHot || *mode == ReloadRestart
}

// decode 将有序 JSON 值写入对应属性，保留无效数组的长度供组合诊断使用。
func (rule attributeRule) decode(target reflect.Value, value any) bool {
	field := target.Field(rule.index)
	switch dst := field.Addr().Interface().(type) {
	case *FieldType:
		text, ok := value.(string)
		*dst = FieldType(text)
		return ok
	case *ReloadMode:
		return dst.decode(value)
	case **rawValue:
		*dst = &rawValue{value}
		return true
	case **bool:
		v, ok := value.(bool)
		*dst = &v
		return ok
	case **string:
		v, ok := value.(string)
		*dst = &v
		return ok
	case *[]string:
		values, ok := value.([]any)
		if !ok {
			return false
		}
		*dst = make([]string, len(values))
		for i, v := range values {
			if (*dst)[i], ok = v.(string); !ok {
				return false
			}
		}
		return true
	}
	if reflect.TypeOf(value) != field.Type() {
		return false
	}
	field.Set(reflect.ValueOf(value))
	return true
}

// checkAttributes 按原始声明顺序解码属性，再检查缺项和互斥关系。
func checkAttributes(f *Field, attributes orderedObject, declared map[string]bool, path string, problems *[]Problem) {
	// 1. 即使属性不适用也解码，以保留后续组合诊断。
	d := &f.declaration
	target := reflect.ValueOf(d).Elem()
	var sliderProblems []Problem
	var optionsFrom orderedObject
	for _, p := range attributes {
		attributePath := joinPath(path, p.name)
		rule, known := fieldRules[p.name]
		if !known {
			*problems = append(*problems, Problem{attributePath, "unknown field attribute"})
			continue
		}

		var valid bool
		switch p.name {
		case "type":
			// parseFields 已预先校验并写入字段类型。
			continue
		case "options_from":
			optionsFrom, valid = p.value.(orderedObject)
		case "slider":
			slider, ok := p.value.(orderedObject)
			valid = ok
			if ok {
				d.Slider = &sliderDeclaration{}
				checkSlider(f, slider, attributePath, &sliderProblems)
			}
		default:
			valid = rule.decode(target, p.value)
		}

		allowed := rule.types == nil || slices.Contains(rule.types, d.Type)
		if !allowed || rule.excluded == d.Type || rule.scalar && d.Type == TypeList && declared["items"] {
			*problems = append(*problems, Problem{attributePath, "attribute does not apply to this field type"})
		} else if !valid {
			*problems = append(*problems, Problem{attributePath, "invalid attribute value type"})
		}
	}

	// 2. 检查必填属性、互斥关系及子声明，补充可定位到属性路径的问题。
	if optionsFrom != nil {
		d.OptionsFrom = checkOptionsFrom(optionsFrom, joinPath(path, "options_from"), problems)
	}
	if declared["options_from"] {
		for _, key := range []string{"options", "labels", "secret"} {
			if declared[key] {
				*problems = append(*problems, Problem{joinPath(path, key), "options_from must not coexist with options, labels or secret"})
			}
		}
	}
	for _, required := range []struct {
		typ FieldType
		key string
	}{{TypeObject, "items"}, {TypeTemplate, "templates"}, {TypeTemplateList, "templates"}} {
		if f.declaration.Type == required.typ && !declared[required.key] {
			*problems = append(*problems, Problem{joinPath(path, required.key), "missing required attribute"})
		}
	}
	if d.Secret {
		for _, key := range []string{"default", "options"} {
			if declared[key] {
				*problems = append(*problems, Problem{joinPath(path, key), "secret fields must not declare default or options"})
			}
		}
	}
	if labels := d.Labels; labels != nil {
		if d.Options == nil || len(labels) > len(d.Options) {
			*problems = append(*problems, Problem{joinPath(path, "labels"), "labels must not outnumber options"})
		}
	}
	*problems = append(*problems, sliderProblems...)
}

// checkTemplate 解码模板属性并检查子字段声明是否存在。
func checkTemplate(t *schemaTemplate, attributes orderedObject, path string, problems *[]Problem) {
	target := reflect.ValueOf(&t.declaration).Elem()
	hasItems := false
	for _, p := range attributes {
		hasItems = hasItems || p.name == "items"
		rule, ok := templateRules[p.name]
		if !ok {
			*problems = append(*problems, Problem{joinPath(path, p.name), "unknown template attribute"})
		} else if !rule.decode(target, p.value) {
			*problems = append(*problems, Problem{joinPath(path, p.name), "invalid template attribute value type"})
		}
	}
	if !hasItems {
		*problems = append(*problems, Problem{joinPath(path, "items"), "missing required attribute"})
	}
}

// checkSlider 按字段数值类型解码滑块并核对上下界。
func checkSlider(f *Field, slider orderedObject, path string, problems *[]Problem) {
	// 1. 逐项检查，保留属性声明顺序。
	bounds := f.declaration.Slider
	target := reflect.ValueOf(bounds).Elem()
	for _, p := range slider {
		rule, ok := sliderRules[p.name]
		if !ok {
			*problems = append(*problems, Problem{joinPath(path, p.name), "unknown slider attribute"})
			continue
		}
		if target.Field(rule.index).Kind() == reflect.Bool {
			if !rule.decode(target, p.value) {
				*problems = append(*problems, Problem{joinPath(path, p.name), "expected a boolean"})
			}
		} else if !validNumber(p.value, f.declaration.Type) || !rule.decode(target, p.value) {
			*problems = append(*problems, Problem{joinPath(path, p.name), "expected a number matching the field type"})
		}
	}

	// 2. 缺项与上下界关系排在单项问题之后。
	for _, key := range []string{"min", "max"} {
		if !slider.has(key) {
			*problems = append(*problems, Problem{joinPath(path, key), "missing required slider bound"})
		}
	}
	if bounds.Min != "" && bounds.Max != "" && compareNumbers(bounds.Min, bounds.Max) >= 0 {
		*problems = append(*problems, Problem{path, "slider min must be less than max"})
	}
}

// checkFields 递归校验已解析的字段及相互引用，将问题追加到 problems。
func checkFields(fields []*Field, path string, problems *[]Problem) {
	for _, f := range fields {
		fieldPath := joinPath(path, f.name)

		// 1. 按字段约束校验补全后的默认值，以及条件引用的同级字段值。
		if f.declaration.Default != nil {
			value := plainValue(f.declaration.Default.value)
			completeValue(f, value)
			if problem := valueProblem(f, value, joinPath(fieldPath, "default")); problem != nil {
				*problems = append(*problems, *problem)
			}
		}

		if condition := f.declaration.Condition; condition != nil {
			for _, expected := range condition {
				conditionPath := joinPath(joinPath(fieldPath, "condition"), expected.name)
				sibling := findField(fields, expected.name)
				if sibling == nil {
					*problems = append(*problems, Problem{conditionPath, "condition references an undeclared sibling field"})
					continue
				}

				value := plainValue(expected.value)
				typed := conditionField(sibling)
				completeValue(typed, value)
				if problem := valueProblem(typed, value, conditionPath); problem != nil {
					*problems = append(*problems, *problem)
				}
			}
		}

		// 2. 递归检查子字段；模板的展示字段路径须在该模板的对象层级中解析。
		checkFields(f.items, joinPath(fieldPath, "items"), problems)
		for _, template := range f.templates {
			templatePath := joinPath(joinPath(fieldPath, "templates"), template.name)
			checkFields(template.items, joinPath(templatePath, "items"), problems)

			if display := template.declaration.DisplayItem; display != nil {
				current := template.items
				var selected *Field
				parts := strings.Split(*display, ".")
				for i, key := range parts {
					selected = findField(current, key)
					if selected == nil {
						break
					}
					if i < len(parts)-1 && selected.declaration.Type != TypeObject {
						selected = nil
						break
					}
					current = selected.items
				}
				if selected == nil || selected.declaration.Type != TypeString {
					*problems = append(*problems, Problem{joinPath(templatePath, "display_item"), "display_item must reference a string field through objects"})
				}
			}
		}
	}
}

// conditionField 只保留类型和嵌套形状，让显示条件复用类型检查而不继承取值约束。
func conditionField(f *Field) *Field {
	typed := &Field{name: f.name, declaration: fieldDeclaration{Type: f.declaration.Type}, rangeSlider: f.rangeSlider}
	if f.rangeSlider {
		// 对象条件可能省略区间子字段；保留补值，仍按条件规则移除滑块限值。
		typed.declaration.Default = &rawValue{missingValue(f)}
	}
	if f.declaration.Items != nil {
		typed.declaration.Items = f.declaration.Items
	}
	for _, child := range f.items {
		typed.items = append(typed.items, conditionField(child))
	}
	for _, template := range f.templates {
		projection := schemaTemplate{name: template.name}
		for _, child := range template.items {
			projection.items = append(projection.items, conditionField(child))
		}
		typed.templates = append(typed.templates, projection)
	}
	return typed
}

// findField 在同层声明中按键查找字段，缺失时返回 nil。
func findField(fields []*Field, name string) *Field {
	for _, f := range fields {
		if f.name == name {
			return f
		}
	}
	return nil
}

// plainValue 复制 JSON 集合，并将声明中的有序对象转成配置值。
func plainValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		object := make(map[string]any, len(value))
		for key, child := range value {
			object[key] = plainValue(child)
		}
		return object
	case orderedObject:
		object := make(map[string]any, len(value))
		for _, p := range value {
			object[p.name] = plainValue(p.value)
		}
		return object
	case []any:
		values := make([]any, len(value))
		for i, child := range value {
			values[i] = plainValue(child)
		}
		return values
	default:
		return value
	}
}

// validNumber 检查 JSON 数值能否按声明的整数或浮点类型读取。
func validNumber(value any, typ FieldType) bool {
	number, ok := numberValue(value)
	if !ok {
		return false
	}
	if typ == TypeInt {
		_, ok := integerText(number)
		return ok
	}
	decimal, err := number.Float64()
	return err == nil && !math.IsInf(decimal, 0) && !math.IsNaN(decimal)
}

// compareNumbers 比较已校验的数值，保留整数精度。
func compareNumbers(a, b any) int {
	aNumber, _ := numberValue(a)
	bNumber, _ := numberValue(b)
	leftSign, leftDigits, leftOrder := decimalParts(aNumber)
	rightSign, rightDigits, rightOrder := decimalParts(bNumber)
	if leftSign != rightSign {
		return leftSign - rightSign
	}
	if leftSign == 0 {
		return 0
	}
	if order := leftOrder.Cmp(rightOrder); order != 0 {
		return leftSign * order
	}
	// 有效数字已去掉尾零；数量级相同时按字典序比较，相当于在短串后补零。
	return leftSign * strings.Compare(leftDigits, rightDigits)
}

// decimalParts 拆分合法 JSON 数字；order 是小数点相对有效数字首位的位置。
// 指数单独存储，避免极小数展开成巨大的十进制分母。
func decimalParts(number json.Number) (sign int, digits string, order *big.Int) {
	// 1. 分离符号与指数，指数的长度只取决于输入文本。
	text := string(number)
	sign = 1
	if strings.HasPrefix(text, "-") {
		sign, text = -1, text[1:]
	}
	order = new(big.Int)
	if exponent := strings.IndexAny(text, "eE"); exponent >= 0 {
		order.SetString(text[exponent+1:], 10) // 输入已通过 JSON 数字语法检查。
		text = text[:exponent]
	}

	// 2. 去掉小数点和无效的零，用有效数字长度修正数量级。
	fraction := 0
	if point := strings.IndexByte(text, '.'); point >= 0 {
		fraction = len(text) - point - 1
		text = text[:point] + text[point+1:]
	}
	digits = strings.TrimLeft(text, "0")
	if digits == "" {
		return 0, "", order
	}
	order.Add(order, big.NewInt(int64(len(digits)-fraction)))
	return sign, strings.TrimRight(digits, "0"), order
}

// numberValue 接受 JSON Decoder.UseNumber 与 json.Unmarshal 的两种数字表示。
func numberValue(value any) (json.Number, bool) {
	switch value := value.(type) {
	case json.Number:
		return value, true
	case float64:
		return json.Number(strconv.FormatFloat(value, 'g', -1, 64)), true
	default:
		return "", false
	}
}
