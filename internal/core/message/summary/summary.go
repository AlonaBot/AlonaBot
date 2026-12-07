// Package summary 将 Core 消息链和平台事件格式化为不含媒体数据的单行消息摘要。
//
// 文本显示开关跟随 Core 日志设置原子更新；格式化只读取展示字段，忽略媒体来源、
// 引用快照、扩展载荷和按钮值。会话显示名由调用方从 Core 会话目录提供。
package summary

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

const textRunes = 80

var hideContent atomic.Bool // 零值保留默认开启的文字内容。

var urls = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|www\.|data:)[^\s<>"\[\]]+`)

// SetContent 立即设置后续消息摘要是否显示文字内容。
func SetContent(enabled bool) { hideContent.Store(!enabled) }

// Clean 将外部展示文本变成单行，并省略 URL 与内联数据地址。
func Clean(text string) string {
	text = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\u0085', '\u2028', '\u2029':
			return '⏎'
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
	return urls.ReplaceAllString(text, "[url]")
}

// identity 用清理后的名称和 ID 组成摘要，无名称时只显示 ID。
func identity(name, id string) string {
	if name == "" {
		return Clean(id)
	}
	return Clean(name) + "(" + Clean(id) + ")"
}

// Target 返回会话类型、展示名、ID 和可选话题 ID；未知类型显示 chat。
func Target(target *pb.Target, chatType, title string) string {
	if target == nil {
		return ""
	}
	typeName, chatID, _ := strings.Cut(target.GetChatId(), ":")
	if chatType == "" {
		chatType = typeName
	}
	if chatType == "" || chatType == "other" {
		chatType = "chat"
	}
	text := chatType + " " + identity(title, chatID)
	if target.GetThreadId() != "" {
		text += " · thread " + Clean(target.GetThreadId())
	}
	return text
}

// Chain 按消息顺序输出文字和英文占位，全部文字共用 80 个 rune 的展示预算。
func Chain(chain *pb.MessageChain) string {
	var b strings.Builder
	remaining := textRunes
	truncated := false
	show := !hideContent.Load()
	text := func(value string) {
		if !show {
			fmt.Fprintf(&b, "[text %d chars]", utf8.RuneCountInString(value))
			return
		}
		for _, r := range Clean(value) {
			if remaining == 0 {
				if !truncated {
					b.WriteRune('…')
					truncated = true
				}
				break
			}
			b.WriteRune(r)
			remaining--
		}
	}

	for _, segment := range chain.GetSegments() {
		switch value := segment.GetData().(type) {
		case *pb.Segment_Text:
			text(value.Text.GetText())
		case *pb.Segment_Markdown:
			text(value.Markdown.GetContent())
		case *pb.Segment_Image:
			b.WriteString("[image]")
		case *pb.Segment_Video:
			b.WriteString(media("video", value.Video.DurationMs))
		case *pb.Segment_Voice:
			b.WriteString(media("voice", value.Voice.DurationMs))
		case *pb.Segment_File:
			name := value.File.GetFilename()
			if name == "" {
				b.WriteString("[file]")
			} else {
				b.WriteString("[file " + Clean(name) + "]")
			}
		case *pb.Segment_Mention:
			name := value.Mention.GetDisplay()
			if name == "" {
				name = value.Mention.GetExternalUserId()
			}
			b.WriteString("[@" + Clean(name) + "]")
		case *pb.Segment_Reference:
			b.WriteString("[reply]")
		case *pb.Segment_Buttons:
			count := 0
			for _, row := range value.Buttons.GetRows() {
				count += len(row.GetButtons())
			}
			fmt.Fprintf(&b, "[buttons×%d]", count)
		case *pb.Segment_Forward:
			fmt.Fprintf(&b, "[forward×%d]", len(value.Forward.GetItems()))
		case *pb.Segment_Extension:
			b.WriteString("[extension]")
		}
	}
	return Clean(b.String())
}

// media 输出带可选秒数的媒体摘要占位。
func media(name string, milliseconds *uint64) string {
	if milliseconds == nil {
		return "[" + name + "]"
	}
	seconds := float64(*milliseconds) / float64(time.Second/time.Millisecond)
	return "[" + name + " " + strconv.FormatFloat(seconds, 'f', -1, 64) + "s]"
}

// Event 返回入站事件的消息摘要；chatType 与 title 来自会话目录或事件元数据。
func Event(event *pb.Event, chatType, title string) string {
	if chatType == "private" && title == "" {
		title = event.GetActor().GetDisplayName()
	}
	prefix := Target(event.GetTarget(), chatType, title)
	actor := event.GetActor()
	actorID, actorName := actor.GetExternalUserId(), actor.GetDisplayName()
	payload := event.GetEventPayload()

	// 成员事件的 Actor 可能是邀请者或操作者，加入与离开的主体取载荷。
	member := payload.GetMemberJoined()
	if member == nil {
		member = payload.GetMemberLeft()
	}
	if member != nil && member.GetMemberExternalUserId() != actorID {
		actorID, actorName = member.GetMemberExternalUserId(), ""
	}

	if actorID != "" && chatType != "private" {
		if prefix != "" {
			prefix += " · " + identity(actorName, actorID)
		} else {
			prefix = identity(actorName, actorID)
		}
	}

	var action string
	switch event.GetEventType() {
	case "message.created":
		action = "→ " + Chain(payload.GetMessageCreated().GetChain())
	case "message.edited":
		action = "edited → " + Chain(payload.GetMessageEdited().GetChain())
	case "message.deleted":
		action = fmt.Sprintf("deleted %d message(s)", len(payload.GetMessageDeleted().GetPlatformMessageIds()))
	case "member.joined":
		action = "joined"
	case "member.left":
		action = "left"
	case "reaction.added":
		action = "reacted " + strconv.Quote(Chain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: payload.GetReactionAdded().GetReaction()}}}}}))
	case "button.clicked":
		action = "clicked button" // 标准载荷没有按钮标签；value 与 action 路由绑定只留在协议中。
	case "bot.online":
		action = "Account " + identity(payload.GetBotOnline().GetAccountDisplayName(), payload.GetBotOnline().GetAccountId()) + " is online"
	case "bot.offline":
		action = "Account " + Clean(payload.GetBotOffline().GetAccountId()) + " is offline"
	case "scheduled":
		action = "Scheduled task " + Clean(payload.GetScheduled().GetJobId()) + " triggered"
	case "bot.command_menu_ready":
		action = "Command menu is ready"
	default:
		action = "Event " + Clean(event.GetEventType())
	}

	return strings.TrimSpace(prefix + " " + action)
}
