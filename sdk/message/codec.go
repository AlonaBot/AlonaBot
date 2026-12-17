package message

import (
	"fmt"
)

// CodecBinding shares a typed definition across the adapter registry and a
// codec for native segments of type N. Inbound support comes from decoders,
// outbound support from an encoder. Adding a decoder returns a new binding
// without modifying the receiver.
type CodecBinding[T, N any] struct {
	definition Definition[T]
	encoder    func(T) ([]N, error)
	decoders   []nativeDecoder[T, N]
	err        error
}

type nativeDecoder[T, N any] struct {
	key    string
	decode func(N) ([]T, error)
}

// Encode binds conversion of a typed extension payload into zero or more native segments.
//
//	faceEncoder := face.Encode(encodeFace)
//
// encode receives a decoded T, not the original extension envelope. An empty
// result emits no native segment. A nil encoder fails when the binding is
// registered.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter#platform-specific-events-and-segments
func (d Definition[T]) Encode[N any](encode func(T) ([]N, error)) CodecBinding[T, N] {
	b := CodecBinding[T, N]{definition: d, encoder: encode}
	if encode == nil {
		b.err = fmt.Errorf("extension %q requires an encoder", d.key.Name)
	}
	return b
}

// DecodeFrom binds one native discriminant to zero or more extension payloads.
//
//	cardDecoder := card.DecodeFrom("card", decodeCard)
//
// key is the discriminator returned by [NewCodec]. The decoder may return
// several payloads for the same input, or none to omit that input. An empty
// key or nil decoder fails registration.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter#platform-specific-events-and-segments
func (d Definition[T]) DecodeFrom[N any](key string, decode func(N) ([]T, error)) CodecBinding[T, N] {
	return CodecBinding[T, N]{definition: d}.DecodeFrom(key, decode)
}

// DecodeFrom appends a native decoder to this binding without changing earlier copies.
//
//	faceTransport := face.Encode(encodeFace).DecodeFrom("face", decodeFace)
//
// key must be nonempty and distinct from this binding's other keys. A nil
// decoder or conflicting key is rejected on registration, not on this call.
func (b CodecBinding[T, N]) DecodeFrom(key string, decode func(N) ([]T, error)) CodecBinding[T, N] {
	b.decoders = append(append([]nativeDecoder[T, N](nil), b.decoders...), nativeDecoder[T, N]{key, decode})
	return b
}

// isMessageRegistration restricts registrations to SDK-produced codec bindings.
func (b CodecBinding[T, N]) isMessageRegistration() {}

// MessageRegistration validates the binding and describes it for the SDK
// registry without installing any callbacks in a codec.
func (b CodecBinding[T, N]) MessageRegistration() (FormatBinding, error) {
	if b.err != nil {
		return FormatBinding{}, b.err
	}
	seen := make(map[string]bool, len(b.decoders))
	for _, declaration := range b.decoders {
		if declaration.key == "" || declaration.decode == nil || seen[declaration.key] {
			return FormatBinding{}, fmt.Errorf("extension %q has an invalid or duplicate native key %q", b.definition.key.Name, declaration.key)
		}
		seen[declaration.key] = true
	}
	return b.definition.Directions(len(b.decoders) > 0, b.encoder != nil).MessageRegistration()
}

// NativeBinding erases the payload type while keeping the native segment type.
type NativeBinding[N any] interface {
	Registration
	addTo(*Codec[N], FormatBinding) error
}

// addTo installs the encoder for this format version and the decoders for
// each native key. If a decoder conflicts with an earlier one, some callbacks
// may already have been installed. Use a new codec that callers cannot see
// yet, and discard it if registration fails.
func (b CodecBinding[T, N]) addTo(c *Codec[N], registration FormatBinding) error {
	// 1. Register the encoder for this format name and version.
	key := FormatKey{Name: registration.Format.Name, Version: registration.Format.Version}
	if b.encoder != nil {
		if c.encoders[key] != nil {
			return fmt.Errorf("duplicate native encoder for extension %q version %d", key.Name, key.Version)
		}
		c.encoders[key] = func(s Segment) ([]N, error) {
			payload, err := b.definition.Decode(s)
			if err != nil {
				return nil, err
			}
			return b.encoder(payload)
		}
	}

	// 2. Register each decoder by the key read from the platform segment.
	// Its outputs all use this binding's extension format.
	for _, decl := range b.decoders {
		if c.decoders[decl.key] != nil {
			return fmt.Errorf("duplicate native decoder %q", decl.key)
		}
		c.decoders[decl.key] = func(native N) (Chain, error) {
			values, err := decl.decode(native)
			if err != nil {
				return nil, err
			}
			chain := make(Chain, 0, len(values))
			for _, value := range values {
				chain = append(chain, b.definition.Segment(value))
			}
			return chain, nil
		}
	}
	return nil
}

// IndexedSegment keeps a converted segment and its zero-based input index.
// If input 2 produces two segments, both have Index 2. If input 3 is skipped,
// the next input still has Index 4.
type IndexedSegment[S any] struct {
	Index   int
	Segment S
}

