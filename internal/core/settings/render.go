package settings

import (
	"errors"
	"strings"
)

// ValidateRenderEndpoint 接受空地址或带主机的 HTTP(S) 基址，错误中只包含规则。
func ValidateRenderEndpoint(value string) error {
	if value == "" {
		return nil
	}

	u, err := baseURL(value)
	if err != nil || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(value, "#") {
		return errors.New("render endpoint must be an http or https URL with a host and no credentials, query or fragment")
	}
	return nil
}

// RenderSettings 在同一读锁内读取渲染地址和展开后的凭据。
func (f *File) RenderSettings() (endpoint, token string) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.current.renderToken != nil {
		token = *f.current.renderToken
	}
	return f.current.renderEndpoint, token
}
