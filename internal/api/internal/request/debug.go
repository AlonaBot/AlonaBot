// Package request 解析后端共用的请求标识，并为固定 RPC 创建独立的请求消息。
package request

import (
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"google.golang.org/protobuf/proto"
)

// SessionTarget 将管理入口的 sid 转为结构化聊天目标；平台和账号由目标实例绑定。
func SessionTarget(session string) (*pb.Target, error) {
	instance, _, chatID, threadID, err := message.ParseSID(session)
	if err != nil {
		return nil, problem.Invalid(err.Error())
	}
	_, rest, _ := strings.Cut(session, ":")
	chatType, _, _ := strings.Cut(rest, ":")
	target := &pb.Target{AdapterInstanceId: instance, ChatId: chatType + ":" + chatID}
	if threadID != "" {
		target.ThreadId = proto.String(threadID)
	}
	return target, nil
}
