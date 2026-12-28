package settings

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

const adapterGroupDeclaration = `{"package":{"type":"string"},"default_instance":{"type":"string"},"instances":{"type":"dict"}}`

// coreSchema 从默认 Core 文档构建校正规则，并返回字段声明与默认值树。
func coreSchema() (*configschema.Schema, map[string]configenv.Field, *node, error) {
	raw, err := defaultDocument()
	if err != nil {
		return nil, nil, nil, err
	}
	defaults, err := parseDocument(raw)
	if err != nil {
		return nil, nil, nil, err
	}
	declaration := defaultFields(defaults.root, "")
	raw, err = json.Marshal(declaration)
	if err != nil {
		return nil, nil, nil, err
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) != 0 {
		return nil, nil, nil, fmt.Errorf("invalid Core settings schema: %v", problems)
	}
	var fields map[string]configenv.Field
	if err := json.Unmarshal(schema.Canonical(), &fields); err != nil {
		return nil, nil, nil, err
	}
	return schema, fields, defaults.root, nil
}

// defaultFields 从 Defaults 派生字段声明，加入现有解析器要求的类型和取值约束。
func defaultFields(object *node, path string) map[string]any {
	fields := make(map[string]any)

	// 1. 跳过元数据，根据默认值推导字段类型；动态键容器保留为字典。
	for _, field := range object.members {
		if strings.HasPrefix(field.key, "$") {
			continue
		}
		name := field.key
		if path != "" {
			name = path + "." + name
		}

		declaration := map[string]any{"default": json.RawMessage(field.value.encode())}
		switch field.value.delimiter {
		case '{':
			if name == "adapters" || name == "log.sources" || name == "sleep.plugins" {
				declaration["type"] = configschema.TypeDict
			} else {
				declaration["type"], declaration["items"] = configschema.TypeObject, defaultFields(field.value, name)
				delete(declaration, "default")
			}
		case '[':
			declaration["type"] = configschema.TypeList
		default:
			switch field.value.value.(type) {
			case bool:
				declaration["type"] = configschema.TypeBool
			case json.Number:
				declaration["type"] = configschema.TypeInt
			default:
				declaration["type"] = configschema.TypeString
			}
		}

		// 2. 加入解析器需要的取值约束和秘密字段声明。
		if name == "log.level" {
			declaration["options"] = []string{"debug", "info", "warn", "error", "critical"}
		}
		if name == "log.format" {
			declaration["options"] = []string{"text", "json"}
		}
		if name == "sleep.mode" {
			declaration["options"] = []string{"always_on", "component_idle"}
		}
		if name == "reply.forward_threshold" || strings.HasSuffix(name, "max_age_days") {
			min := 0
			if name != "reply.forward_threshold" {
				min = 1
			}
			declaration["slider"] = map[string]any{"min": min, "max": json.Number("9223372036854775807")}
		}

		if name == "github_api_base" {
			declaration["description"] = "GitHub Release API base and trust root for archive digests. Use only a trusted HTTPS GitHub API proxy; empty uses the official API."
		}
		if name == "github_download_prefix" {
			declaration["description"] = "Prefix prepended verbatim to the original GitHub archive URL; empty downloads directly."
		}
		if name == "proxy" || name == "render.endpoint" || name == "render.token" || name == "github_token" {
			declaration["secret"] = true // 校正记录中也隐藏非法地址可能含有的凭据。
			delete(declaration, "default")
		}
		fields[field.key] = declaration
	}
	return fields
}

// correctConfiguration 按给定 Schema 校正配置并返回校正记录和未知字段路径。
func correctConfiguration(raw []byte, schema *configschema.Schema) (json.RawMessage, []configschema.Correction, []string, error) {
	var fields map[string]configenv.Field
	if err := json.Unmarshal(schema.Canonical(), &fields); err != nil {
		return nil, nil, nil, err
	}
	return correctDeclaredConfiguration(raw, schema, fields)
}

// correctDeclaredConfiguration 展开配置环境引用，再校正声明字段并合并校正记录。
func correctDeclaredConfiguration(raw []byte, schema *configschema.Schema, fields map[string]configenv.Field) (json.RawMessage, []configschema.Correction, []string, error) {
	doc, err := parseDocument(raw)
	if err != nil {
		return nil, nil, nil, err
	}
	records := []configschema.Correction{}
	unknown := []string{}
	expandFields(doc.root, fields, "$", &records, &unknown)
	corrected, corrections, err := schema.Correct(doc.root.encode())
	missingEnvironment := make(map[string]bool, len(records))
	for _, record := range records {
		missingEnvironment[record.Path] = true
	}
	for _, correction := range corrections {
		if !missingEnvironment[correction.Path] {
			records = append(records, correction)
		}
	}
	return corrected, records, unknown, err
}

// expandFields 展开已声明的字段，并登记而不改写未知字段。
func expandFields(object *node, fields map[string]configenv.Field, path string, records *[]configschema.Correction, unknown *[]string) {
	for _, member := range object.members {
		fieldPath := path + "." + member.key
		field, known := fields[member.key]
		if !known {
			*unknown = append(*unknown, path+"["+strconv.Quote(member.key)+"]")
			continue
		}
		expandField(member.value, field, fieldPath, records, unknown)
	}
}

