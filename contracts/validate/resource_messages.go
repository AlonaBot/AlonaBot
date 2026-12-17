package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	native "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

type definitionKey struct {
	name    string
	version uint32
}

// segmentDirection 指定检查接收还是发送。为零时遍历资源，但不检查格式的收发方向。
type segmentDirection uint8

const (
	// inboundSegment 要求扩展消息格式声明接收方向。
	inboundSegment segmentDirection = iota + 1
	// outboundSegment 要求扩展消息格式声明发送方向。
	outboundSegment
)

// extensionDefinition 记录一个格式版本的载荷结构和允许的收发方向。
type extensionDefinition struct {
	schema            *ExtensionSchema
	inbound, outbound bool
}

type eventDefinition struct {
	scope   pb.EventScope
	version uint32
	schema  *ExtensionSchema
}

// Definitions 持有接收 Session 的不可变扩展定义；事件队列仅保存此快照的引用。
type Definitions struct {
	adapterID  string
	extensions map[definitionKey]extensionDefinition
	events     map[string]eventDefinition
}

// ResourceVisitor 交接原生资源节点；Chain 在每条标准或扩展内部链的资源处理完成后执行。
type ResourceVisitor struct {
	Chain     func(*pb.MessageChain, *pb.Target) error
	Media     func(*pb.MediaSource) error
	Reference func(*pb.ReferenceSegment, *pb.Target) error
	Buttons   func(*pb.ButtonsSegment) error
	Extension func(*pb.ExtensionSegment, *pb.Target) error
	direction segmentDirection
}

// CompileDefinitions 把这次注册声明中的扩展消息和事件整理成校验规则。
// 调用方必须先校验注册声明。任何 Schema 解析失败时，不返回部分规则。
// 已入队的事件要保留当初的规则，不能在重连后换成新 Session 的同名声明。
func CompileDefinitions(descriptor *pb.AdapterDescriptor) (*Definitions, error) {
	// 1. 先建立消息链校验用的规则。名称和版本必须同时匹配，才使用该载荷结构和收发方向。
	d := &Definitions{adapterID: descriptor.GetAdapterId(), extensions: make(map[definitionKey]extensionDefinition), events: make(map[string]eventDefinition)}
	for _, extension := range descriptor.GetExtensions() {
		schema, err := ResolveExtensionSchema(extension.Name, extension.SchemaJson)
		if err != nil {
			return nil, err
		}
		d.extensions[definitionKey{extension.Name, extension.Version}] = extensionDefinition{schema: schema, inbound: extension.Inbound, outbound: extension.Outbound}
	}

	// 2. 再补齐事件校验用的规则。Core 用这些规则区分会话事件和账号事件。
	// 两类规则都能解析后，才把这一份声明快照返回给调用方。
	for _, event := range descriptor.GetEvents() {
		schema, err := ResolveExtensionSchema(event.Name, event.SchemaJson)
		if err != nil {
			return nil, err
		}
		d.events[event.Name] = eventDefinition{scope: event.Scope, version: event.Version, schema: schema}
	}
	return d, nil
}

// WalkChain 按标准片段和同一扩展 Schema 交接资源，原地保存转换后的原生 JSON。
func (d *Definitions) WalkChain(chain *pb.MessageChain, target *pb.Target, visit ResourceVisitor) error {
	return d.walkChain(chain, target, visit, false)
}

