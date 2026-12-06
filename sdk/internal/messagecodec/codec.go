// Package messagecodec 共享 SDK 载荷 Schema 推导和消息编码状态。
package messagecodec

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// NewButton 保留按钮原始编码错误。
func NewButton(action, label, value string, err error) native.Button {
	return native.NewButton(action, label, value, err)
}

// Error 返回片段保存的原始错误。
func Error(segment any) error { return native.Error(segment) }
