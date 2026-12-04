package registry

// SendOptions 保存消息与动作共用的选项；ActionDefaultTarget 仅由绑定客户端设置。
type SendOptions struct {
	Via                           string
	RequireOriginalSegmentIndexes bool
	ActionDefaultTarget           bool
}

// SendOption 修改一次调用的发送选项。
type SendOption func(*SendOptions)
