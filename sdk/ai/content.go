package ai

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Usage preserves omitted counts as nil. Reasoning and cache counts are subsets.
type Usage struct {
	InputTokens      *int `json:"input_tokens,omitempty"`
	OutputTokens     *int `json:"output_tokens,omitempty"`
	ReasoningTokens  *int `json:"reasoning_tokens,omitempty"`
	CacheReadTokens  *int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
}

// Part carries exactly one text fragment or media reference. Quoted marks context from a reference or forward.
type Part struct {
	Text    string     `json:"text,omitempty"`
	Media   *MediaPart `json:"media,omitempty"`
	Quoted  bool       `json:"quoted,omitempty"`
	source  *message.MediaSource
	invalid error
}

// Text creates a text fragment.
func Text(text string) Part { return Part{Text: text} }

// Image creates an image fragment from a managed image.
func Image(ref MediaPart) Part { return typedMedia(ref, "image") }

// Audio creates an audio fragment from a managed recording.
func Audio(ref MediaPart) Part { return typedMedia(ref, "audio") }

// Video creates a video fragment from a managed video.
func Video(ref MediaPart) Part { return typedMedia(ref, "video") }

// File creates a file fragment from a managed document.
func File(ref MediaPart) Part { return typedMedia(ref, "file") }

// typedMedia defers construction errors to the call boundary.
func typedMedia(ref MediaPart, modality string) Part {
	p := Part{Media: &ref}
	if ref.Modality() != modality {
		p.invalid = errcode.InvalidArgument.Errorf("expected %s, got %q", modality, ref.MIME)
	}
	return p
}

// Parts converts existing snapshots without fetching chat history. Grant resolves pending sources.
func Parts(chain message.Chain) []Part {
	var out []Part
	addText := func(text string) {
		if text != "" {
			out = append(out, Text(text))
		}
	}
	addMedia := func(src message.MediaSource, mime, name, caption string) {
		ref := MediaPart{Token: src.MediaRef, MIME: cmp.Or(src.MIME, mime), Filename: name}
		if src.Incoming != nil {
			ref.Token = src.Incoming.Token
			ref.MIME = cmp.Or(src.Incoming.MIME, ref.MIME)
			ref.Size = src.Incoming.Size
		}
		p := Part{Media: &ref}
		if ref.Token == "" || ref.MIME == "" {
			p.source = &src
		}
		out = append(out, p)
		addText(caption)
	}
	addSnapshot := func(item message.ForwardItem) {
		start := len(out)
		if item.Source != nil {
			if name := cmp.Or(item.Source.DisplayName, item.Source.ExternalUserID); name != "" {
				addText(name + ": ")
			}
		}
		if len(item.Chain) == 0 {
			addText("[reference " + item.PlatformMessageID + "]")
		} else {
			out = append(out, Parts(item.Chain)...)
		}
		addText("\n")
		for i := start; i < len(out); i++ {
			out[i].Quoted = true
		}
	}
	for _, seg := range chain {
		switch v := seg.(type) {
		case message.TextSegment:
			addText(v.Text)
		case message.MarkdownSegment:
			addText(v.Content)
		case message.MentionSegment:
			addText("@" + cmp.Or(v.Display, v.ExternalUserID))
		case message.ImageSegment:
			addMedia(v.Source, "", "", cmp.Or(v.Caption, v.Alt))
		case message.VoiceSegment:
			addMedia(v.Source, "", "", v.Caption)
		case message.VideoSegment:
			addMedia(v.Source, "", "", v.Caption)
		case message.FileSegment:
			addMedia(v.Source, v.MIME, v.Filename, v.Caption)
		case message.ReferenceSegment:
			if v.Snapshot != nil {
				addSnapshot(*v.Snapshot)
			} else {
				out = append(out, Part{Text: "[reference " + v.Ref + "]", Quoted: true})
			}
		case message.ForwardSegment:
			if len(v.Items) == 0 {
				out = append(out, Part{Text: "[forward " + v.PlatformForwardID + "]", Quoted: true})
			}
			for _, item := range v.Items {
				addSnapshot(item)
			}
		default:
			out = append(out, Part{invalid: errcode.InvalidArgument.Errorf("unsupported segment %T", seg)})
		}
	}
	return out
}

