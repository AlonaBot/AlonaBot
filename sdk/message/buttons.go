package message

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// Button 保存动作或 URL、标签和回调值。
type Button = native.Button

// ButtonsSegment 保存按钮行及构造时的编码错误。
type ButtonsSegment = native.ButtonsSegment

// ExtensionSegment 保存原生 JSON 扩展片段。
type ExtensionSegment = native.ExtensionSegment

// Buttons 构造按钮键盘，保留原始编码错误。
func Buttons(rows ...[]Button) Segment { return native.Buttons(rows...) }

// Extension 编码原生扩展载荷并保留编码错误。
func Extension(adapterID, name string, version uint32, payload any) Segment {
	return native.Extension(adapterID, name, version, payload)
}

// URLButton 构造无需回调令牌的链接按钮。
func URLButton(label, url string) Button { return native.URLButton(label, url) }
