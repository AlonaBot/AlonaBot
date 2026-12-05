package validate

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
)

func resourceAt(node map[string]any) (message.Resource, bool, error) {
	value, ok := node[message.ResourceAnnotation]
	if !ok {
		return message.Resource{}, false, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return message.Resource{}, true, err
	}
	var resource message.Resource
	if err := json.Unmarshal(raw, &resource); err != nil {
		return resource, true, err
	}
	if resource.Version != message.ResourceVersion {
		return resource, true, fmt.Errorf("unsupported resource version %d", resource.Version)
	}
	switch resource.Type {
	case message.ResourceMedia, message.ResourceReference, message.ResourceButtons, message.ResourceChain:
		return resource, true, nil
	}
	return resource, true, fmt.Errorf("unknown resource type %q", resource.Type)
}

// DefinitionSchema 校验定义的资源注解，并拒绝资源之外含歧义的联合。
func DefinitionSchema(raw string) error {
	root, err := extensionObject(raw, "schema_json")
	if err != nil {
		return err
	}
	var visit func(map[string]any, string) error
	visit = func(node map[string]any, path string) error {
		_, resource, err := resourceAt(node)
		if err != nil {
			return fmt.Errorf("schema %s: %w", path, err)
		}
		if resource {
			return nil
		}
		for _, keyword := range []string{"oneOf", "anyOf", "allOf"} {
			if _, ok := node[keyword]; ok {
				return fmt.Errorf("definition schema %s contains %s outside a resource node", path, keyword)
			}
		}
		for _, keyword := range []string{"properties", "$defs", "definitions", "patternProperties", "dependentSchemas"} {
			children, _ := node[keyword].(map[string]any)
			for name, child := range children {
				if child, ok := child.(map[string]any); ok {
					if err := visit(child, path+"/"+keyword+"/"+name); err != nil {
						return err
					}
				}
			}
		}
		for _, keyword := range []string{"items", "additionalProperties", "not", "if", "then", "else", "contains", "propertyNames"} {
			if child, ok := node[keyword].(map[string]any); ok {
				if err := visit(child, path+"/"+keyword); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return visit(root, "#")
}

// RewriteResources 由同一定义定位资源节点；资源内部交给 visit，null 保持原样。
func (s *ExtensionSchema) RewriteResources(raw string, visit func(message.Resource, json.RawMessage) (json.RawMessage, error)) (string, error) {
	if err := ExtensionPayload(s, raw); err != nil {
		return "", err
	}
	value, err := extensionObject(raw, "payload_json")
	if err != nil {
		return "", err
	}
	var walk func(map[string]any, any) (any, error)
	walk = func(node map[string]any, value any) (any, error) {
		if value == nil {
			return nil, nil
		}
		resource, found, err := resourceAt(node)
		if err != nil {
			return nil, err
		}
		if found {
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			raw, err = visit(resource, raw)
			if err != nil {
				return nil, err
			}
			decoder := json.NewDecoder(strings.NewReader(string(raw)))
			decoder.UseNumber()
			var out any
			err = decoder.Decode(&out)
			return out, err
		}
		if ref, ok := node["$ref"].(string); ok {
			if ref != "#" && !strings.HasPrefix(ref, "#/") {
				return nil, fmt.Errorf("resource schema reference must be local: %s", ref)
			}
			var target any = s.source
			var parts []string
			if ref != "#" {
				parts = strings.Split(ref[2:], "/")
			}
			for _, part := range parts {
				object, _ := target.(map[string]any)
				target = object[strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")]
			}
			resolved, ok := target.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("unresolved resource schema reference %q", ref)
			}
			value, err = walk(resolved, value)
			if err != nil {
				return nil, err
			}
		}
		switch object := value.(type) {
		case map[string]any:
			properties, _ := node["properties"].(map[string]any)
			names := make([]string, 0, len(object))
			for name := range object {
				names = append(names, name)
			}
			slices.Sort(names) // 签发前后使用相同位置，JSON 对象的存储顺序不参与资源身份。
			for _, name := range names {
				entry := object[name]
				child, ok := properties[name].(map[string]any)
				if !ok {
					child, _ = node["additionalProperties"].(map[string]any)
				}
				if child != nil {
					next, err := walk(child, entry)
					if err != nil {
						return nil, fmt.Errorf("field %q: %w", name, err)
					}
					object[name] = next
				}
			}
		case []any:
			if child, ok := node["items"].(map[string]any); ok {
				for i, entry := range object {
					next, err := walk(child, entry)
					if err != nil {
						return nil, fmt.Errorf("index %d: %w", i, err)
					}
					object[i] = next
				}
			}
		}
		return value, nil
	}
	out, err := walk(s.source, value)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(out)
	return string(encoded), err
}
