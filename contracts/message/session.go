package message

import (
	"fmt"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

var sessionEscape = strings.NewReplacer("%", "%25", "#", "%23")

const (
	// ChatNameOther 表示未指定类型的会话。
	ChatNameOther = "other"
	// ChatNamePrivate 表示私聊会话。
	ChatNamePrivate = "private"
	// ChatNameGroup 表示群聊会话。
	ChatNameGroup = "group"
	// ChatNameChannel 表示频道会话。
	ChatNameChannel = "channel"
)

var chatTypes = [...]string{ChatNameOther, ChatNamePrivate, ChatNameGroup, ChatNameChannel}

// SID 拼接实例、类型与会话，转义聊天和话题的保留字符；空话题省略。
// 非法类型返回无法通过 ParseSID 校验的字符串。
func SID(instance string, chatType pb.ChatType, chatID, threadID string) string {
	if chatType < 0 || int(chatType) >= len(chatTypes) {
		return instance + ":"
	}
	s := instance + ":" + chatTypes[chatType] + ":" + sessionEscape.Replace(chatID)
	if threadID != "" {
		s += "#" + sessionEscape.Replace(threadID)
	}
	return s
}

// ParseSID 拆出实例、类型、聊天和话题；格式不合法时说明所需格式。
func ParseSID(sid string) (string, pb.ChatType, string, string, error) {
	invalid := fmt.Errorf("invalid session string: expected instance:type:chat_id[#thread_id] (private, group, channel or other)")
	instance, rest, _ := strings.Cut(sid, ":")
	typeName, address, found := strings.Cut(rest, ":")
	if !found || !validInstance(instance) {
		return "", 0, "", "", invalid
	}
	var chatType pb.ChatType
	switch typeName {
	case ChatNameOther:
	case ChatNamePrivate:
		chatType = pb.ChatType_CHAT_TYPE_PRIVATE
	case ChatNameGroup:
		chatType = pb.ChatType_CHAT_TYPE_GROUP
	case ChatNameChannel:
		chatType = pb.ChatType_CHAT_TYPE_CHANNEL
	default:
		return "", 0, "", "", invalid
	}
	chat, thread, topic := strings.Cut(address, "#")
	if chat == "" || (topic && thread == "") || strings.Contains(thread, "#") {
		return "", 0, "", "", invalid
	}
	escapes := map[string]string{"25": "%", "23": "#"}
	chatID, chatOK := unescape(chat, escapes)
	threadID, threadOK := unescape(thread, escapes)
	if !chatOK || !threadOK {
		return "", 0, "", "", invalid
	}
	return instance, chatType, chatID, threadID, nil
}

const maxAdapterIDBytes = 64

// validAdapterID 核对平台标识允许的字符、长度和平台保留名称。
func validAdapterID(id string) bool {
	if len(id) == 0 || len(id) > maxAdapterIDBytes || id[0] < 'a' || id[0] > 'z' {
		return false
	}
	for _, c := range id {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	switch id {
	case "con", "prn", "aux", "nul":
		return false
	}
	if len(id) == 4 && (strings.HasPrefix(id, "com") || strings.HasPrefix(id, "lpt")) && id[3] >= '1' && id[3] <= '9' {
		return false
	}
	return true
}

var messageEscape = strings.NewReplacer("%", "%25", "/", "%2F", "@", "%40")

// Ref 拼接会话和平台消息 ID，并转义消息 ID 的保留字符。
func Ref(sid, platformMessageID string) string {
	return sid + "/" + messageEscape.Replace(platformMessageID)
}

// ParseRef 拆分消息句柄并校验其中的会话；旧实例后缀视为非法。
func ParseRef(ref string) (string, string, error) {
	invalid := fmt.Errorf("invalid message reference string: expected instance:type:chat_id[#thread_id]/message_id")
	separator := strings.LastIndexByte(ref, '/')
	if separator < 0 {
		return "", "", invalid
	}
	sid, encoded := ref[:separator], ref[separator+1:]
	if _, _, _, _, err := ParseSID(sid); err != nil {
		return "", "", err
	}
	if encoded == "" || strings.ContainsRune(encoded, '@') {
		return "", "", invalid
	}
	id, ok := unescape(encoded, map[string]string{"25": "%", "2F": "/", "40": "@"})
	if !ok {
		return "", "", invalid
	}
	return sid, id, nil
}

// unescape 仅解码 escapes 显式列出的百分号转义，无效时返回空串与 false。
func unescape(s string, escapes map[string]string) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			out.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		decoded, ok := escapes[s[i+1:i+3]]
		if !ok {
			return "", false
		}
		out.WriteString(decoded)
		i += 2
	}
	return out.String(), true
}

// validInstance 核对非空实例标识只含 ASCII 字母、数字、下划线和连字符。
func validInstance(s string) bool {
	if s == "" || len(s) > maxAdapterIDBytes {
		return false
	}
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// UID 拼接用户字符串，保留外部用户 ID 的原文，包括其中的冒号。
func UID(adapterID, externalUserID string) string { return adapterID + ":" + externalUserID }

// ParseUID 按第一个冒号拆分身份；Adapter ID 不合法或外部用户 ID 为空时返回错误。
func ParseUID(uid string) (adapterID, externalUserID string, err error) {
	adapterID, externalUserID, ok := strings.Cut(uid, ":")
	if !ok || !validAdapterID(adapterID) || externalUserID == "" {
		return "", "", fmt.Errorf("invalid user string")
	}
	return adapterID, externalUserID, nil
}
