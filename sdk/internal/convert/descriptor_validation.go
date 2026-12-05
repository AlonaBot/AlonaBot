package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const resourceSchemaAnnotation = "x-alonabot-resource"

// ValidateDescriptor 汇总定义推导、身份、重复、Schema 和示例错误。
func ValidateDescriptor(d *Descriptor) error {
	// 1. 每个定义独立编码与校验，避免一个错误遮住其余定义。
	var failures []error
	if _, err := validate.PluginID(d.AdapterID); err != nil {
		failures = append(failures, fmt.Errorf("invalid adapter id: %w", err))
	}
	check := func(single *Descriptor) {
		encoded, err := DescriptorToProto(single)
		if err != nil {
			failures = append(failures, err)
			return
		}
		failures = append(failures, validate.AdapterRegister(&pb.Register{Adapter: encoded, CandidateConfigJson: "{}", Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}, d.AdapterID))
	}
	seen := make(map[string]bool)
	unique := func(category, name string, version uint32) {
		key := fmt.Sprintf("%s:%s:%d", category, name, version)
		if seen[key] {
			failures = append(failures, fmt.Errorf("duplicate adapter %s %q version %d", category, name, version))
		}
		seen[key] = true
	}
	for _, extension := range d.Extensions {
		unique("extension", extension.name, extension.version)
		check(&Descriptor{AdapterID: d.AdapterID, Extensions: []ExtensionDeclaration{extension}})
		failures = append(failures, namedDefinitionSchema(extension.name, extension.schema))
	}
	for _, event := range d.Events {
		// Core 每个事件名称只保存一个版本。
		unique("event", event.name, 0)
		check(&Descriptor{AdapterID: d.AdapterID, Events: []EventDeclaration{event}})
		failures = append(failures, namedDefinitionSchema(event.name, event.schema))
	}
	for _, action := range d.Actions {
		unique("action", action.params.name, action.params.version)
		check(&Descriptor{AdapterID: d.AdapterID, Actions: []ActionDeclaration{action}})
		failures = append(failures, namedDefinitionSchema(action.params.name+" params", action.params.schema), namedDefinitionSchema(action.params.name+" result", action.result.schema))
	}

	// 2. 权限引用与组合规则需要完整名称集合，按集合校验。
	if len(d.Permissions) > 0 {
		check(&Descriptor{AdapterID: d.AdapterID, Permissions: d.Permissions})
	}
	for _, permission := range d.Permissions {
		unique("permission", permission.Name, 0)
	}
	for _, capability := range d.Capabilities {
		unique("capability", capability.Name, 0)
		check(&Descriptor{AdapterID: d.AdapterID, Capabilities: []message.Capability{capability}})
	}
	for _, format := range d.Formats {
		unique("format", format.Name, format.Version)
		check(&Descriptor{AdapterID: d.AdapterID, Formats: []message.MessageFormat{format}})
	}
	// 组合校验复用已生成的扩展身份；推导错误已在逐定义校验中报告。
	extensions := make([]ExtensionDeclaration, 0, len(d.Extensions))
	for _, extension := range d.Extensions {
		if extension.err == nil {
			extensions = append(extensions, extension)
		}
	}
	if len(d.Combinations) > 0 {
		check(&Descriptor{AdapterID: d.AdapterID, Extensions: extensions, Combinations: d.Combinations})
	}
	return errors.Join(failures...)
}

func namedDefinitionSchema(name, raw string) error {
	if err := definitionSchema(raw); err != nil {
		return fmt.Errorf("definition %q: %w", name, err)
	}
	return nil
}

// definitionSchema 限制资源节点之外的联合，资源内部由对应资源流程解释。
func definitionSchema(raw string) error {
	if raw == "" {
		return nil
	}
	var schema map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&schema); err != nil {
		return err
	}
	var visit func(map[string]any, string) error
	visit = func(node map[string]any, path string) error {
		if _, resource := node[resourceSchemaAnnotation]; resource {
			return nil
		}
		var failures []error
		for _, keyword := range []string{"oneOf", "anyOf", "allOf"} {
			if _, exists := node[keyword]; exists {
				failures = append(failures, fmt.Errorf("definition schema %s contains %s outside a resource node", path, keyword))
			}
		}
		for _, keyword := range []string{"properties", "$defs", "definitions", "patternProperties", "dependentSchemas"} {
			children, _ := node[keyword].(map[string]any)
			for name, child := range children {
				if object, ok := child.(map[string]any); ok {
					failures = append(failures, visit(object, path+"/"+keyword+"/"+name))
				}
			}
		}
		for _, keyword := range []string{"items", "additionalProperties", "not", "if", "then", "else", "contains", "propertyNames"} {
			if child, ok := node[keyword].(map[string]any); ok {
				failures = append(failures, visit(child, path+"/"+keyword))
			}
		}
		return errors.Join(failures...)
	}
	return visit(schema, "#")
}