// walkChain 按序访问非 nil 链的资源并原地回写已转换的扩展 PayloadJson；失败时保留此前的改动。
// attached 跳过合成外壳的 Chain 回调，仍按完整规则访问内部链。
func (d *Definitions) walkChain(chain *pb.MessageChain, target *pb.Target, visit ResourceVisitor, attached bool) error {
	if chain == nil {
		return nil
	}

	// 1. 按片段顺序处理标准资源、内部链和扩展，失败时停止后续交接。
	for index, segment := range chain.GetSegments() {
		var source *pb.MediaSource
		switch s := segment.GetData().(type) {
		case *pb.Segment_Image:
			source = s.Image.GetSource()
		case *pb.Segment_Video:
			source = s.Video.GetSource()
		case *pb.Segment_Voice:
			source = s.Voice.GetSource()
		case *pb.Segment_File:
			source = s.File.GetSource()
		}
		if source != nil && visit.Media != nil {
			if err := visit.Media(source); err != nil {
				return fmt.Errorf("segment[%d] media: %w", index, err)
			}
		}

		if reference := segment.GetReference(); reference != nil {
			if visit.Reference != nil {
				if err := visit.Reference(reference, target); err != nil {
					return err
				}
			}
			next := target
			if reference.Target != nil {
				next = reference.Target
			}
			snapshot := visit
			if snapshot.direction == outboundSegment {
				// 引用的是已收到的消息快照，不是当前发送的原生载荷。
				snapshot.direction = inboundSegment
			}
			if err := d.WalkChain(reference.GetSnapshot().GetChain(), next, snapshot); err != nil {
				return err
			}
		}

		if buttons := segment.GetButtons(); buttons != nil && visit.Buttons != nil {
			if err := visit.Buttons(buttons); err != nil {
				return err
			}
		}

		for _, item := range segment.GetForward().GetItems() {
			if err := d.WalkChain(item.GetChain(), target, visit); err != nil {
				return err
			}
		}

		if extension := segment.GetExtension(); extension != nil {
			if d == nil {
				continue
			}
			if extension.AdapterId != d.adapterID {
				return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("undeclared adapter extension %q", extension.Name)}
			}
			definition, ok := d.extensions[definitionKey{extension.Name, extension.Version}]
			if !ok {
				return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("undeclared adapter extension %q version %d", extension.Name, extension.Version)}
			}
			if visit.direction == inboundSegment && !definition.inbound {
				return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("adapter extension %q is send-only", extension.Name)}
			}
			if visit.direction == outboundSegment && !definition.outbound {
				return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("adapter extension %q is receive-only", extension.Name)}
			}
			if visit.Extension != nil {
				if err := visit.Extension(extension, target); err != nil {
					return err
				}
			}
			raw, err := d.rewrite(definition.schema, extension.PayloadJson, target, visit)
			if err != nil {
				return fmt.Errorf("extension %q: %w", extension.Name, err)
			}
			extension.PayloadJson = raw
		}
	}

	// 2. 内部资源全部成功后调用后序 Chain 访问器；附着资源的合成外壳跳过此回调。
	if !attached && visit.Chain != nil {
		if err := visit.Chain(chain, target); err != nil {
			return err
		}
	}
	return nil
}

// CheckFormats 按冻结描述校验所有内部链以及扩展资源的来源和按钮标签策略。
func (d *Definitions) CheckFormats(chain *pb.MessageChain, target *pb.Target, description *pb.MessageDescription, prepared bool) error {
	// Core 可能已经把媒体来源换成供 Adapter 读取的令牌。
	// prepared 为 true 时，按交给 Adapter 的格式校验，不再拿令牌匹配原始媒体来源。
	check := DeclaredFormats
	if prepared {
		check = AdapterFormats
	}

	extensions := slices.Concat(description.GetFormats(), description.GetExtensions())

	// 媒体来源和按钮长度限制只取自同名、同版本的格式。
	// 扩展内嵌的资源也要通过检查，不能因为包在 JSON 里而跳过。
	return d.WalkChain(chain, target, ResourceVisitor{
		direction: outboundSegment,
		Chain: func(chain *pb.MessageChain, _ *pb.Target) error {
			if safe := check(description, chain); safe != nil {
				return safe
			}
			return nil
		},
		Extension: func(extension *pb.ExtensionSegment, target *pb.Target) error {
			for _, format := range extensions {
				if format.Name != extension.Name || format.Version != extension.Version {
					continue
				}

				if format.Status == pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED {
					return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("adapter instance declares message format %q unsupported", format.Name)}
				}
				if len(format.Sources) == 0 && format.ButtonLabelLimit == nil {
					return nil
				}

				_, err := d.rewrite(d.extensions[definitionKey{extension.Name, extension.Version}].schema, extension.PayloadJson, target, ResourceVisitor{
					Media: func(source *pb.MediaSource) error {
						if safe := formatSource(format, source, prepared); safe != nil {
							return safe
						}
						return nil
					},
					Buttons: func(buttons *pb.ButtonsSegment) error {
						for _, row := range buttons.GetRows() {
							for _, button := range row.GetButtons() {
								if exceedsTextLimit(button.GetLabel(), format.ButtonLabelLimit) {
									return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "button label exceeds text limit"}
								}
							}
						}
						return nil
					},
				})
				return err
			}
			return nil
		},
	})
}

