package migration

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type previousChatKey struct{ adapter, chat string }

type previousSessions struct {
	chatTypes map[previousChatKey]string
	warnings  []slog.Attr
}

var migrationChatTypes = [...]string{"private", "group", "channel", "other"}
var oldSessionEscape = strings.NewReplacer("%", "%25", "#", "%23")
var oldSessionUnescape = strings.NewReplacer("%25", "%", "%23", "#")

// migrateSessionAddresses 转换旧目录、授权记录、按钮和菜单；任一错误由外层事务回滚。
func migrateSessionAddresses(tx *gorm.DB) ([]slog.Attr, error) {
	// 1. 固定旧平台目录供同群多个实例推断类型；目录行仍归最后观察到的实例。
	var chats []chatRecord
	if err := tx.Table("previous_chat").Find(&chats).Error; err != nil {
		return nil, fmt.Errorf("read previous chat directory: %w", err)
	}
	sessions := previousSessions{chatTypes: make(map[previousChatKey]string, len(chats))}
	for _, row := range chats {
		sessions.chatTypes[previousChatKey{row.AdapterID, row.ChatID}] = row.ChatType
	}
	for _, row := range chats {
		row.ChatID = sessions.target(row.AdapterID, row.ChatID, "chat")
		row.ChatType, _, _ = strings.Cut(row.ChatID, ":")
		if err := tx.Create(&row).Error; err != nil {
			return nil, fmt.Errorf("migrate chat %q: %w", row.ChatID, err)
		}
	}

	// 2. 先转换依赖会话身份的准入记录，再更新结构化目标及菜单主键。
	for _, migrate := range []func(*gorm.DB) error{sessions.profiles, sessions.denies, sessions.buttons, sessions.menus} {
		if err := migrate(tx); err != nil {
			return nil, err
		}
	}
	if err := tx.Exec(sessionAddressFinish).Error; err != nil {
		return nil, fmt.Errorf("drop previous chat directory: %w", err)
	}
	return sessions.warnings, nil
}

// identity 将平台前缀归入类型，其余平台使用目录记录。
func (s *previousSessions) identity(adapter, chat string) (string, string) {
	scene, id, found := strings.Cut(chat, ":")
	if found && id != "" {
		switch adapter {
		case "onebot11":
			switch scene {
			case "private", "group":
				return scene, id
			}
		case "qq":
			switch scene {
			case "group", "channel":
				return scene, id
			case "c2c":
				return "private", id
			case "dm":
				return "private", chat
			}
		}
	}
	switch chatType := s.chatTypes[previousChatKey{adapter, chat}]; chatType {
	case "private", "group", "channel":
		return chatType, chat
	default:
		return "", chat
	}
}

// warn 记录一个待管理员复核的旧值；提交事务后统一发布。
func (s *previousSessions) warn(table, original string) {
	s.warnings = append(s.warnings, slog.Group("record", "table", table, "original", original))
}

// targets 为准入记录生成等价的新地址。旧行缺少类型时覆盖全部四种类型。
func (s *previousSessions) targets(adapter, chat, table, original string) []string {
	chatType, id := s.identity(adapter, chat)
	if chatType != "" {
		return []string{chatType + ":" + id}
	}
	s.warn(table, original)
	targets := make([]string, 0, len(migrationChatTypes))
	for _, chatType := range migrationChatTypes {
		targets = append(targets, chatType+":"+id)
	}
	return targets
}

// target 转换只有一个结构化地址的行；未知会话标为 other。
func (s *previousSessions) target(adapter, chat, table string) string {
	chatType, id := s.identity(adapter, chat)
	if chatType == "" {
		s.warn(table, adapter+":"+chat)
		chatType = "other"
	}
	return chatType + ":" + id
}

// rewriteSession 解码旧平台会话并保留原话题及转义含义。
func (s *previousSessions) rewriteSession(instance, original, table string) ([]string, error) {
	adapter, rest, found := strings.Cut(original, ":")
	chat, thread, topic := strings.Cut(rest, "#")
	chatID, threadID := oldSessionUnescape.Replace(chat), oldSessionUnescape.Replace(thread)
	if !found || adapter == "" || chatID == "" || topic && threadID == "" ||
		oldSessionEscape.Replace(chatID) != chat || oldSessionEscape.Replace(threadID) != thread {
		return nil, fmt.Errorf("invalid previous %s session %q", table, original)
	}
	targets := s.targets(adapter, chatID, table, original)
	for i, chatID := range targets {
		targets[i] = message.SessionFromProto(&pb.Target{AdapterInstanceId: instance, ChatId: chatID, ThreadId: &threadID})
		if _, _, _, _, err := message.ParseSID(targets[i]); err != nil {
			return nil, fmt.Errorf("migrate %s session %q: %w", table, original, err)
		}
	}
	return targets, nil
}

