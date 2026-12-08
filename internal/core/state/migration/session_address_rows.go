package migration

import "encoding/json"

// 这些表结构对应版本 5 执行时的列与主键，业务模型的后续修订不参与历史转换。

type profileSession struct {
	Instance string `json:"instance"`
	Session  string `json:"session"`
}

type chatRecord struct {
	InstanceID                 string `gorm:"primaryKey"`
	ChatID                     string `gorm:"primaryKey"`
	ChatType, Title, AdapterID string
	FirstSeen, LastSeen        int64
}

// TableName 返回会话目录迁移定义的表名。
func (chatRecord) TableName() string { return "chat" }

type profileAssignment struct {
	Instance  string `gorm:"column:instance;primaryKey"`
	Session   string `gorm:"column:session;primaryKey"`
	ProfileID string `gorm:"column:profile_id"`
}

// TableName 指定配置文件的会话指定表。
func (profileAssignment) TableName() string { return "profile_assignment" }

type profileSessionAccess struct {
	ProfileID string           `gorm:"column:profile_id;primaryKey"`
	Mode      string           `gorm:"column:mode"`
	Sessions  []profileSession `gorm:"column:sessions;serializer:json"`
}

// TableName 指定会话访问设置表。
func (profileSessionAccess) TableName() string { return "profile_session_access" }

type globalDeny struct {
	SubjectType string `gorm:"column:kind;primaryKey"`
	AdapterID   string `gorm:"column:adapter_id;primaryKey"`
	SubjectID   string `gorm:"column:subject_id;primaryKey"`
}

// TableName 指定全局禁止表。
func (globalDeny) TableName() string { return "global_deny" }

type buttonToken struct {
	Token               string `gorm:"column:token;primaryKey"`
	Purpose             string `gorm:"column:purpose"` // plugin 绑定插件路由，confirm 绑定 Core 确认记录
	PluginID            string `gorm:"column:plugin_id"`
	RouteID             string `gorm:"column:route_id"`
	ActionID            string `gorm:"column:action_id"`
	ActionSchemaVersion uint32 `gorm:"column:action_schema_version"`
	GenerationID        string `gorm:"column:generation_id"`
	AdapterID           string `gorm:"column:adapter_id"`
	InstanceID          string `gorm:"column:instance_id"`
	AccountID           string `gorm:"column:account_id"`
	ChatID              string `gorm:"column:chat_id"`
	ThreadID            string `gorm:"column:thread_id"` // 空串表示无话题，与 Target.GetThreadId 一致
	Value               string `gorm:"column:value"`
	ExpiresAt           int64  `gorm:"column:expires_at"` // Unix 毫秒
}

// TableName 指定按钮映射表。
func (buttonToken) TableName() string { return "button_token" }

type commandMenuChat struct {
	ID        string `gorm:"column:id;primaryKey"`
	AdapterID string `gorm:"column:adapter_id"`
	AccountID string `gorm:"column:account_id"`
	ChatID    string `gorm:"column:chat_id"`
	Active    bool   `gorm:"column:active"`
}

// TableName 指定账号聊天关系表。
func (commandMenuChat) TableName() string { return "command_menu_chat" }

type commandMenuPosition struct {
	ID            string `gorm:"column:id;primaryKey"`
	AdapterID     string `gorm:"column:adapter_id"`
	AccountID     string `gorm:"column:account_id"`
	Scope         string `gorm:"column:scope"`
	ChatID        string `gorm:"column:chat_id"`
	UserID        string `gorm:"column:user_id"`
	LanguageCode  string `gorm:"column:language_code"`
	Mode          string `gorm:"column:mode"`
	OwnerPluginID string `gorm:"column:owner_plugin_id"`
}

// TableName 指定菜单位置表。
func (commandMenuPosition) TableName() string { return "command_menu_position" }

// commandMenuKey 按版本 5 的完整字段顺序编码菜单主键，保留空字段的位置。
func commandMenuKey(parts ...string) string {
	encoded, _ := json.Marshal(parts) // 字符串切片始终可编码。
	return string(encoded)
}
