package message

import (
	"encoding/json"
)

// ButtonsSegment 按行保存按钮及构造时的编码错误。
type ButtonsSegment struct {
	encodingFailure
	Rows [][]Button
}

// MarshalJSON 保留原生键盘字段，并在序列化前报告键盘及按钮的原始编码错误。
func (s ButtonsSegment) MarshalJSON() ([]byte, error) {
	if err := Error(s); err != nil {
		return nil, err
	}
	for _, row := range s.Rows {
		for _, button := range row {
			if err := ButtonError(button); err != nil {
				return nil, err
			}
		}
	}
	type plain ButtonsSegment
	return json.Marshal(plain(s))
}

// Buttons 构造按钮键盘，编码失败随片段保留到发送入口。
func Buttons(rows ...[]Button) Segment {
	var err error
	for _, row := range rows {
		for _, button := range row {
			if err == nil {
				err = ButtonError(button)
			}
		}
	}
	return ButtonsSegment{encodingFailure: encodingFailure{err: err}, Rows: rows}
}

// ExtensionSegment 保存 Adapter 声明的版本化 JSON 片段及编码错误。
type ExtensionSegment struct {
	encodingFailure
	AdapterID, Name string
	Version         uint32
	PayloadJSON     string
}

// Extension 按 Adapter 的声明编码 payload，保留原始编码错误。
func Extension(adapterID, name string, version uint32, payload any) Segment {
	encoded, err := json.Marshal(payload)
	return ExtensionSegment{encodingFailure: encodingFailure{err: err}, AdapterID: adapterID, Name: name, Version: version, PayloadJSON: string(encoded)}
}

// URLButton 构造无需回调令牌的链接按钮。
func URLButton(label, url string) Button { return Button{Label: label, URL: url} }
