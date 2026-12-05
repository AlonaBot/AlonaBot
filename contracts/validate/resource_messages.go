package validate

import (
	"encoding/json"
	"fmt"
	native "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

type definitionKey struct {
	name    string
	version uint32
}
type eventDefinition struct {
	version uint32
	schema  *ExtensionSchema
}

// Definitions 持有接收 Session 的不可变扩展定义；事件队列仅保存此快照的引用。
type Definitions struct {
	adapterID  string
	extensions map[definitionKey]*ExtensionSchema
	events     map[string]eventDefinition
}

// ResourceVisitor 交接原生资源节点；Chain 在每条标准或扩展内部链的资源处理完成后执行。
type ResourceVisitor struct {
	Chain     func(*pb.MessageChain, *pb.Target) error
	Media     func(*pb.MediaSource) error
	Reference func(*pb.ReferenceSegment, *pb.Target) error
	Buttons   func(*pb.ButtonsSegment) error
	Extension func(*pb.ExtensionSegment, *pb.Target) error
}

// CompileDefinitions 从同一注册描述编译扩展格式与扩展事件。
func CompileDefinitions(descriptor *pb.AdapterDescriptor) (*Definitions, error) {
	d := &Definitions{adapterID: descriptor.GetAdapterId(), extensions: make(map[definitionKey]*ExtensionSchema), events: make(map[string]eventDefinition)}
	for _, extension := range descriptor.GetExtensions() {
		schema, err := ResolveExtensionSchema(extension.Name, extension.SchemaJson)
		if err != nil {
			return nil, err
		}
		d.extensions[definitionKey{extension.Name, extension.Version}] = schema
	}
	for _, event := range descriptor.GetEvents() {
		schema, err := ResolveExtensionSchema(event.Name, event.SchemaJson)
		if err != nil {
			return nil, err
		}
		d.events[event.Name] = eventDefinition{event.Version, schema}
	}
	return d, nil
}

// WalkChain 按标准片段和同一扩展 Schema 交接资源，原地保存转换后的原生 JSON。
func (d *Definitions) WalkChain(chain *pb.MessageChain, target *pb.Target, visit ResourceVisitor) error {
	return d.walkChain(chain, target, visit, false)
}

func (d *Definitions) walkChain(chain *pb.MessageChain, target *pb.Target, visit ResourceVisitor, attached bool) error {
	if chain == nil {
		return nil
	}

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
			if err := d.WalkChain(reference.GetSnapshot().GetChain(), next, visit); err != nil {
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
				return fmt.Errorf("undeclared adapter extension %q", extension.Name)
			}
			schema := d.extensions[definitionKey{extension.Name, extension.Version}]
			if schema == nil {
				return fmt.Errorf("undeclared adapter extension %q version %d", extension.Name, extension.Version)
			}
			if visit.Extension != nil {
				if err := visit.Extension(extension, target); err != nil {
					return err
				}
			}
			raw, err := d.rewrite(schema, extension.PayloadJson, target, visit)
			if err != nil {
				return fmt.Errorf("extension %q: %w", extension.Name, err)
			}
			extension.PayloadJson = raw
		}
	}
	if !attached && visit.Chain != nil {
		if err := visit.Chain(chain, target); err != nil {
			return err
		}
	}
	return nil
}

// CheckFormats 按冻结描述校验所有内部链以及扩展资源的来源和按钮标签策略。
func (d *Definitions) CheckFormats(chain *pb.MessageChain, target *pb.Target, description *pb.MessageDescription, prepared bool) error {
	check := DeclaredFormats
	if prepared {
		check = AdapterFormats
	}
	return d.WalkChain(chain, target, ResourceVisitor{
		Chain: func(chain *pb.MessageChain, _ *pb.Target) error {
			if safe := check(description, chain); safe != nil {
				return safe
			}
			return nil
		},
		Extension: func(extension *pb.ExtensionSegment, target *pb.Target) error {
			for _, format := range description.GetFormats() {
				if format.Name != extension.Name || format.Version != extension.Version {
					continue
				}
				if format.Status == pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED {
					return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("adapter instance declares message format %q unsupported", format.Name)}
				}
				if len(format.Sources) == 0 && format.ButtonLabelLimit == nil {
					return nil
				}
				_, err := d.rewrite(d.extensions[definitionKey{extension.Name, extension.Version}], extension.PayloadJson, target, ResourceVisitor{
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

// CheckExtension 使用此冻结快照校验指定格式及其完整载荷。
func (d *Definitions) CheckExtension(name string, version uint32, raw string) error {
	if d == nil || d.extensions[definitionKey{name, version}] == nil {
		return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "adapter extension is not declared"}
	}
	return ExtensionPayload(d.extensions[definitionKey{name, version}], raw)
}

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
			if visit.Media != nil {
				if err := visit.Media(media); err != nil {
					return nil, err
				}
			}
			return json.Marshal(native.DecodeMedia(media))
		case native.ResourceReference, native.ResourceButtons, native.ResourceChain:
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
			// 附着资源只跳过合成外壳的整链校验，引用快照等内部链继续使用完整访问器。
			if err := d.walkChain(converted, target, visit, resource.Type != native.ResourceChain); err != nil {
				return nil, err
			}
			result := native.DecodeChain(converted, target)
			if resource.Type == native.ResourceChain {
				return json.Marshal(result)
			}
			return json.Marshal(result[0])
		}
		return nil, fmt.Errorf("unknown resource type %q", resource.Type)
	})
}

// WalkEvent 校验并改写标准事件与扩展事件的全部资源，始终使用此接收快照。
func (d *Definitions) WalkEvent(ev *pb.Event, visit ResourceVisitor) error {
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
