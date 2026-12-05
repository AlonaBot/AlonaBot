package message

import (
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// FromFormat 按定义的同一 Schema 校验原生 JSON 并构造扩展片段。
func FromFormat(description MessageFormat, data json.RawMessage) (Segment, error) {
	schema, err := validate.ResolveExtensionSchema(description.Name, string(description.SchemaJSON))
	if err != nil {
		return nil, err
	}
	if err := validate.ExtensionPayload(schema, string(data)); err != nil {
		return nil, fmt.Errorf("format %q: %w", description.Name, err)
	}
	return ExtensionSegment{AdapterID: description.AdapterID, Name: description.Name, Version: description.Version, PayloadJSON: string(data)}, nil
}