// NeedsPreparation 检查标准和扩展内部资源，供签发前预检与实际分发复用。
func (d *Definitions) NeedsPreparation(chain *pb.MessageChain, target *pb.Target) (bool, error) {
	needed := false
	err := d.WalkChain(chain, target, ResourceVisitor{Media: func(source *pb.MediaSource) error { needed = needed || isManagedSource(source); return nil }, Buttons: func(*pb.ButtonsSegment) error { needed = true; return nil }})
	return needed, err
}

// CheckExtension 按名称和版本查找扩展的声明，再校验消息的 JSON 内容。
// 找不到对应版本，或这个版本只支持接收时，返回 UNSUPPORTED。
// 校验通过不表示消息已经发送。
func (d *Definitions) CheckExtension(name string, version uint32, raw string) error {
	if d == nil {
		return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "adapter extension is not declared"}
	}
	definition, ok := d.extensions[definitionKey{name, version}]
	if !ok || !definition.outbound {
		return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "adapter extension is not declared for sending"}
	}
	return ExtensionPayload(definition.schema, raw)
}

// rewrite 为每个原生资源建立协议视图，成功后只向 JSON 写回访问器实际改动的字段。
func (d *Definitions) rewrite(schema *ExtensionSchema, raw string, target *pb.Target, visit ResourceVisitor) (string, error) {
	return schema.RewriteResources(raw, func(resource native.Resource, raw json.RawMessage) (json.RawMessage, error) {
		switch resource.Type {
		case native.ResourceMedia:
			var source native.MediaSource
			if err := json.Unmarshal(raw, &source); err != nil {
				return nil, err
			}
			media, err := native.EncodeMedia(source)
			if err != nil {
				return nil, err
			}
			if visit.Media == nil {
				return raw, nil
			}
			before := native.DecodeMedia(media)
			if err := visit.Media(media); err != nil {
				return nil, err
			}
			return rewriteProjection(raw, before, native.DecodeMedia(media))
		case native.ResourceReference, native.ResourceButtons, native.ResourceChain:
			// 1. 将单个附着资源或完整原生链投影成可校验的协议结构。
			var chain native.Chain
			switch resource.Type {
			case native.ResourceReference:
				var value native.ReferenceSegment
				if err := json.Unmarshal(raw, &value); err != nil {
					return nil, err
				}
				chain = native.Chain{value}
			case native.ResourceButtons:
				var value native.ButtonsSegment
				if err := json.Unmarshal(raw, &value); err != nil {
					return nil, err
				}
				chain = native.Chain{value}
			case native.ResourceChain:
				if err := json.Unmarshal(raw, &chain); err != nil {
					return nil, err
				}
			}
			converted, err := native.EncodeChain(chain, target, false)
			if err != nil {
				return nil, err
			}
			before := native.DecodeChain(converted, target)

			// 2. 附着资源只跳过合成外壳的整链校验；内部链继续使用完整访问器。
			if err := d.walkChain(converted, target, visit, resource.Type != native.ResourceChain); err != nil {
				return nil, err
			}

			// 3. 只合并协议视图中的变化，保留原生时间、时长和其他未改字段。
			after := native.DecodeChain(converted, target)
			if resource.Type == native.ResourceChain {
				return rewriteProjection(raw, before, after)
			}
			return rewriteProjection(raw, before[0], after[0])
		}
		return nil, fmt.Errorf("unknown resource type %q", resource.Type)
	})
}

// rewriteProjection 比较同一原生值的前后协议投影，只将差异合并进原始 JSON。
func rewriteProjection(raw json.RawMessage, before, after any) (json.RawMessage, error) {
	base, err := json.Marshal(before)
	if err != nil {
		return nil, err
	}
	changed, err := json.Marshal(after)
	if err != nil {
		return nil, err
	}
	return applyResourceChanges(raw, base, changed)
}

