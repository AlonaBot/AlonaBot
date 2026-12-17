package adapter

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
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

	// 3. Derive capabilities from registered interfaces and formats, and report inconsistent limits.
	failures = append(failures, b.deriveStandardCapabilities(d, instance)...)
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

// deriveStandardCapabilities sets b.operations, fills missing text limits in d.Formats and adds inferred capabilities to d.Capabilities.
// d must be non-nil. It completes derivation and returns all explicit declaration conflicts.
func (b *boundAdapter[I]) deriveStandardCapabilities(d *Descriptor, instance reflect.Type) []error {
	// 1. Derive supported operations and capabilities from the instance methods and formats, then compare them with explicit declarations.
	b.operations = map[string]bool{
		adapterops.SendRPC:         true,
		adapterops.CheckMessageRPC: true,
		adapterops.EditRPC:         instance.Implements(reflect.TypeFor[Editor]()),
		adapterops.DeleteRPC:       instance.Implements(reflect.TypeFor[Deleter]()),
		adapterops.MediaReadRPC:    instance.Implements(reflect.TypeFor[PlatformFileReader]()),
		adapterops.NodesRPC:        instance.Implements(reflect.TypeFor[NodesReader]()),
		adapterops.SyncRPC:         instance.Implements(reflect.TypeFor[CommandSynchronizer]()),
		adapterops.MenuRPC:         instance.Implements(reflect.TypeFor[CommandMenuController]()),
	}
	derived := map[string]bool{
		adapterops.SendCapability: slices.ContainsFunc(d.Extensions, ExtensionDeclaration.Outbound),
	}
	for _, operation := range adapterops.All() {
		if operation.Capability != "" {
			derived[operation.Capability] = derived[operation.Capability] || b.operations[operation.RPC]
		}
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
			derived[adapterops.SendCapability] = derived[adapterops.SendCapability] || supported
		}
	}

	explicit := make(map[string]bool, len(d.Capabilities))
	var failures []error
	var legacyText, textPolicy *message.TextLimit
	for _, capability := range d.Capabilities {
		explicit[capability.Name] = true
		if supported, reserved := derived[capability.Name]; reserved && (capability.Supported != supported || capability.Version != adapterops.Version) {
			failures = append(failures, fmt.Errorf("capability %q conflicts with registered version 1 support (%t)", capability.Name, supported))
		}
		if capability.Name == adapterops.SendCapability {
			legacyText = capability.TextLimit
		}
	}

	// 2. Reconcile the message.send text limit with the standard text format policy. Report a conflict if both limits exist and differ.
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
			if d.Capabilities[i].Name == adapterops.SendCapability {
				d.Capabilities[i].TextLimit = textPolicy
			}
		}
	}

	// 3. Append supported capabilities that were not declared explicitly, ordered by name.
	names := make([]string, 0, len(derived))
	for name, supported := range derived {
		if supported && !explicit[name] {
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
	return failures
}
