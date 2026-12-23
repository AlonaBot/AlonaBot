package settings

import "errors"

// Reply 保存 default 配置文件的回复设置；零值关闭回复修饰和命令拒绝提示。
type Reply struct {
	CommandDenied    bool   `json:"command_denied"`
	MentionSender    bool   `json:"mention_sender"`
	Quote            bool   `json:"quote"`
	Prefix           string `json:"prefix"`
	ForwardThreshold int    `json:"forward_threshold"` // Unicode 码点数；0 关闭合并转发。
}

// readReply 解析已识别的回复字段并就地写入 reply。未读取的字段保留，错误可能发生在部分写入后。
func readReply(n *node, reply *Reply) error {
	return n.object(func(key string, value *node) error {
		switch key {
		case "command_denied", "mention_sender", "quote":
			enabled, ok := value.value.(bool)
			if !ok {
				return value.fail(errors.New("expected a boolean"))
			}
			switch key {
			case "command_denied":
				reply.CommandDenied = enabled
			case "mention_sender":
				reply.MentionSender = enabled
			case "quote":
				reply.Quote = enabled
			}
		case "prefix":
			prefix, err := value.text()
			if err != nil {
				return err
			}
			reply.Prefix = prefix
		case "forward_threshold":
			threshold, err := value.integer()
			if err != nil {
				return err
			}
			if threshold < 0 {
				return value.fail(errors.New("must not be negative"))
			}
			reply.ForwardThreshold = threshold
		default:
			return nil
		}
		return nil
	})
}
