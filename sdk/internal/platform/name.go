// Package platform derives stable local identifiers for typed adapter definitions.
package platform

import (
	"reflect"
	"strings"
	"unicode"
)

// Identifier preserves type suffixes and keeps initialisms together: GetURL becomes get_url.
// Anonymous types produce an empty name and require an explicit wire identifier.
func Identifier[T any]() string {
	runes := []rune(reflect.TypeFor[T]().Name())
	var name strings.Builder
	for i, c := range runes {
		if i > 0 && unicode.IsUpper(c) && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]) || (unicode.IsUpper(runes[i-1]) && i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
			name.WriteByte('_')
		}
		name.WriteRune(unicode.ToLower(c))
	}
	return name.String()
}