// Codec converts between a platform's native message segments and SDK
// segments. Registration and configuration mutate the codec and must finish
// before concurrent use. The caller supplies concurrency-safe conversion
// callbacks if it shares a configured codec across goroutines.
//
// A codec does not grant access to media, references, or buttons; Core still
// validates those resources when the message enters or leaves the adapter.
type Codec[N any] struct {
	key      func(N) string
	decoders map[string]func(N) (Chain, error)
	encoders map[FormatKey]func(Segment) ([]N, error)
	unknown  func(N) (Chain, error)
	standard func(Segment) ([]N, error)
}

// NewCodec selects how the platform identifies each native segment.
//
//	codec := message.NewCodec(func(segment Native) string { return segment.Type })
//
// key returns a native discriminator, not an SDK extension name. Supply a
// non-nil function before attempting to register or decode any native inputs.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter#platform-specific-events-and-segments
func NewCodec[N any](key func(N) string) *Codec[N] {
	return &Codec[N]{key: key, decoders: make(map[string]func(N) (Chain, error)), encoders: make(map[FormatKey]func(Segment) ([]N, error))}
}

// Register validates a group of native bindings before installing any of them.
//
//	err := codec.Register(faceTransport, systemCardTransport)
//
// An invalid binding, an existing encoder for the same format version, or a
// duplicate native decoder key leaves the codec unchanged. Register does not
// synchronize configuration with Encode or Decode.
func (c *Codec[N]) Register(bindings ...NativeBinding[N]) error {
	if c.key == nil {
		return fmt.Errorf("native codec requires a discriminator")
	}

	// 1. Copy existing registrations so a later conflict cannot leak a partial update.
	next := NewCodec(c.key)
	for key, decode := range c.decoders {
		next.decoders[key] = decode
	}
	for key, encode := range c.encoders {
		next.encoders[key] = encode
	}

	// 2. Install the whole group in the candidate before publishing its maps.
	for _, binding := range bindings {
		registration, err := binding.MessageRegistration()
		if err != nil {
			return err
		}
		if err := binding.addTo(next, registration); err != nil {
			return err
		}
	}
	c.decoders, c.encoders = next.decoders, next.encoders
	return nil
}

// OnUnknown sets how the adapter explicitly handles unknown native discriminants.
//
//	codec.OnUnknown(convertStandardOrUnsupported)
//
// decode handles only inputs without a registered discriminator. Passing nil
// removes the callback and causes those inputs to fail. To expose raw platform
// data, return an explicitly declared extension; Core still validates it.
func (c *Codec[N]) OnUnknown(decode func(N) (Chain, error)) *Codec[N] {
	c.unknown = decode
	return c
}

// OnStandard sets how standard outgoing segments are converted to native segments.
//
//	codec.OnStandard(encodeStandard)
//
// Passing nil removes the callback. Extensions use the encoder for their
// declared format and version; an extension never falls back to encode.
func (c *Codec[N]) OnStandard(encode func(Segment) ([]N, error)) *Codec[N] {
	c.standard = encode
	return c
}

// Decode translates an inbound update in input order, identifying the input of each converted segment.
//
//	indexed, err := codec.Decode(nativeSegments)
//
// Native entries are visited in order; the result preserves the order within
// each decoder's output. A decoder failure or missing discriminator handler
// returns no partial chain and identifies the failing input index. Empty
// input, or a batch whose decoders all emit nothing, returns a nil slice.
func (c *Codec[N]) Decode(native []N) ([]IndexedSegment[Segment], error) {
	var out []IndexedSegment[Segment]
	for index, segment := range native {
		key := c.key(segment)
		decode := c.decoders[key]
		if decode == nil {
			decode = c.unknown
		}
		if decode == nil {
			return nil, fmt.Errorf("native segment %d has undeclared type %q", index, key)
		}
		parts, err := decode(segment)
		if err != nil {
			return nil, fmt.Errorf("native segment %d: %w", index, err)
		}
		for _, part := range parts {
			out = append(out, IndexedSegment[Segment]{Index: index, Segment: part})
		}
	}
	return out, nil
}

// Encode converts an outgoing chain without altering its original segment indexes.
//
//	indexed, err := codec.Encode(outgoingChain)
//
// An unsupported input or callback failure returns no partial output and
// identifies the failing input index. An empty chain, or a chain whose
// encoders emit nothing, returns a nil slice. Encode does not send messages.
func (c *Codec[N]) Encode(chain Chain) ([]IndexedSegment[N], error) {
	var out []IndexedSegment[N]
	for index, segment := range chain {
		encode := c.standard
		if ext, ok := segment.(ExtensionSegment); ok {
			encode = c.encoders[FormatKey{Name: ext.Name, Version: ext.Version}]
		}
		if encode == nil {
			return nil, fmt.Errorf("message segment %d is not supported by the native codec", index)
		}
		parts, err := encode(segment)
		if err != nil {
			return nil, fmt.Errorf("message segment %d: %w", index, err)
		}
		for _, part := range parts {
			out = append(out, IndexedSegment[N]{Index: index, Segment: part})
		}
	}
	return out, nil
}
