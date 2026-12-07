package validate

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
)

// resourceAt 读取资源注解；没有注解时返回 false，格式或版本错误保留原因。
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
	_, err := ResolveExtensionSchema("definition", raw)
	return err
}

// resourcePointer 解析同一定义内的 JSON Pointer；布尔目标返回 nil，保留其规范位置。
func resourcePointer(root map[string]any, ref string) (map[string]any, string, error) {
	uri, err := url.Parse(ref)
	if err != nil {
		return nil, "", err
	}
	if !strings.HasPrefix(ref, "#") || uri.Fragment != "" && !strings.HasPrefix(uri.Fragment, "/") {
		return nil, "", fmt.Errorf("resource schema reference %q must be a local JSON Pointer", ref)
	}

	// 1. 从定义根解析本地 JSON Pointer，并同步累积规范化路径。
	var value any = root
	var path strings.Builder
	path.WriteByte('#')
	if uri.Fragment != "" {
		for _, escaped := range strings.Split(uri.Fragment[1:], "/") {
			name := strings.ReplaceAll(strings.ReplaceAll(escaped, "~1", "/"), "~0", "~")
			path.WriteString("/" + schemaPointerPart(name))
			switch current := value.(type) {
			case map[string]any:
				value = current[name]
			case []any:
				index, err := strconv.Atoi(name)
				if err != nil || index < 0 || index >= len(current) || strconv.Itoa(index) != name {
					return nil, "", fmt.Errorf("unresolved resource schema reference %q", ref)
				}
				value = current[index]
			default:
				return nil, "", fmt.Errorf("unresolved resource schema reference %q", ref)
			}
		}
	}

	// 2. 仅将对象或布尔节点识别为 Schema；布尔节点只返回路径。
	switch schema := value.(type) {
	case map[string]any:
		return schema, path.String(), nil
	case bool:
		return nil, path.String(), nil
	}
	return nil, "", fmt.Errorf("unresolved resource schema reference %q", ref)
}

// RewriteResources 校验完整载荷并按合并后的 Schema 位置交接资源；null 保持原样。
func (s *ExtensionSchema) RewriteResources(raw string, visit func(message.Resource, json.RawMessage) (json.RawMessage, error)) (string, error) {
	// 1. 校验原始载荷并保留数值原文，普通引用继续使用已解析的校验器。
	if err := ExtensionPayload(s, raw); err != nil {
		return "", err
	}
	value, err := extensionObject(raw, "payload_json")
	if err != nil {
		return "", err
	}

	// 2. 每个载荷位置合并所有引用及同级声明，只向访问器交接一次。
	var walk func([]*resourceLocation, any) (any, error)
	walk = func(locations []*resourceLocation, value any) (any, error) {
		if value == nil {
			return value, nil
		}
		group := resourceGroup(locations)
		if len(group) == 0 {
			return value, nil
		}
		for _, location := range group {
			if location.resource != nil {
				raw, err := json.Marshal(value)
				if err != nil {
					return nil, err
				}
				raw, err = visit(*location.resource, raw)
				if err != nil {
					return nil, err
				}
				decoder := json.NewDecoder(strings.NewReader(string(raw)))
				decoder.UseNumber()
				var out any
				err = decoder.Decode(&out)
				return out, err
			}
		}
		switch object := value.(type) {
		case map[string]any:
			names := make([]string, 0, len(object))
			for name := range object {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				next, err := walk(resourceProperties(group, name), object[name])
				if err != nil {
					return nil, fmt.Errorf("field %q: %w", name, err)
				}
				object[name] = next
			}
		case []any:
			for index, entry := range object {
				next, err := walk(resourceItems(group, index), entry)
				if err != nil {
					return nil, fmt.Errorf("index %d: %w", index, err)
				}
				object[index] = next
			}
		}
		return value, nil
	}

	// 3. 全部资源成功后编码结果，失败时不交付部分改写的载荷。
	out, err := walk([]*resourceLocation{s.locations["#"]}, value)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(out)
	return string(encoded), err
}
