package message

// Button 保存动作或 URL、标签、JSON 值与编码错误。
type Button struct {
	ActionID, Label, Value, CoreToken string
	URL                               string // 与 ActionID 恰有一个。
	err                               error
}

// NewButton 保留按钮编码的原始错误。
func NewButton(action, label, value string, err error) Button {
	return Button{ActionID: action, Label: label, Value: value, err: err}
}

// ButtonError 返回按钮的编码错误。
func ButtonError(b Button) error { return b.err }

// encodingFailure 将原始构造错误随具体片段保存。
type encodingFailure struct{ err error }

// encodingError 返回随片段保存的原始构造错误；成功构造时为 nil。
func (f encodingFailure) encodingError() error { return f.err }

// Error 读取消息构造包嵌入的失败状态；普通片段返回 nil。
func Error(segment any) error {
	if s, ok := segment.(interface{ encodingError() error }); ok {
		return s.encodingError()
	}
	return nil
}

// referenceOrigin 保留入站省略目标时补全的句柄，以恢复原始可选字段。
type referenceOrigin struct{ ref string }
