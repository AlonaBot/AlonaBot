package manage

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
)

type configDeclaration struct {
	Type      configschema.FieldType
	Items     map[string]configDeclaration
	Templates map[string]struct{ Items map[string]configDeclaration }
}

// unknownConfig 只列出或删除声明之外的键；dict 的任意键均有效。
func unknownConfig(schema, snapshot []byte, prune bool) (json.RawMessage, []string, error) {
	var fields map[string]configDeclaration
	if len(schema) != 0 {
		if err := json.Unmarshal(schema, &fields); err != nil {
			return nil, nil, err
		}
	}
	var object map[string]any
	if err := decodeConfigObject(snapshot, &object); err != nil {
		return nil, nil, err
	}
	unknown := []string{}
	unknownFields(fields, object, "$", prune, &unknown)
	raw, err := json.Marshal(object)
	return raw, unknown, err
}

// unknownFields 收集对象中未知字段的路径，prune 为 true 时原地删除这些键。
func unknownFields(fields map[string]configDeclaration, object map[string]any, path string, prune bool, unknown *[]string) {
	for _, key := range slices.Sorted(maps.Keys(object)) {
		field, exists := fields[key]
		if !exists {
			*unknown = append(*unknown, path+"["+strconv.Quote(key)+"]")
			if prune {
				delete(object, key)
			}
			continue
		}
		unknownValue(field, object[key], path+"."+key, prune, unknown)
	}
}

// unknownValue 按对象、模板和容器声明递归收集未知路径，按 prune 参数决定是否修改内容。
func unknownValue(field configDeclaration, value any, path string, prune bool, unknown *[]string) {
	switch field.Type {
	case configschema.TypeObject:
		if object, ok := value.(map[string]any); ok {
			unknownFields(field.Items, object, path, prune, unknown)
		}
	case configschema.TypeTemplate:
		if object, ok := value.(map[string]any); ok {
			for _, key := range slices.Sorted(maps.Keys(object)) {
				template, exists := field.Templates[key]
				if !exists {
					*unknown = append(*unknown, path+"["+strconv.Quote(key)+"]")
					if prune {
						delete(object, key)
					}
				} else if child, ok := object[key].(map[string]any); ok {
					unknownFields(template.Items, child, path+"."+key, prune, unknown)
				}
			}
		}
	case configschema.TypeList, configschema.TypeTemplateList:
		if children, ok := value.([]any); ok {
			element := configDeclaration{Type: configschema.TypeObject, Items: field.Items}
			if field.Type == configschema.TypeTemplateList {
				element = configDeclaration{Type: configschema.TypeTemplate, Templates: field.Templates}
			} else if field.Items == nil {
				return
			}
			for i, child := range children {
				unknownValue(element, child, fmt.Sprintf("%s[%d]", path, i), prune, unknown)
			}
		}
	}
}

// pruneConfig 在组件锁内清理当前可编辑配置中的未知字段，并保存待应用的结果。
func (s *Service) pruneConfig(ctx context.Context, id string) (*pendingConfig, error) {
	if s.opt.Components.CodeConfig(id) != nil {
		return nil, errCodeComponentConfig
	}
	unlock := s.lock(id)
	defer unlock()
	if err := s.reconcileBeforeConfigWrite(ctx, id); err != nil {
		return nil, err
	}
	schema, err := s.configResources(ctx, id)
	if err != nil {
		return nil, err
	}
	active, snapshot, _, err := s.configSnapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	pruned, _, err := unknownConfig(schema, snapshot, true)
	if err != nil {
		return nil, err
	}
	if _, err := s.configurations().Replace(ctx, id, active, pruned); err != nil {
		return nil, err
	}
	redacted, err := s.redactConfig(ctx, active, schema, pruned, nil)
	return &pendingConfig{BaseGeneration: active, Config: redacted}, err
}