// resolve uploads inline content and detects unknown token MIME using the SDK reader.
func (p Part) resolve(ctx context.Context) (MediaPart, error) {
	ref := *p.Media
	if p.source == nil {
		return ref, nil
	}
	src := *p.source
	if src.InlineBase64 != "" {
		data, err := base64.StdEncoding.DecodeString(src.InlineBase64)
		if err != nil {
			return ref, err
		}
		uploaded, err := media.Upload(ctx, bytes.NewReader(data), cmp.Or(ref.MIME, http.DetectContentType(data)))
		if err != nil {
			return ref, err
		}
		ref.Token, ref.Size, ref.MIME = uploaded.Token, uploaded.Size, uploaded.MIME
		return ref, nil
	}
	r, err := media.Open(ctx, src)
	if err != nil {
		return ref, err
	}

	var sample [512]byte
	n, err := io.ReadFull(r, sample[:])
	if err == io.ErrUnexpectedEOF {
		err = nil
	}
	if err = errors.Join(err, r.Close()); err != nil {
		return ref, err
	}
	ref.MIME = http.DetectContentType(sample[:n])
	return ref, nil
}

// Validate checks the wire representation received by a model service.
func Validate(parts []Part) error {
	if len(parts) == 0 {
		return errcode.InvalidArgument.New("content must not be empty")
	}
	for i, p := range parts {
		if (p.Text == "") == (p.Media == nil) || p.Media != nil && (p.Media.Token == "" || p.Media.MIME == "") {
			return errcode.InvalidArgument.Errorf("part %d requires text or a media token and MIME", i)
		}
	}
	return nil
}

// Clone returns a fragment with independent media metadata.
func (p Part) Clone() Part {
	if p.Media != nil {
		p.Media = new(*p.Media)
	}
	return p
}

// Resolve prepares inline media and validates a private copy before any grants are issued.
func Resolve(ctx context.Context, parts []Part) ([]Part, error) {
	out := slices.Clone(parts)
	for i, p := range out {
		if p.invalid != nil {
			return nil, fmt.Errorf("part %d: %w", i, p.invalid)
		}
		if p.Media == nil {
			continue
		}
		ref, err := p.resolve(ctx)
		if err != nil {
			return nil, fmt.Errorf("resolve part %d: %w", i, err)
		}
		out[i] = Part{Media: &ref, Text: p.Text, Quoted: p.Quoted}
	}
	if err := Validate(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Grant shares explicit media parts with the Agent on a private copy.
func Grant(ctx context.Context, parts []Part) ([]Part, error) {
	out, err := Resolve(ctx, parts)
	if err != nil {
		return nil, err
	}
	for i, p := range out {
		if p.Media != nil {
			token, err := media.Grant(ctx, p.Media.Token, AgentTarget)
			if err != nil {
				return nil, fmt.Errorf("grant part %d: %w", i, err)
			}
			p.Media.Token = token
		}
	}
	return out, nil
}

// PlainText joins text fragments in order.
func PlainText(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// Chain converts generated parts to sendable segments without inserting empty text.
func Chain(parts []Part) message.Chain {
	var chain message.Chain
	for _, p := range parts {
		if p.Media == nil {
			chain = append(chain, message.Text(p.Text))
			continue
		}
		ref := p.Media
		src := message.MediaSource{MediaRef: ref.Token}
		switch ref.Modality() {
		case "image":
			chain = append(chain, message.Image(src))
		case "audio":
			chain = append(chain, message.Voice(src))
		case "video":
			chain = append(chain, message.Video(src))
		default:
			chain = append(chain, message.File(src, ref.Filename))
		}
	}
	return chain
}

// Equal compares streams independently of adjacent text chunk boundaries.
func Equal(a, b []Part) bool { return reflect.DeepEqual(Coalesce(a), Coalesce(b)) }

// Coalesce joins adjacent text chunks without crossing a media boundary.
func Coalesce(parts []Part) []Part {
	var out []Part
	for i := 0; i < len(parts); {
		p := parts[i]
		i++
		if p.Media == nil {
			var text strings.Builder
			text.WriteString(p.Text)
			for i < len(parts) && parts[i].Media == nil && parts[i].Quoted == p.Quoted {
				text.WriteString(parts[i].Text)
				i++
			}
			p.Text = text.String()
		}
		out = append(out, p)
	}
	return out
}
