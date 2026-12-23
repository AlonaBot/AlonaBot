package adapter

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/command/menu"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// bindStandard prepares a standalone send operation that retains the concrete segment type expected by send.
func bindStandard[I Instance, S message.Segment](send func(I, context.Context, string, S) (*message.SendResult, *errcode.Error)) func(message.Segment) sendSegment[I] {
	return func(segment message.Segment) sendSegment[I] {
		return func(i I, ctx context.Context, to string) (*message.SendResult, *errcode.Error) {
			return send(i, ctx, to, segment.(S))
		}
	}
}

// standardFormats derives d.Formats, d.Capabilities, b.standards and b.operations from the instance method set and standard format policies.
// d must be non-nil. It retains derived declarations when errors are returned so Freeze can report all failures together.
func (b *boundAdapter[I]) standardFormats(d *Descriptor, policies map[message.FormatKey]FormatPolicy, instance reflect.Type) error {
	// 1. Collect errors for policy keys that do not identify a version 1 standard format.
	known := make(map[message.FormatKey]bool)
	for _, format := range message.StandardFormats() {
		known[message.FormatKey{Name: format.Name, Version: format.Version}] = true
	}
	var failures []error
	for key := range policies {
		if !known[key] {
			failures = append(failures, fmt.Errorf("unsupported format policy %q version %d: expected a version 1 standard format", key.Name, key.Version))
		}
	}

	// 2. Infer standalone support from typed sender methods. An explicit
	// policy can enable formats implemented by a planner or whole-chain
	// sender without adding unused standalone methods. Standalone Markdown
	// also needs a TextSender for its rendered output.
	b.bindStandardSenders(instance)

	for _, standard := range message.StandardFormats() {
		key := message.FormatKey{Name: standard.Name, Version: standard.Version}
		_, supported := b.standards[key]
		policy, declared := policies[key]
		if b.chain && declared {
			supported = true
		}
		if key == message.StandardMarkdown.Key() && declared && instance.Implements(reflect.TypeFor[TextSender]()) {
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

	// 3. Derive capabilities from registered interfaces and formats.
	b.deriveStandardCapabilities(d, instance)
	return errors.Join(failures...)
}

// bindStandardSenders registers the standalone send methods implemented by instance in b.standards. Other registry fields are unchanged.
func (b *boundAdapter[I]) bindStandardSenders(instance reflect.Type) {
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
}

// deriveStandardCapabilities derives operations and capabilities from methods and formats.
func (b *boundAdapter[I]) deriveStandardCapabilities(d *Descriptor, instance reflect.Type) {
	// 1. Derive supported operations and capabilities from the instance methods and formats.
	b.operations = map[string]bool{
		adapterops.SendRPC:         true,
		adapterops.CheckMessageRPC: true,
		adapterops.EditRPC:         instance.Implements(reflect.TypeFor[Editor]()),
		adapterops.DeleteRPC:       instance.Implements(reflect.TypeFor[Deleter]()),
		adapterops.MediaReadRPC:    instance.Implements(reflect.TypeFor[PlatformFileReader]()),
		adapterops.NodesRPC:        instance.Implements(reflect.TypeFor[NodesReader]()),
		adapterops.SyncRPC:         instance.Implements(reflect.TypeFor[menu.Synchronizer]()),
		adapterops.MenuRPC:         instance.Implements(reflect.TypeFor[menu.Controller]()),
	}
	derived := map[string]bool{
		adapterops.SendCapability: slices.ContainsFunc(d.Extensions, ExtensionDeclaration.Outbound),
	}
	for _, operation := range adapterops.All() {
		if operation.Capability != "" {
			derived[operation.Capability] = derived[operation.Capability] || b.operations[operation.RPC]
		}
	}
	var textPolicy *message.TextLimit
	for _, format := range d.Formats {
		supported := format.Status == message.SupportSupported
		switch format.Name {
		case string(message.StandardText):
			derived["message.text"] = supported
			textPolicy = format.TextLimit
		}
		name := validate.FormatCapability(format.Name)
		derived[name] = derived[name] || supported
		if format.Name != string(message.StandardQuote) && format.Name != string(message.StandardButtons) {
			derived[adapterops.SendCapability] = derived[adapterops.SendCapability] || supported
		}
	}

	// 2. Publish supported capabilities in stable order.
	names := make([]string, 0, len(derived))
	for name, supported := range derived {
		if supported {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		capability := message.Capability{Name: name, Version: adapterops.Version, Supported: true}
		if name == adapterops.SendCapability {
			capability.TextLimit = textPolicy
		}
		d.Capabilities = append(d.Capabilities, capability)
	}
}
