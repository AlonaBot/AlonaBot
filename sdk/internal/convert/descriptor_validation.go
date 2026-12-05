package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const resourceSchemaAnnotation = "x-alonabot-resource"

// ValidateDescriptor 汇总定义推导、身份、重复、Schema 和示例错误。
func ValidateDescriptor(d *Descriptor) error {
	var failures []error

	// 1. 按平台标识规则检查 Adapter ID，与安装清单使用同一契约。
	if err := manifest.CheckAdapterID(d.AdapterID); err != nil {
		failures = append(failures, fmt.Errorf("invalid adapter id: %w", err))
	}

	// 2. 独立编码与校验定义，保留来自不同声明的错误。
	check := func(single *Descriptor) {
		encoded, err := DescriptorToProto(single)
		if err != nil {
			failures = append(failures, err)
			return
		}
		failures = append(failures, validate.AdapterRegister(&pb.Register{Adapter: encoded, CandidateConfigJson: "{}", Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}, d.AdapterID))
	}

	seen := make(map[string]bool)

	// 名称级判重以 0 作为内部键；versioned 只决定诊断是否展示真实版本。
	unique := func(category, name string, version uint32, versioned bool) {
		key := fmt.Sprintf("%s:%s:%d", category, name, version)
		if seen[key] {
			message := fmt.Sprintf("duplicate adapter %s %q", category, name)
			if versioned {
				message += fmt.Sprintf(" version %d", version)
			}
			failures = append(failures, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: message})
		}
		seen[key] = true
	}

	for _, extension := range d.Extensions {
		unique("extension", extension.name, extension.version, true)
		check(&Descriptor{AdapterID: d.AdapterID, Extensions: []ExtensionDeclaration{extension}})
		failures = append(failures, namedDefinitionSchema(extension.name, extension.schema))
	}

	for _, event := range d.Events {
		// Core 每个事件名称只保存一个版本。
		unique("event", event.name, 0, false)
		check(&Descriptor{AdapterID: d.AdapterID, Events: []EventDeclaration{event}})
		failures = append(failures, namedDefinitionSchema(event.name, event.schema))
	}

	for _, action := range d.Actions {
		unique("action", action.params.name, action.params.version, true)
		check(&Descriptor{AdapterID: d.AdapterID, Actions: []ActionDeclaration{action}})
		failures = append(failures, namedDefinitionSchema(action.params.name+" params", action.params.schema), namedDefinitionSchema(action.params.name+" result", action.result.schema))
	}

	for _, capability := range d.Capabilities {
		unique("capability", capability.Name, 0, false)
		check(&Descriptor{AdapterID: d.AdapterID, Capabilities: []message.Capability{capability}})
	}

	for _, format := range d.Formats {
		unique("format", format.Name, format.Version, true)
		check(&Descriptor{AdapterID: d.AdapterID, Formats: []message.MessageFormat{format}})
	}

	// 3. 用完整名称集合独立检查权限和组合，扩展仅投影身份。
	references := &pb.AdapterDescriptor{AdapterId: d.AdapterID, MessageCombinations: CombinationsToProto(d.Combinations)}
	for _, permission := range d.Permissions {
		references.Permissions = append(references.Permissions, &pb.PermissionDeclaration{Name: permission.Name, LabelKey: permission.LabelKey, Implies: permission.Implies})
	}
	for _, extension := range d.Extensions {
		references.Extensions = append(references.Extensions, &pb.ExtensionDeclaration{Name: extension.name, Version: extension.version})
	}
	failures = append(failures, validate.AdapterPermissions(references), validate.MessageCombinations(references))
	return errors.Join(failures...)
}

// namedDefinitionSchema 检查载荷 Schema 的组合关键字，并在错误中标出所属定义。
func namedDefinitionSchema(name, raw string) error {
	if err := definitionSchema(raw); err != nil {
		return fmt.Errorf("definition %q: %w", name, err)
	}
	return nil
}

// definitionSchema 拒绝资源节点之外的 oneOf、anyOf 和 allOf；空字符串表示省略 Schema。
func definitionSchema(raw string) error {
	// 1. 将已提供的 Schema 解码为对象，省略值无需检查。
	if raw == "" {
		return nil
	}

	var schema map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&schema); err != nil {
		return err
	}

	// 2. 定义资源边界及各类子 Schema 的递归检查规则。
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

	// 3. 从根节点递归检查并汇总所有禁用组合关键字的位置。
	return visit(schema, "#")
}
