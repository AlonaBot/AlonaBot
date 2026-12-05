package adapter

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// bindStandard 预备一个单段操作，保留发送方法的片段类型。
func bindStandard[I Instance, S message.Segment](send func(I, context.Context, string, S) (*message.SendResult, *errcode.Error)) func(message.Segment) sendSegment[I] {
	return func(segment message.Segment) sendSegment[I] {
		return func(i I, ctx context.Context, to string) (*message.SendResult, *errcode.Error) {
			return send(i, ctx, to, segment.(S))
		}
	}
}

func (b *boundAdapter[I]) standardFormats(d *Descriptor, policies map[message.FormatKey]FormatPolicy, instance reflect.Type) error {
	// 1. 独立格式从实例方法集推导，Markdown 和附着格式另外要求显式声明。
	if instance.Implements(reflect.TypeFor[TextSender]()) {
		b.standards[message.StandardText.Key()] = bindStandard(func(i I, ctx context.Context, to string, s message.TextSegment) (*message.SendResult, *errcode.Error) {
			return any(i).(TextSender).SendText(ctx, to, s)
		})
	}
	if instance.Implements(reflect.TypeFor[MentionSender]()) {
		b.standards[message.StandardMention.Key()] = bindStandard(func(i I, ctx context.Context, to string, s message.MentionSegment) (*message.SendResult, *errcode.Error) {
			return any(i).(MentionSender).SendMention(ctx, to, s)
		})
	}
	if instance.Implements(reflect.TypeFor[ImageSender]()) {
		b.standards[message.StandardImage.Key()] = bindStandard(func(i I, ctx context.Context, to string, s message.ImageSegment) (*message.SendResult, *errcode.Error) {
			return any(i).(ImageSender).SendImage(ctx, to, s)
		})
	}
	if instance.Implements(reflect.TypeFor[VideoSender]()) {
		b.standards[message.StandardVideo.Key()] = bindStandard(func(i I, ctx context.Context, to string, s message.VideoSegment) (*message.SendResult, *errcode.Error) {
			return any(i).(VideoSender).SendVideo(ctx, to, s)
		})
	}
	if instance.Implements(reflect.TypeFor[VoiceSender]()) {
		b.standards[message.StandardVoice.Key()] = bindStandard(func(i I, ctx context.Context, to string, s message.VoiceSegment) (*message.SendResult, *errcode.Error) {
			return any(i).(VoiceSender).SendVoice(ctx, to, s)
		})
	}
	if instance.Implements(reflect.TypeFor[FileSender]()) {
		b.standards[message.StandardFile.Key()] = bindStandard(func(i I, ctx context.Context, to string, s message.FileSegment) (*message.SendResult, *errcode.Error) {
			return any(i).(FileSender).SendFile(ctx, to, s)
		})
	}
	if instance.Implements(reflect.TypeFor[ForwardSender]()) {
		b.standards[message.StandardForward.Key()] = bindStandard(func(i I, ctx context.Context, to string, s message.ForwardSegment) (*message.SendResult, *errcode.Error) {
			return any(i).(ForwardSender).SendForward(ctx, to, s)
		})
	}
	for _, standard := range message.StandardFormats() {
		key := message.FormatKey{Name: standard.Name, Version: standard.Version}
		_, supported := b.standards[key]
		policy, declared := policies[key]
		if key == message.StandardMarkdown.Key() && declared && instance.Implements(reflect.TypeFor[TextSender]()) {
			supported = true
		}
		if (key == message.StandardQuote.Key() || key == message.StandardButtons.Key()) && declared && b.chain {
			supported = true
		}
		standard.Status = message.SupportUnsupported
		if supported {
			standard.Status = message.SupportSupported
		}
		standard.Sources = policy.Sources
		standard.TextLimit = policy.TextLimit
		standard.ButtonLabelLimit = policy.ButtonLabelLimit
		d.Formats = append(d.Formats, standard)
	}

	// 2. 派生能力以方法集和格式为准，显式声明只补充额外能力和兼容的文本限额。
	derived := map[string]bool{
		"message.send":       len(d.Extensions) > 0,
		"message.edit":       instance.Implements(reflect.TypeFor[Editor]()),
		"message.delete":     instance.Implements(reflect.TypeFor[Deleter]()),
		"media.read":         instance.Implements(reflect.TypeFor[MediaSource]()),
		"message.read_nodes": instance.Implements(reflect.TypeFor[NodesReader]()),
		"commands.sync":      instance.Implements(reflect.TypeFor[CommandSynchronizer]()) || instance.Implements(reflect.TypeFor[CommandMenuController]()),
	}
	for _, format := range d.Formats {
		supported := format.Status == message.SupportSupported
		switch format.Name {
		case string(message.StandardText):
			derived["message.text"] = supported
		}
		name := validate.FormatCapability(format.Name)
		derived[name] = derived[name] || supported
		if format.Name != string(message.StandardQuote) && format.Name != string(message.StandardButtons) {
			derived["message.send"] = derived["message.send"] || supported
		}
	}
	var failures []error
	explicit := make(map[string]bool, len(d.Capabilities))
	var legacyText, textPolicy *message.TextLimit
	for _, capability := range d.Capabilities {
		explicit[capability.Name] = true
		if supported, reserved := derived[capability.Name]; reserved && (capability.Supported != supported || capability.Version != 1) {
			failures = append(failures, fmt.Errorf("capability %q conflicts with registered version 1 support (%t)", capability.Name, supported))
		}
		if capability.Name == "message.send" {
			legacyText = capability.TextLimit
		}
	}
	for i := range d.Formats {
		if d.Formats[i].Name == string(message.StandardText) {
			textPolicy = d.Formats[i].TextLimit
		}
	}
	for i := range d.Formats {
		format := &d.Formats[i]
		switch format.Name {
		case string(message.StandardText), string(message.StandardMarkdown):
		default:
			continue
		}
		if format.TextLimit == nil {
			format.TextLimit = legacyText
		}
	}
	if legacyText != nil && textPolicy != nil && *legacyText != *textPolicy {
		failures = append(failures, fmt.Errorf("message.send text limit conflicts with text format policy"))
	}
	if textPolicy != nil && legacyText == nil {
		for i := range d.Capabilities {
			if d.Capabilities[i].Name == "message.send" {
				d.Capabilities[i].TextLimit = textPolicy
			}
		}
	}
	names := make([]string, 0, len(derived))
	for name, supported := range derived {
		if supported && !explicit[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		capability := message.Capability{Name: name, Version: 1, Supported: true}
		if name == "message.send" {
			capability.TextLimit = textPolicy
		}
		d.Capabilities = append(d.Capabilities, capability)
	}
	return errors.Join(failures...)
}
