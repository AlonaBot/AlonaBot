package convert

import (
	"encoding/json"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// SupportStatusFromProto reports the supported enum values and treats any other value as unknown.
func SupportStatusFromProto(status pb.SupportStatus) message.SupportStatus {
	switch status {
	case pb.SupportStatus_SUPPORT_STATUS_SUPPORTED:
		return message.SupportSupported
	case pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED:
		return message.SupportUnsupported
	default:
		return message.SupportUnknown
	}
}

// SupportStatusToProto treats an empty status as unknown and maps invalid strings to -1 for boundary validation.
func SupportStatusToProto(status message.SupportStatus) pb.SupportStatus {
	switch status {
	case message.SupportSupported:
		return pb.SupportStatus_SUPPORT_STATUS_SUPPORTED
	case message.SupportUnsupported:
		return pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
	case "", message.SupportUnknown:
		return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED
	default:
		return pb.SupportStatus(-1)
	}
}

// textLimitToProto encodes the count and unit, preserving nil for an undeclared limit.
func textLimitToProto(limit *message.TextLimit) *pb.TextLimit {
	if limit == nil {
		return nil
	}
	return &pb.TextLimit{Max: limit.Max, Unit: pb.TextUnit(limit.Unit)}
}

// textLimitFromProto decodes the count and unit, preserving nil for an undeclared limit.
func textLimitFromProto(limit *pb.TextLimit) *message.TextLimit {
	if limit == nil {
		return nil
	}
	return &message.TextLimit{Max: limit.Max, Unit: message.TextUnit(limit.Unit)}
}

// MessageFormatsToProto encodes format declarations and their optional constraints.
func MessageFormatsToProto(formats []message.MessageFormat) []*pb.MessageFormat {
	var out []*pb.MessageFormat
	for _, f := range formats {
		sources := make([]string, len(f.Sources))
		for i, source := range f.Sources {
			sources[i] = string(source)
		}
		out = append(out, &pb.MessageFormat{Name: f.Name, Version: f.Version, Status: SupportStatusToProto(f.Status), Description: f.Description, SchemaJson: string(f.SchemaJSON), ExampleJson: string(f.ExampleJSON), Sources: sources, TextLimit: textLimitToProto(f.TextLimit), ButtonLabelLimit: textLimitToProto(f.ButtonLabelLimit), AdapterId: f.AdapterID})
	}
	return out
}

// messageFormatsFromProto decodes formats, support statuses and limits in the incoming order.
func messageFormatsFromProto(formats []*pb.MessageFormat) []message.MessageFormat {
	var out []message.MessageFormat
	for _, f := range formats {
		sources := make([]message.MediaSourceName, len(f.Sources))
		for i, source := range f.Sources {
			sources[i] = message.MediaSourceName(source)
		}
		out = append(out, message.MessageFormat{Name: f.Name, Version: f.Version, Status: SupportStatusFromProto(f.Status), Description: f.Description, SchemaJSON: json.RawMessage(f.SchemaJson), ExampleJSON: json.RawMessage(f.ExampleJson), Sources: sources, TextLimit: textLimitFromProto(f.TextLimit), ButtonLabelLimit: textLimitFromProto(f.ButtonLabelLimit), AdapterID: f.AdapterId})
	}
	return out
}

// CombinationsToProto encodes the adapter's advertised composition rules.
func CombinationsToProto(rules []message.CombinationRule) []*pb.MessageCombination {
	var out []*pb.MessageCombination
	for _, r := range rules {
		out = append(out, &pb.MessageCombination{Name: r.Name, Formats: slices.Clone(r.Formats), Description: r.Description, ExampleJson: string(r.ExampleJSON)})
	}
	return out
}

// OutboundDescriptionFromProto combines adapter declarations with common standard schemas and examples.
func OutboundDescriptionFromProto(d *pb.MessageDescription) *message.OutboundDescription {
	// 1. Start with all standard formats marked unknown and copy declared extensions.
	out := &message.OutboundDescription{Formats: message.StandardFormats(), Extensions: messageFormatsFromProto(d.Extensions)}

	// 2. Apply declarations for known standard names. Reuse the SDK description, schema or example only when the declaration omits it.
	for _, declared := range messageFormatsFromProto(d.Formats) {
		for i, standard := range out.Formats {
			if standard.Name != declared.Name {
				continue
			}
			if declared.Description == "" {
				declared.Description = standard.Description
			}
			if len(declared.SchemaJSON) == 0 {
				declared.SchemaJSON = standard.SchemaJSON
			}
			if len(declared.ExampleJSON) == 0 {
				declared.ExampleJSON = standard.ExampleJSON
			}
			out.Formats[i] = declared
			break
		}
	}

	// 3. Copy the combination rules and their format lists for the caller.
	for _, r := range d.Combinations {
		out.Combinations = append(out.Combinations, message.CombinationRule{Name: r.Name, Formats: slices.Clone(r.Formats), Description: r.Description, ExampleJSON: json.RawMessage(r.ExampleJson)})
	}
	return out
}
