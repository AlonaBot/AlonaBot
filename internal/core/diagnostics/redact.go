package diagnostics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
)

const redacted = "[REDACTED]"

var (
	authorization        = regexp.MustCompile(`(?i)\b(Bearer|Basic)([\t ]+)[^\s"'<>\\]+`)
	urlUser              = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/?#\s"'<>@]+@`)
	bearer               = regexp.MustCompile(`(?i)\b(Bearer[\t ]+)[^\s"'<>\\]+`)
	basic                = regexp.MustCompile(`(?i)\b(Basic[\t ]+)[a-z0-9+/]*[0-9+/=][a-z0-9+/=]*`)
	querySecret          = regexp.MustCompile(`(?i)([?&](?:token|key|secret|password|sig|signature|x-amz-signature|x-goog-signature|x-amz-security-token|access_token|refresh_token|media_token|api_key)=)[^&\s"'<>\\]*`)
	credentialField      = regexp.MustCompile(`(?i)(\b(?:(?:x[-_](?:goog[-_])?)?api[-_]?(?:key|secret)|x-auth-token|(?:access|refresh|media|admin)[-_]?token|media[-_]?ref|client[-_]?secret|(?:proxy-)?authorization|(?:set-)?cookie|password|token|secret)\b[\\"']*\s*[:=]\s*(?:\[\s*)?)(?:([\\]*["'])[^"'\\\r\n]*|(?:Bearer|Basic)\s+[^\s"'\\,}&]+|[^\s"'\\,}&]+)`)
	cookieHeader         = regexp.MustCompile(`(?im)(\b(?:set-)?cookie:[ \t]*)[^\r\n"'\\]+`)
	apiKey               = regexp.MustCompile(`\bsk-[a-zA-Z0-9_-]+`)
	urlQuery             = regexp.MustCompile(`(?i)(https?://[^?\s"'<>\\]+)\?[^\s"'<>\\]*`)
	telegramToken        = regexp.MustCompile(`\bbot[0-9]+:[A-Za-z0-9_-]+`)
	ipv6                 = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:.]+(?:%[A-Za-z0-9_.-]+)?`)
	ipv4                 = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
	environmentReference = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)
)

// RedactText 遮盖输出文本中的认证材料、URL 凭证、秘密查询参数与公网 IP。
func RedactText(value string) string { return redactText(value) }

// OmitURLQueries 移除下载错误中 URL 的完整查询串，包括非标准凭据键。
func OmitURLQueries(value string) string { return urlQuery.ReplaceAllString(value, "${1}") }

// RedactCredentials 仅遮盖已知认证材料，保留公网地址、普通查询参数和 Basic English 一类普通短语。
func RedactCredentials(value string) string {
	value = cookieHeader.ReplaceAllString(value, "${1}"+redacted)
	value = credentialField.ReplaceAllString(value, "${1}${2}"+redacted)
	value = apiKey.ReplaceAllString(value, redacted)
	value = bearer.ReplaceAllString(value, "${1}"+redacted)
	value = basic.ReplaceAllString(value, "${1}"+redacted)
	value = urlUser.ReplaceAllString(value, "${1}"+redacted+"@")
	value = querySecret.ReplaceAllString(value, "${1}"+redacted)
	return telegramToken.ReplaceAllString(value, "bot"+redacted)
}

// redactText 在凭据脱敏后遮盖公网 IP，保留私网和本地地址。
func redactText(value string) string {
	value = authorization.ReplaceAllString(RedactCredentials(value), "${1}${2}"+redacted)
	publicIP := func(text string) string {
		addr, err := netip.ParseAddr(text)
		if err != nil {
			return text
		}
		addr = addr.Unmap()
		if addr.IsGlobalUnicast() && !addr.IsPrivate() && !addr.IsLoopback() && !addr.IsLinkLocalUnicast() {
			return redacted
		}
		return text
	}
	value = ipv6.ReplaceAllStringFunc(value, func(candidate string) string {
		address := strings.TrimRight(candidate, ".") // 句末标点独立保留，地址内部的 IPv4 点号仍参与解析。
		return publicIP(address) + candidate[len(address):]
	})
	return ipv4.ReplaceAllStringFunc(value, publicIP)
}

// mask 遮盖标量并保留环境变量引用，递归就地替换容器中的值。
func mask(value any) any {
	switch value := value.(type) {
	case string:
		if environmentReference.MatchString(value) {
			return value
		}
	case map[string]any:
		for key, child := range value {
			value[key] = mask(child)
		}
		return value
	case []any:
		for index, child := range value {
			value[index] = mask(child)
		}
		return value
	}
	return redacted
}

// maskPath 就地遮盖路径及通配符匹配的值，保留其余字段。
func maskPath(value any, path []string) {
	if len(path) == 0 {
		return
	}
	switch value := value.(type) {
	case map[string]any:
		if path[0] == "*" && len(path) > 1 {
			// 列表的单对象输入尚未校正，数组通配符在原文中不占一层。
			maskPath(value, path[1:])
			return
		}
		for key, child := range value {
			if key != path[0] && path[0] != "*" {
				continue
			}
			if len(path) == 1 {
				value[key] = mask(child)
			} else {
				maskPath(child, path[1:])
			}
		}
	case []any:
		for index, child := range value {
			if path[0] != "*" && path[0] != fmt.Sprint(index) {
				continue
			}
			if len(path) == 1 {
				value[index] = mask(child)
			} else {
				maskPath(child, path[1:])
			}
		}
	}
}

// maskSchema 按配置 Schema 的 secret 路径原地遮盖值，空 Schema 保留原文。
func maskSchema(value any, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) > 0 {
		return fmt.Errorf("invalid diagnostic config schema: %v", problems)
	}
	for _, path := range schema.SecretPaths() {
		maskPath(value, path)
	}
	return nil
}

// maskAdapter 按声明遮盖原文；schema 缺失时保留结构并遮盖全部实例值。
func maskAdapter(adapter map[string]any, raw []byte) error {
	if len(raw) == 0 {
		if instances, found := adapter["instances"]; found {
			adapter["instances"] = mask(instances)
		}
		return nil
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) > 0 {
		return fmt.Errorf("invalid diagnostic adapter schema: %v", problems)
	}
	instances, _ := adapter["instances"].(map[string]any)
	for _, value := range instances {
		config, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid adapter instance config: expected object")
		}
		for _, path := range schema.SecretPaths() {
			maskPath(config, path)
		}
	}
	return nil
}

// references 递归替换 secret 引用，按模式遮盖或读取原值。失败时已遍历的元素可能已替换。
func (s snapshot) references(ctx context.Context, id string, value any, redact bool) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch value := value.(type) {
	case map[string]any:
		if ref, found := value[secret.RefKey]; found {
			if redact {
				return redacted, nil
			}
			text, ok := ref.(string)
			if !ok {
				return nil, fmt.Errorf("invalid secret reference in %s", id)
			}
			stored, err := s.secret(ctx, id, text)
			return string(stored.Value), err
		}
		for key, child := range value {
			next, err := s.references(ctx, id, child, redact)
			if err != nil {
				return nil, err
			}
			value[key] = next
		}
	case []any:
		for index, child := range value {
			next, err := s.references(ctx, id, child, redact)
			if err != nil {
				return nil, err
			}
			value[index] = next
		}
	}
	return value, nil
}

// maskCredentials 递归遮盖敏感字段及字符串中的凭据，保留普通查询参数。
func maskCredentials(value any) any {
	switch v := value.(type) {
	case string:
		return RedactCredentials(v)
	case map[string]any:
		for key, child := range v {
			switch strings.ToLower(key) {
			case "token", "key", "secret", "password", "authorization", "access_token", "api_key", "client_secret", "admin_token":
				v[key] = mask(child)
			default:
				if text, ok := child.(string); ok && (key == "github_api_base" || key == "github_download_prefix") {
					v[key] = redactText(text)
				} else {
					v[key] = maskCredentials(child)
				}
			}
		}
	case []any:
		for index, child := range v {
			v[index] = maskCredentials(child)
		}
	}
	return value
}

// RedactDetail 在编码前遮盖 JSON 字符串中的凭据，仅按需缩进工具参数。
func RedactDetail(text string, indent bool) string {
	value, err := decodeJSON([]byte(text))
	if err != nil {
		return RedactCredentials(text)
	}
	var formatted strings.Builder
	encoder := json.NewEncoder(&formatted)
	encoder.SetEscapeHTML(false)
	if indent {
		encoder.SetIndent("", "  ")
	}
	// 解码所得的 JSON 值均可重新编码，末尾换行由编码器添加。
	_ = encoder.Encode(maskCredentials(value))
	return RedactCredentials(strings.TrimSuffix(formatted.String(), "\n"))
}
