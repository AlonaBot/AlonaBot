package request

import (
	"encoding/hex"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// TraceID 规范化完整的 Trace、Span 或存储代次身份。
func TraceID(raw string) (string, error) {
	if len(raw) == 2*validate.TraceIDLen {
		if _, err := hex.DecodeString(raw); err == nil {
			return strings.ToLower(raw), nil
		}
	}
	return "", problem.Invalid("trace and span identifiers must be 32 hexadecimal digits")
}
