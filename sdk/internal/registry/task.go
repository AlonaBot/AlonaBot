package registry

import (
	"encoding/json"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// DecodeTaskArgs decodes a JSON object into args for a task invocation or listing.
func DecodeTaskArgs[T any](payload string, args *T) error {
	if !validate.IsJSONObject([]byte(payload)) {
		return errors.New("parameters must be a JSON object")
	}
	return json.Unmarshal([]byte(payload), args)
}
