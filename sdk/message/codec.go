package message

import (
	"fmt"
)

// CodecBinding shares one typed definition between the registry and one native codec.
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
func (d Definition[T]) DecodeFrom[N any](key string, decode func(N) ([]T, error)) CodecBinding[T, N] {
	return CodecBinding[T, N]{definition: d}.DecodeFrom(key, decode)
}

// DecodeFrom appends a native decoder to this binding without changing earlier copies.
//
//	faceTransport := face.Encode(encodeFace).DecodeFrom("face", decodeFace)
func (b CodecBinding[T, N]) DecodeFrom(key string, decode func(N) ([]T, error)) CodecBinding[T, N] {
	b.decoders = append(append([]nativeDecoder[T, N](nil), b.decoders...), nativeDecoder[T, N]{key, decode})
	return b
}

// isMessageRegistration restricts registrations to SDK-produced codec bindings.
func (b CodecBinding[T, N]) isMessageRegistration() {}

// MessageRegistration supplies the same format description and directions to the SDK registry.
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

// addTo installs this typed binding in a candidate codec.
func (b CodecBinding[T, N]) addTo(c *Codec[N], registration FormatBinding) error {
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

// IndexedSegment retains the original source index when one input yields multiple outputs.
type IndexedSegment[S any] struct {
	Index   int
	Segment S
}

// Codec translates declared formats without authorizing media, references or buttons.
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
// Configure the codec before making it available to concurrent receive or send operations.
func NewCodec[N any](key func(N) string) *Codec[N] {
	return &Codec[N]{key: key, decoders: make(map[string]func(N) (Chain, error)), encoders: make(map[FormatKey]func(Segment) ([]N, error))}
}

// Register installs a group of native bindings atomically; an invalid group leaves the codec unchanged.
//
//	err := codec.Register(faceTransport, systemCardTransport)
func (c *Codec[N]) Register(bindings ...NativeBinding[N]) error {
	if c.key == nil {
		return fmt.Errorf("native codec requires a discriminator")
	}
	next := NewCodec(c.key)
	for key, decode := range c.decoders {
		next.decoders[key] = decode
	}
	for key, encode := range c.encoders {
		next.encoders[key] = encode
	}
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
// Without a callback, unknown inputs fail. To expose raw platform data, the
// adapter must return an explicitly declared extension; Core still validates it.
func (c *Codec[N]) OnUnknown(decode func(N) (Chain, error)) *Codec[N] {
	c.unknown = decode
	return c
}

// OnStandard sets how standard outgoing segments are converted to native segments.
//
//	codec.OnStandard(encodeStandard)
//
// Undeclared extensions are rejected even when this callback is configured.
func (c *Codec[N]) OnStandard(encode func(Segment) ([]N, error)) *Codec[N] {
	c.standard = encode
	return c
}

// Decode translates an inbound update in input order, identifying the input of each converted segment.
//
//	indexed, err := codec.Decode(nativeSegments)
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