// expandField 就地展开声明字段及其子节点的环境引用。变量缺失时重置节点，并在校正记录中隐藏秘密原值。
func expandField(value *node, field configenv.Field, path string, records *[]configschema.Correction, unknown *[]string) {
	// 1. 解析当前节点的环境引用；缺失时交给校正器恢复默认值。
	if text, ok := value.value.(string); ok {
		resolved, err := configenv.ExpandString(text)
		if err == nil {
			value.value = resolved
		} else {
			record := configschema.Correction{Path: path, Reason: configschema.CorrectionReset}
			if !field.Secret && !fieldContainsSecret(field) {
				record.Old = value.encode()
			}
			*records = append(*records, record)
			value.value = nil // 交给共享校正器按缺失值补齐 default。
		}
	}

	// 2. 按字段声明继续访问嵌套值，收集未知模板而不解析它们的内容。
	if field.Type == configschema.TypeObject && value.delimiter == '{' {
		expandFields(value, field.Items, path, records, unknown)
	}

	if field.Type == configschema.TypeTemplate && value.delimiter == '{' {
		for _, member := range value.members {
			template, known := field.Templates[member.key]
			if !known {
				*unknown = append(*unknown, path+"["+strconv.Quote(member.key)+"]")
			} else if member.value.delimiter == '{' {
				expandFields(member.value, template.Items, path+"."+member.key, records, unknown)
			}
		}
	}

	if field.Type == configschema.TypeDict {
		expandDictionary(value, path, records)
	}

	if field.Type == configschema.TypeList || field.Type == configschema.TypeTemplateList {
		element := field.Element()

		if value.delimiter != '[' && (element.Type == configschema.TypeObject || element.Type == configschema.TypeTemplate) {
			expandField(value, element, path, records, unknown)
		}
		for i, child := range value.elements {
			expandField(child, element, fmt.Sprintf("%s[%d]", path, i), records, unknown)
		}
	}
}

// expandDictionary 就地展开字典或数组中的环境引用；变量缺失时清空对应值并登记原值。
func expandDictionary(value *node, path string, records *[]configschema.Correction) {
	if text, ok := value.value.(string); ok {
		resolved, err := configenv.ExpandString(text)
		if err == nil {
			value.value = resolved
		} else {
			*records = append(*records, configschema.Correction{Path: path, Reason: configschema.CorrectionReset, Old: value.encode()})
			value.value = nil
		}
	}
	for _, member := range value.members {
		expandDictionary(member.value, path+"["+strconv.Quote(member.key)+"]", records)
	}
	for i, child := range value.elements {
		expandDictionary(child, fmt.Sprintf("%s[%d]", path, i), records)
	}
}

// fieldContainsSecret 判断字段自身或其子项是否包含秘密声明。
func fieldContainsSecret(field configenv.Field) bool {
	if field.Secret {
		return true
	}
	for _, child := range field.Items {
		if fieldContainsSecret(child) {
			return true
		}
	}
	for _, template := range field.Templates {
		for _, child := range template.Items {
			if fieldContainsSecret(child) {
				return true
			}
		}
	}
	return false
}

// logCorrections 记录 Core 配置的校正路径及原因。
func logCorrections(records []configschema.Correction) {
	for _, record := range records {
		slog.Warn(fmt.Sprintf("Corrected Core configuration at %s: %s", record.Path, record.Reason), "path", record.Path, "reason", record.Reason)
	}
}

// Prune 删除 Core 声明之外的键，保留其余值与环境变量原文；由 File.Update 提交。
func (d *Document) Prune() error {
	_, fields, _, err := coreSchema()
	if err != nil {
		return err
	}
	pruneFields(d.root, fields)
	if index := d.root.index("adapters"); index >= 0 {
		var groupFields map[string]configenv.Field
		if err := json.Unmarshal([]byte(adapterGroupDeclaration), &groupFields); err != nil {
			return err
		}
		for _, group := range d.root.members[index].value.members {
			pruneFields(group.value, groupFields)
		}
	}
	return nil
}

// pruneFields 移除未声明成员并递归修剪保留成员。
func pruneFields(object *node, fields map[string]configenv.Field) {
	object.members = slices.DeleteFunc(object.members, func(member member) bool {
		field, known := fields[member.key]
		if known {
			pruneField(member.value, field)
		}
		return !known
	})
}

// pruneField 按字段类型删除未声明的嵌套字段和未知模板，保留其他节点。
func pruneField(value *node, field configenv.Field) {
	if field.Type == configschema.TypeObject && value.delimiter == '{' {
		pruneFields(value, field.Items)
	}

	if field.Type == configschema.TypeTemplate && value.delimiter == '{' {
		value.members = slices.DeleteFunc(value.members, func(member member) bool {
			template, known := field.Templates[member.key]
			if known && member.value.delimiter == '{' {
				pruneFields(member.value, template.Items)
			}
			return !known
		})
	}

	if field.Type == configschema.TypeList || field.Type == configschema.TypeTemplateList {
		if value.delimiter != '[' {
			if field.Type == configschema.TypeTemplateList {
				pruneField(value, configenv.Field{Type: configschema.TypeTemplate, Templates: field.Templates})
			} else if field.Items != nil {
				pruneField(value, configenv.Field{Type: configschema.TypeObject, Items: field.Items})
			}
		}

		for _, child := range value.elements {
			element := configenv.Field{Type: configschema.TypeObject, Items: field.Items}
			if field.Type == configschema.TypeTemplateList {
				element = configenv.Field{Type: configschema.TypeTemplate, Templates: field.Templates}
			}
			if field.Type == configschema.TypeTemplateList || field.Items != nil {
				pruneField(child, element)
			}
		}
	}
}
