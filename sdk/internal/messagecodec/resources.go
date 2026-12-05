package messagecodec

import (
	"reflect"

	native "github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/google/jsonschema-go/jsonschema"
)

const chainDefinition = "alonabot.chain"

// resourceType 识别由共享资源定义覆写 Schema 的原生值类型。
func resourceType(t reflect.Type) bool {
	switch t {
	case reflect.TypeFor[native.MediaSource](), reflect.TypeFor[native.ReferenceSegment](), reflect.TypeFor[native.ButtonsSegment](), reflect.TypeFor[native.Chain]():
		return true
	}
	return false
}

// resourceSchemas 建立原生资源的 Schema 覆写与递归消息链定义；推导失败不交付部分结果。
func resourceSchemas() (map[reflect.Type]*jsonschema.Schema, *jsonschema.Schema, error) {
	// 1. 建立资源注解与可空消息链覆写，供递归字段引用同一个本地定义。
	annotation := func(t native.ResourceType) map[string]any {
		return map[string]any{native.ResourceAnnotation: native.Resource{Type: t, Version: native.ResourceVersion}}
	}

	// 指针推导读取覆写节点的类型集合，因此这里也保留 Chain 的 null/array 语义。
	chain := &jsonschema.Schema{Types: []string{"null", "array"}, Ref: "#/$defs/" + chainDefinition, Extra: annotation(native.ResourceChain)}
	types := map[reflect.Type]*jsonschema.Schema{reflect.TypeFor[native.Chain](): chain}
	options := &jsonschema.ForOptions{TypeSchemas: types}

	// 2. 按原生值推导媒体、引用和按钮，再将它们标为资源交接点。
	for _, entry := range []struct {
		typ      reflect.Type
		resource native.ResourceType
	}{
		{reflect.TypeFor[native.MediaSource](), native.ResourceMedia},
		{reflect.TypeFor[native.ReferenceSegment](), native.ResourceReference},
		{reflect.TypeFor[native.ButtonsSegment](), native.ResourceButtons},
	} {
		schema, err := jsonschema.ForType(entry.typ, options)
		if err != nil {
			return nil, nil, err
		}
		schema.Extra = annotation(entry.resource)
		types[entry.typ] = schema
	}

	// 3. 构建消息片段的 type/value 联合，完整内部链由同一个递归定义承载。
	var variants []*jsonschema.Schema
	for _, entry := range []struct {
		name string
		typ  reflect.Type
	}{
		{"text", reflect.TypeFor[native.TextSegment]()}, {"markdown", reflect.TypeFor[native.MarkdownSegment]()}, {"mention", reflect.TypeFor[native.MentionSegment]()},
		{"image", reflect.TypeFor[native.ImageSegment]()}, {"video", reflect.TypeFor[native.VideoSegment]()}, {"voice", reflect.TypeFor[native.VoiceSegment]()}, {"file", reflect.TypeFor[native.FileSegment]()},
		{"quote", reflect.TypeFor[native.ReferenceSegment]()}, {"forward", reflect.TypeFor[native.ForwardSegment]()}, {"buttons", reflect.TypeFor[native.ButtonsSegment]()}, {"extension", reflect.TypeFor[native.ExtensionSegment]()},
	} {
		body, err := jsonschema.ForType(entry.typ, options)
		if err != nil {
			return nil, nil, err
		}
		variants = append(variants, &jsonschema.Schema{Type: "object", Properties: map[string]*jsonschema.Schema{"type": {Type: "string", Enum: []any{entry.name}}, "value": body}, Required: []string{"type", "value"}, AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}}})
	}
	definition := &jsonschema.Schema{Types: []string{"null", "array"}, Items: &jsonschema.Schema{OneOf: variants}, Extra: annotation(native.ResourceChain)}
	return types, definition, nil
}