// applyResourceChanges 保留未变化的原始字段；等长容器按原位置继续合并，其他变化替换整个值。
func applyResourceChanges(raw, before, after json.RawMessage) (json.RawMessage, error) {
	if bytes.Equal(before, after) {
		return raw, nil
	}

	switch {
	case raw[0] == '{' && before[0] == '{' && after[0] == '{':
		var original, base, changed map[string]json.RawMessage
		for _, entry := range []struct {
			raw json.RawMessage
			dst *map[string]json.RawMessage
		}{{raw, &original}, {before, &base}, {after, &changed}} {
			if err := json.Unmarshal(entry.raw, entry.dst); err != nil {
				return nil, err
			}
		}

		// 只有字段在转换前存在、转换后消失，才从原始 JSON 删除它。
		// 转换没有读过的字段继续保留。
		for name := range base {
			if _, exists := changed[name]; !exists {
				delete(original, name)
			}
		}

		for name, next := range changed {
			prior, exists := base[name]
			if bytes.Equal(prior, next) {
				continue
			}
			if current, hasRaw := original[name]; exists && hasRaw {
				var err error
				next, err = applyResourceChanges(current, prior, next)
				if err != nil {
					return nil, err
				}
			}
			original[name] = next
		}
		return json.Marshal(original)
	case raw[0] == '[' && before[0] == '[' && after[0] == '[':
		var original, base, changed []json.RawMessage
		for _, entry := range []struct {
			raw json.RawMessage
			dst *[]json.RawMessage
		}{{raw, &original}, {before, &base}, {after, &changed}} {
			if err := json.Unmarshal(entry.raw, entry.dst); err != nil {
				return nil, err
			}
		}

		// 原始数组、转换前数组和转换后数组等长时，才能逐项更新。
		// 长度不同时，用转换后的完整数组替换。
		if len(original) == len(base) && len(base) == len(changed) {
			for i, next := range changed {
				var err error
				original[i], err = applyResourceChanges(original[i], base[i], next)
				if err != nil {
					return nil, err
				}
			}
			return json.Marshal(original)
		}
	}
	return after, nil
}

// WalkEvent 用注册时的规则检查入站事件，并把回调转换过的资源写回事件。
// 会话事件必须带会话目标；账号事件不能带会话目标。
// 中途出错不会撤销已经执行的回调。调用方收到错误后不能继续投递这个事件。
func (d *Definitions) WalkEvent(ev *pb.Event, visit ResourceVisitor) error {
	visit.direction = inboundSegment
	payload := ev.GetEventPayload()
	if !IsEventType(ev.GetEventType()) && payload.GetAdapterEvent() == nil {
		return fmt.Errorf("adapter event %q requires adapter event payload", ev.GetEventType())
	}
	for _, chain := range []*pb.MessageChain{ev.GetMessage().GetChain(), payload.GetMessageCreated().GetChain(), payload.GetMessageEdited().GetChain(), payload.GetMessageEdited().GetOldChain()} {
		if err := d.WalkChain(chain, ev.GetTarget(), visit); err != nil {
			return err
		}
	}
	if extension := payload.GetAdapterEvent(); extension != nil {
		if d == nil {
			return fmt.Errorf("undeclared adapter event %q", ev.GetEventType())
		}
		definition, ok := d.events[ev.EventType]
		if !ok || definition.version != extension.Version {
			return fmt.Errorf("undeclared adapter event %q version %d", ev.EventType, extension.Version)
		}
		if (definition.scope == pb.EventScope_EVENT_SCOPE_CHAT) != (ev.Target != nil) {
			return fmt.Errorf("adapter event %q does not match its declared scope", ev.EventType)
		}
		raw, err := d.rewrite(definition.schema, extension.PayloadJson, ev.GetTarget(), visit)
		if err != nil {
			return err
		}
		extension.PayloadJson = raw
	}
	return nil
}

// ValidateIncoming 复用标准入站链与快照规则校验所有扩展内部资源。
func (d *Definitions) ValidateIncoming(ev *pb.Event) error {
	return d.WalkEvent(ev, ResourceVisitor{
		Chain: func(chain *pb.MessageChain, target *pb.Target) error {
			if err := IncomingChain(chain); err != nil {
				return err
			}
			return IncomingSnapshots(chain, target)
		},
		Media: func(source *pb.MediaSource) error {
			return IncomingChain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Image{Image: &pb.ImageSegment{Source: source}}}}})
		},
		Reference: func(reference *pb.ReferenceSegment, target *pb.Target) error {
			chain := &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "resource"}}}, {Data: &pb.Segment_Reference{Reference: reference}}}}
			if err := IncomingChain(chain); err != nil {
				return err
			}
			return IncomingSnapshots(chain, target)
		},
		Buttons: func(buttons *pb.ButtonsSegment) error {
			return IncomingChain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "resource"}}}, {Data: &pb.Segment_Buttons{Buttons: buttons}}}})
		},
	})
}
