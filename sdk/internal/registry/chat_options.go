package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/message"
)

// WarnLegacyChatOptions reports old conversation choices as stored configuration is read.
// It preserves the original values and uses the component's existing log context.
func WarnLegacyChatOptions(ctx context.Context, schema *configschema.Schema, path string, raw json.RawMessage) {
	warnLegacyChatOptions(ctx, schema, path, path, raw)
}

// warnLegacyChatOptions keeps schema paths free of list indexes and includes them in diagnostics.
func warnLegacyChatOptions(ctx context.Context, schema *configschema.Schema, path, display string, raw json.RawMessage) {
	if from, ok := schema.OptionsFrom(path); ok && from.Source == "core.chats" {
		if staleChatOption(raw) {
			Logger(ctx).WarnContext(ctx, fmt.Sprintf("The stored conversation option at %s needs to be selected again", display), "field", display)
		}
		return
	}

	// Config snapshots supply a complete JSON value, including for each override.
	switch bytes.TrimSpace(raw)[0] {
	case '{':
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return // The snapshot has already been validated for configuration use.
		}
		for name, value := range fields {
			field, label := name, name
			if path != "" {
				field, label = path+"."+name, display+"."+name
			}
			warnLegacyChatOptions(ctx, schema, field, label, value)
		}
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return
		}
		for index, item := range items {
			warnLegacyChatOptions(ctx, schema, path, fmt.Sprintf("%s[%d]", display, index), item)
		}
	}
}

// staleChatOption reports an invalid nonempty SID in a scalar or list choice.
func staleChatOption(raw json.RawMessage) bool {
	var sid string
	if json.Unmarshal(raw, &sid) == nil {
		if sid == "" {
			return false
		}
		_, _, _, _, err := message.ParseSID(sid)
		return err != nil
	}
	var choices []json.RawMessage
	if json.Unmarshal(raw, &choices) == nil {
		for _, choice := range choices {
			if staleChatOption(choice) {
				return true
			}
		}
	}
	return false
}