// profiles 替换会话指定和黑白名单的键，原实例缺省指定保留。
func (s *previousSessions) profiles(tx *gorm.DB) error {
	var assignments []profileAssignment
	if err := tx.Where(clause.Neq{Column: "session", Value: ""}).Find(&assignments).Error; err != nil {
		return fmt.Errorf("read profile assignments: %w", err)
	}
	// 先删除全部旧键，避免旧 OneBot 11 平台名称恰为新实例名时撞上尚未改写的键。
	if len(assignments) != 0 {
		if err := tx.Where(clause.Neq{Column: "session", Value: ""}).Delete(&profileAssignment{}).Error; err != nil {
			return fmt.Errorf("replace profile assignment keys: %w", err)
		}
	}
	for _, row := range assignments {
		targets, err := s.rewriteSession(row.Instance, row.Session, "profile_assignment")
		if err != nil {
			return err
		}
		for _, session := range targets {
			row.Session = session
			if err := tx.Create(&row).Error; err != nil {
				return fmt.Errorf("migrate profile assignment %q: %w", session, err)
			}
		}
	}

	var access []profileSessionAccess
	if err := tx.Find(&access).Error; err != nil {
		return fmt.Errorf("read profile session access: %w", err)
	}
	for _, row := range access {
		sessions := make([]profileSession, 0, len(row.Sessions))
		seen := make(map[profileSession]bool, len(row.Sessions))
		for _, entry := range row.Sessions {
			targets, err := s.rewriteSession(entry.Instance, entry.Session, "profile_session_access")
			if err != nil {
				return err
			}
			for _, session := range targets {
				entry.Session = session
				if !seen[entry] {
					sessions = append(sessions, entry)
					seen[entry] = true
				}
			}
		}
		encoded, err := json.Marshal(sessions)
		if err != nil {
			return fmt.Errorf("encode profile session access %q: %w", row.ProfileID, err)
		}
		if err := tx.Model(&row).Update("sessions", string(encoded)).Error; err != nil {
			return fmt.Errorf("migrate profile session access %q: %w", row.ProfileID, err)
		}
	}
	return nil
}

// denies 将会话拒绝扩大到所有原本覆盖的类型，用户拒绝保持原样。
func (s *previousSessions) denies(tx *gorm.DB) error {
	filter := &globalDeny{SubjectType: "chat"}
	var rows []globalDeny
	if err := tx.Where(filter).Find(&rows).Error; err != nil {
		return fmt.Errorf("read global conversation denies: %w", err)
	}
	if len(rows) != 0 {
		if err := tx.Where(filter).Delete(&globalDeny{}).Error; err != nil {
			return fmt.Errorf("replace global conversation deny keys: %w", err)
		}
	}
	for _, row := range rows {
		for _, target := range s.targets(row.AdapterID, row.SubjectID, "global_deny", row.AdapterID+":"+row.SubjectID) {
			row.SubjectID = target
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
				return fmt.Errorf("migrate global conversation deny %q: %w", target, err)
			}
		}
	}
	return nil
}

// buttons 转换原令牌的聊天身份并保留实例、话题与期限。
func (s *previousSessions) buttons(tx *gorm.DB) error {
	var rows []buttonToken
	if err := tx.Find(&rows).Error; err != nil {
		return fmt.Errorf("read button tokens: %w", err)
	}
	for _, row := range rows {
		chat := s.target(row.AdapterID, row.ChatID, "button_token")
		if err := tx.Model(&row).Update("chat_id", chat).Error; err != nil {
			return fmt.Errorf("migrate button target %q: %w", chat, err)
		}
	}
	return nil
}

// menus 转换菜单的聊天字段及对应主键。平台缺省位置仍使用空聊天字段。
func (s *previousSessions) menus(tx *gorm.DB) error {
	// 1. 重建菜单聊天记录，主键与聊天字段一起迁移到新身份。
	var chats []commandMenuChat
	if err := tx.Find(&chats).Error; err != nil {
		return fmt.Errorf("read command menu chats: %w", err)
	}
	if len(chats) != 0 {
		if err := tx.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&commandMenuChat{}).Error; err != nil {
			return fmt.Errorf("replace command menu chat keys: %w", err)
		}
	}
	for _, row := range chats {
		chat := s.target(row.AdapterID, row.ChatID, "command_menu_chat")
		row.ID, row.ChatID = commandMenuKey(row.AdapterID, row.AccountID, chat), chat
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("migrate command menu chat %q: %w", chat, err)
		}
	}

	// 2. 只重建带聊天身份的位置记录，保留平台默认位置。
	var positions []commandMenuPosition
	if err := tx.Where(clause.Neq{Column: "chat_id", Value: ""}).Find(&positions).Error; err != nil {
		return fmt.Errorf("read command menu positions: %w", err)
	}
	if len(positions) != 0 {
		if err := tx.Where(clause.Neq{Column: "chat_id", Value: ""}).Delete(&commandMenuPosition{}).Error; err != nil {
			return fmt.Errorf("replace command menu position keys: %w", err)
		}
	}
	for _, row := range positions {
		chat := s.target(row.AdapterID, row.ChatID, "command_menu_position")
		key := commandMenuKey(row.AdapterID, row.AccountID, row.Scope, chat, row.UserID, row.LanguageCode)
		row.ID, row.ChatID = key, chat
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("migrate command menu position %q: %w", chat, err)
		}
	}
	return nil
}
