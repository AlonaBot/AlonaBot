package message

import (
	native "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

const (
	// ChatNameOther names the SID scene for [ChatUnspecified].
	ChatNameOther = native.ChatNameOther
	// ChatNamePrivate names the SID scene for [ChatPrivate].
	ChatNamePrivate = native.ChatNamePrivate
	// ChatNameGroup names the SID scene for [ChatGroup].
	ChatNameGroup = native.ChatNameGroup
	// ChatNameChannel names the SID scene for [ChatChannel].
	ChatNameChannel = native.ChatNameChannel
)

// SID builds a chat identifier for an adapter instance.
//
//	to := message.SID(c.Instance(), message.ChatPrivate, userID, "")
//
// chatID is the platform chat ID. Pass an empty threadID for a chat without a
// topic. QQ group member_openid values may
// differ from the user_openid required for private messages.
// An unrecognized chat type yields a malformed session, which ParseSID rejects.
//
// See [Identifier formats].
//
// [Identifier formats]: https://alonabot.github.io/en/docs/reference/events#identifier-formats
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
// Malformed SIDs return [errcode.InvalidArgument].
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
// Malformed message references return [errcode.InvalidArgument].
func ParseRef(ref string) (string, string, error) {
	sid, id, err := native.ParseRef(ref)
	if err != nil {
		return "", "", errcode.InvalidArgument.New(err.Error())
	}
	return sid, id, nil
}

// UID joins an adapter ID and a platform user ID, preserving colons in the user ID.
//
//	uid := message.UID("telegram", "12345")
//
// Pass an adapter ID rather than an instance ID. Use [ParseUID] to validate an existing string.
//
// See [Identifier formats].
//
// [Identifier formats]: https://alonabot.github.io/en/docs/reference/events#identifier-formats
func UID(adapterID, externalUserID string) string { return native.UID(adapterID, externalUserID) }

// ParseUID splits a user identity string at its first colon.
//
//	adapterID, userID, err := message.ParseUID("telegram:12345")
//
// An invalid adapter ID or empty user ID returns [errcode.InvalidArgument].
func ParseUID(uid string) (adapterID, externalUserID string, err error) {
	adapterID, externalUserID, err = native.ParseUID(uid)
	if err != nil {
		return "", "", errcode.InvalidArgument.New("invalid user string")
	}
	return adapterID, externalUserID, nil
}
