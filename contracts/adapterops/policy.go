package adapterops

import (
	"strconv"
	"strings"
)

const actionOperationPrefix = "adapter.action/"

// ActionOperation returns the stable policy and tool identifier for a qualified
// action. Versions are isolated so an old approval cannot authorize a new schema.
func ActionOperation(name string, version uint32) string {
	return actionOperationPrefix + name + "@" + strconv.FormatUint(uint64(version), 10)
}

// ActionOperationName extracts the qualified action name from a canonical policy
// identifier. Empty means the identifier is not a versioned action.
func ActionOperationName(operation string) string {
	value, ok := strings.CutPrefix(operation, actionOperationPrefix)
	if !ok {
		return ""
	}
	name, version, ok := strings.Cut(value, "@")
	number, err := strconv.ParseUint(version, 10, 32)
	if !ok || err != nil || number == 0 || ActionOperation(name, uint32(number)) != operation {
		return ""
	}
	return name
}
