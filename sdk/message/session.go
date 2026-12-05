package message

import (
	native "github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// SID 拼接会话字符串，转义聊天和话题中的保留字符。
func SID(adapterID, chatID, threadID string) string { return native.SID(adapterID, chatID, threadID) }

// ParseSID 拆分会话并校验 Adapter 身份，格式错误返回 INVALID_ARGUMENT。
func ParseSID(sid string) (adapterID, chatID, threadID string, err error) {
	adapterID, chatID, threadID, err = native.ParseSID(sid)
	if err != nil {
		return "", "", "", errcode.InvalidArgument.New("invalid session string")
	}
	return adapterID, chatID, threadID, nil
}

// Ref 拼接消息句柄并转义消息 ID 的保留字符。
func Ref(sid, platformMessageID, instance string) string {
	return native.Ref(sid, platformMessageID, instance)
}

// ParseRef 拆分消息句柄并校验内嵌会话，格式错误返回 INVALID_ARGUMENT。
func ParseRef(ref string) (sid, platformMessageID, instance string, err error) {
	sid, platformMessageID, instance, err = native.ParseRef(ref)
	if err == nil {
		_, _, _, err = ParseSID(sid)
	}
	if err != nil {
		return "", "", "", errcode.InvalidArgument.New("invalid message reference string")
	}
	return sid, platformMessageID, instance, nil
}

// UID 拼接平台用户身份，保留用户 ID 中的冒号。
func UID(adapterID, externalUserID string) string { return native.UID(adapterID, externalUserID) }

// ParseUID 拆分用户身份并校验 Adapter 名称。
func ParseUID(uid string) (adapterID, externalUserID string, err error) {
	adapterID, externalUserID, err = native.ParseUID(uid)
	if err != nil {
		return "", "", errcode.InvalidArgument.New("invalid user string")
	}
	return adapterID, externalUserID, nil
}
