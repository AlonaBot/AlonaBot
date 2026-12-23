package router

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/command"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const (
	maxMenuCommands    = 100
	maxMenuName        = 32
	maxMenuDescription = 256
)

// checkMenu 按读写操作核验菜单作用域和条目，默认菜单只允许 Core 使用。
func checkMenu(menu *pb.CommandMenu, writing, allowDefault bool) error {
	// 1. 核对菜单作用域和语言；读取与删除无需提交条目。
	invalid := func(message string) error { return menuError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, message) }
	scope := menu.GetScope()
	switch command.MenuScopeType(scope.GetType()) {
	case command.MenuDefault:
		if !allowDefault || scope.GetChatId() != "" || scope.GetUserId() != "" {
			return invalid("default menu scope is reserved for Core")
		}
	case command.MenuChat, command.MenuAdministrators:
		if scope.GetChatId() == "" || scope.GetUserId() != "" {
			return invalid("chat menu scope requires chat_id and no user_id")
		}
	case command.MenuMember:
		if scope.GetChatId() == "" || scope.GetUserId() == "" {
			return invalid("chat_member menu scope requires chat_id and user_id")
		}
	default:
		return invalid("invalid command menu scope")
	}

	if scope.GetChatId() != "" {
		sid := message.SessionFromProto(&pb.Target{AdapterInstanceId: "menu", ChatId: scope.GetChatId()})
		if _, _, _, _, err := message.ParseSID(sid); err != nil {
			return invalid("command menu chat_id must use type:chat_id")
		}
	}

	language := menu.GetLanguageCode()
	if language != "" && (len(language) != 2 || language[0] < 'a' || language[0] > 'z' || language[1] < 'a' || language[1] > 'z') {
		return invalid("menu language_code must be empty or two lowercase ASCII letters")
	}
	if !writing {
		return nil
	}

	// 2. 写入前检查整组条目，包括名称字符、重复项与描述长度。
	if len(menu.Commands) > maxMenuCommands {
		return invalid(fmt.Sprintf("command menu has %d commands; maximum is %d", len(menu.Commands), maxMenuCommands))
	}
	names := make(map[string]bool)
	for _, command := range menu.Commands {
		name := command.GetName()
		if !validMenuName(name) {
			return invalid(fmt.Sprintf("invalid menu command name %q", name))
		}
		if names[name] {
			return invalid(fmt.Sprintf("duplicate menu command %q", name))
		}
		names[name] = true
		description := command.GetDescription()
		if !utf8.ValidString(description) || utf8.RuneCountInString(description) == 0 || utf8.RuneCountInString(description) > maxMenuDescription {
			return invalid(fmt.Sprintf("invalid menu description for %q", name))
		}
	}
	return nil
}

// validMenuName 判断名称能否写入平台菜单：1 至 32 个小写 ASCII 字母、数字或下划线。
func validMenuName(name string) bool {
	return name != "" && len(name) <= maxMenuName && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_") == ""
}

// localizedMenus 在平台写入前完成 locale 映射、冲突与整份菜单检查。
func localizedMenus(scope *pb.CommandMenuScope, commands []*pb.CommandMenuItem) ([]*pb.CommandMenu, error) {
	// 1. 将各命令的 locale 折叠为平台语言，遇到同语言不同描述时报错。
	languages := map[string]bool{"": true}
	translations := make([]map[string]string, len(commands))
	for i, command := range commands {
		translations[i] = make(map[string]string)
		locales := make([]string, 0, len(command.Descriptions))
		for locale := range command.Descriptions {
			locales = append(locales, locale)
		}
		slices.Sort(locales)
		for _, locale := range locales {
			language, _, _ := strings.Cut(locale, "-")
			language = strings.ToLower(language)
			description := command.Descriptions[locale]
			if previous, exists := translations[i][language]; exists && previous != description {
				return nil, menuError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, fmt.Sprintf("conflicting menu descriptions for %q in language %q", command.Name, language))
			}
			translations[i][language] = description
			languages[language] = true
		}
	}

	// 2. 按语言顺序构造整份菜单，按需选用英文描述或命令名。
	ordered := make([]string, 0, len(languages))
	for language := range languages {
		ordered = append(ordered, language)
	}
	slices.Sort(ordered)

	var menus []*pb.CommandMenu
	for _, language := range ordered {
		menu := &pb.CommandMenu{Scope: proto.CloneOf(scope), LanguageCode: language}
		for i, command := range commands {
			description := translations[i][language]
			if description == "" {
				description = command.Descriptions["en-US"]
			}
			if description == "" {
				description = command.Name
			}

			// 非法 UTF-8 留给 checkMenu 报错，避免转成 rune 后掩盖错误。
			if utf8.RuneCountInString(description) > maxMenuDescription && utf8.ValidString(description) {
				description = string([]rune(description)[:maxMenuDescription-1]) + "…"
			}
			menu.Commands = append(menu.Commands, &pb.CommandMenuEntry{Name: command.Name, Description: description})
		}

		if err := checkMenu(menu, true, false); err != nil {
			return nil, err
		}
		menus = append(menus, menu)
	}
	return menus, nil
}

