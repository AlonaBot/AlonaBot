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

// renderEnabledSpecified 报告原文是否显式包含 render.enabled，用于区分旧配置与主动关闭。
func (d *Document) renderEnabledSpecified() bool {
	index := d.root.index("render")
	if index < 0 {
		return false
	}
	render := d.root.members[index].value
	return render.delimiter == '{' && render.index("enabled") >= 0
}

// SetRenderEnabled 在编辑地址前写入指定开关；省略时固定旧文档按原地址推导的有效值。
func (d *Document) SetRenderEnabled(enabled *bool) error {
	if enabled == nil {
		if d.renderEnabledSpecified() {
			return nil
		}
		current, err := d.settings()
		if err != nil {
			return err
		}
		enabled = &current.renderEnabled
	}
	return d.Set([]string{"render", "enabled"}, *enabled)
}

// RenderSettings 在同一读锁内读取开关、渲染地址和展开后的凭据。
func (f *File) RenderSettings() (enabled bool, endpoint, token string) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.current.renderToken != nil {
		token = *f.current.renderToken
	}
	return f.current.renderEnabled, f.current.renderEndpoint, token
}

// RenderTokenSource 返回设置文件中的凭据原文，环境变量引用不展开；未设置时返回空串。
func (f *File) RenderTokenSource() (string, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	index := f.document.root.index("render")
	if index < 0 {
		return "", nil
	}
	render := f.document.root.members[index].value
	index = render.index("token")
	if index < 0 {
		return "", nil
	}
	return render.members[index].value.text()
}
