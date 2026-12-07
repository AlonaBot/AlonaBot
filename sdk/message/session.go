package message

import (
	native "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// SID identifies a conversation on one adapter instance.
//
//	to := message.SID(c.Instance(), message.ChatPrivate, userID, "")
//
// chatID is the platform conversation ID. QQ group member_openid values may
// differ from the user_openid required for private messages.
// An unrecognized chat type yields a malformed session, which ParseSID rejects.
func SID(instance string, chatType ChatType, chatID, threadID string) string {
	wireType := pb.ChatType(chatType)
	if ChatType(wireType) != chatType {
		return instance + ":"
	}
	return native.SID(instance, wireType, chatID, threadID)
}

// ParseSID returns the instance, chat type, chat ID and optional topic.
//
//	instance, chatType, chat, topic, err := message.ParseSID(sid)
//
// Malformed session strings return INVALID_ARGUMENT.
func ParseSID(sid string) (string, ChatType, string, string, error) {
	instance, chatType, chatID, threadID, err := native.ParseSID(sid)
	if err != nil {
		return "", 0, "", "", errcode.InvalidArgument.New(err.Error())
	}
	return instance, ChatType(chatType), chatID, threadID, nil
}

// Ref builds a message reference from a session and a platform message ID.
//
//	ref := message.Ref(c.Session(), platformMessageID)
func Ref(sid, platformMessageID string) string { return native.Ref(sid, platformMessageID) }

// ParseRef returns the session and platform message ID.
//
//	sid, id, err := message.ParseRef(ref)
//
// Malformed message references return INVALID_ARGUMENT.
func ParseRef(ref string) (string, string, error) {
	sid, id, err := native.ParseRef(ref)
	if err != nil {
		return "", "", errcode.InvalidArgument.New(err.Error())
	}
	return sid, id, nil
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