// publishAutomaticMenus 计算各会话和语言需要的自动菜单，全部通过检查后再对账到平台。
func (r *Router) publishAutomaticMenus(ctx context.Context, worker *commandSync, positions []chat.CommandMenuPosition) error {
	// 1. 完整计算并检查所有聊天；非法命令或语言冲突保留已有远端菜单。
	var desired []*pb.CommandMenu
	languages := map[string]bool{"": true}
	chatIDs := make([]string, 0, len(worker.chats))
	for id, chat := range worker.chats {
		if chat.Active {
			chatIDs = append(chatIDs, id)
		}
	}
	slices.Sort(chatIDs)
	for _, chatID := range chatIDs {
		commands, err := r.commandMenuForTarget(ctx, worker.instance, menuTarget(worker, chatID))
		if err != nil {
			return err
		}
		menus, err := localizedMenus(&pb.CommandMenuScope{Type: menuScopeChat, ChatId: chatID}, commands)
		if err != nil {
			return err
		}
		for _, menu := range menus {
			languages[menu.LanguageCode] = true
		}
		desired = append(desired, menus...)
	}
	// 受管全局菜单始终为空，包含已知历史 default 语言。
	for _, position := range positions {
		if position.Scope == menuScopeDefault {
			languages[position.LanguageCode] = true
		}
	}
	ordered := make([]string, 0, len(languages))
	for language := range languages {
		ordered = append(ordered, language)
	}
	slices.Sort(ordered)
	for _, language := range ordered {
		desired = append(desired, &pb.CommandMenu{Scope: &pb.CommandMenuScope{Type: menuScopeDefault}, LanguageCode: language})
	}

	// 2. 跳过本 Session 的成功内容快照；单个成功回执立即记账再保存快照。
	written := make(map[string]bool)
	for _, menu := range desired {
		if err := ctx.Err(); err != nil {
			return err
		}
		position := menuPosition(worker, menu, command.ModeAuto, "")
		key := chat.CommandMenuKey(position.Scope, position.ChatID, position.UserID, position.LanguageCode)
		if chatID := menu.GetScope().GetChatId(); chatID != "" {
			chat, exists, err := r.menuStore.Chat.MenuChat(ctx, worker.instance.AdapterID(), worker.instance.AccountID(), chatID)
			if err != nil {
				return err
			}
			if exists && !chat.Active {
				delete(worker.published, key)
				continue
			}
			commands, err := r.commandMenuForTarget(ctx, worker.instance, menuTarget(worker, chatID))
			if err != nil {
				return err
			}
			current, err := localizedMenus(menu.Scope, commands)
			if err != nil {
				return err
			}
			menu.Commands = nil
			for _, candidate := range current {
				if candidate.LanguageCode == menu.LanguageCode {
					menu.Commands = candidate.Commands
					break
				}
			}
		}
		if proto.Equal(worker.published[key], menu) {
			written[key] = true
			continue
		}
		// 请求失败或结果未知、记账失败都使旧快照失效，下一次变化可重新发布。
		delete(worker.published, key)
		if _, failure := worker.controller.CommandMenu(ctx, "set", menu); failure != nil {
			return &wire.CallError{ErrorInfo: failure}
		}
		if err := r.menuStore.Chat.SaveMenuPosition(context.WithoutCancel(ctx), position); err != nil {
			return err
		}
		worker.published[key] = proto.CloneOf(menu)
		written[key] = true
	}

	// 3. 清理失效的 scope 与语言；离群的目标保留记录，等待重入恢复。
	for _, position := range positions {
		key := chat.CommandMenuKey(position.Scope, position.ChatID, position.UserID, position.LanguageCode)
		if written[key] {
			continue
		}
		if position.ChatID != "" && !worker.chats[position.ChatID].Active {
			continue
		}
		if err := r.deleteMenuPosition(ctx, worker, position); err != nil {
			return err
		}
	}
	return nil
}
