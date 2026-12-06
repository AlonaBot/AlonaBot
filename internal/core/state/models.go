package state

import "database/sql"

// clause 使用的列名与下方模型标签保持一致。
const (
	columnSeq        = "seq"
	columnInstallSeq = "install_seq"
)

type schemaVersion struct {
	Version int `gorm:"column:version"`
}

// TableName 返回数据库 schema 版本表名。
func (schemaVersion) TableName() string { return "schema_version" }

type installation struct {
	Install    `gorm:"embedded"`
	InstallSeq int64 `gorm:"column:install_seq"`
	CreatedAt  int64 `gorm:"column:created_at;autoCreateTime:false"` // 毫秒，由调用方显式赋值
}

// TableName 返回已安装组件使用的表名。
func (installation) TableName() string { return "install" }

type generation struct {
	GenerationID      string `gorm:"column:generation_id;primaryKey"`
	PluginID          string `gorm:"column:plugin_id"`
	ConfigCorrections string `gorm:"column:config_corrections"`
	ConfigSnapshot    string `gorm:"column:config_snapshot"`
	CreatedAt         int64  `gorm:"column:created_at;autoCreateTime:false"` // 毫秒
	CommittedAt       *int64 `gorm:"column:committed_at"`                    // NULL 表示尚未提交
}

// TableName 返回候选和已提交代次共用的表名。
func (generation) TableName() string { return "generation" }

type pluginState struct {
	PluginID         string         `gorm:"column:plugin_id;primaryKey"`
	ActiveGeneration sql.NullString `gorm:"column:active_generation"`
	Enabled          bool           `gorm:"column:enabled"`
}

// TableName 返回组件启用标记和活跃代次指针的表名。
func (pluginState) TableName() string { return "plugin_state" }

type pendingConfig struct {
	PendingConfig   `gorm:"embedded"`
	UpdatedAtMillis int64 `gorm:"column:updated_at;autoUpdateTime:false"` // 毫秒，保留显式零值
}

// TableName 返回待生效配置使用的表名。
func (pendingConfig) TableName() string { return "pending_config" }

type adapterCursor struct {
	InstanceID string `gorm:"column:instance_id;primaryKey"`
	PluginID   string `gorm:"column:plugin_id"`
	Cursor     []byte `gorm:"column:cursor"`
	UpdatedAt  int64  `gorm:"column:updated_at;autoUpdateTime:false"` // 毫秒
}

// TableName 返回 Adapter 实例游标使用的表名。
func (adapterCursor) TableName() string { return "adapter_cursor" }

type adapterPermission struct {
	PluginID          string `gorm:"column:plugin_id;primaryKey"`
	AdapterInstanceID string `gorm:"column:adapter_instance_id;primaryKey"`
}

// TableName 返回插件实例发信许可使用的表名。
func (adapterPermission) TableName() string { return "plugin_adapter_permission" }

type conversationEntry struct {
	ConversationEntry `gorm:"embedded"`
	PluginID          string `gorm:"column:plugin_id;primaryKey"`
	ConversationKey   string `gorm:"column:conversation_key;primaryKey"`
	CreatedAt         int64  `gorm:"column:created_at;autoCreateTime:false"` // 毫秒
}

// TableName 返回持久会话条目使用的表名。
func (conversationEntry) TableName() string { return "conversation_entry" }
