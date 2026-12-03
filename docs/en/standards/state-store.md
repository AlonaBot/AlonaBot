# Core state uses GORM

Core state (internal/core/state) uses GORM rather than business SQL strings or string predicates such as Where("plugin_id = ?", id).

- Singular snake_case tables represent one object: install/pending_config/conversation_entry. Join tables combine names, e.g. plugin_adapter_permission. Model TableName selects tables; column tags select columns.
- Equality uses typed conditions. Single primary key: Where(clause.Eq{Column:clause.PrimaryColumn,Value:id}), including empty strings. Composite deletes carry keys, e.g. Delete(&adapterPermission{PluginID:p,AdapterInstanceID:i}). Partial-column matches use structs, e.g. Where(&conversationEntry{PluginID:p,ConversationKey:k}), without appended field-name strings.
- Struct conditions ignore zero values. GORM rejects wholly zero conditions; partial zeros broaden matches and can overdelete. Take with only an empty primary key adds no predicate and may return any row. Validate potentially empty required conditions at entry; use another representation for intentional zero matches.
- Primary-key overwrite: clause.OnConflict{UpdateAll:true}; duplicate no-op: clause.OnConflict{DoNothing:true}, without listing conflict/update columns.
- In transactions read by primary key, check conditions in Go (e.g. uncommitted), mutate then Save. Avoid struct Updates for false/0. Whole-table writes use Session(&gorm.Session{AllowGlobalUpdate:true}), not Where("1 = 1").
- Ranges/order/max use clause.Gte/clause.OrderByColumn and package constants for columns. Max reads one descending row instead of max()/coalesce(). Perform feasible sorting/aggregation in Go; add no GORM CLI/query generators.
- DDL lives in package *.sql files loaded by go:embed; initial migration is internal/core/state/schema.sql. Temporary abnormal-file test tables are exempt.
- PRAGMA reads/read-only pre-open checks are connection management and may use Go SQL strings.
- This applies to Core. Plugins' sdk/sqlitedb database/sql access is a product feature; official plugins choose through [plugin guide](https://alonabot.github.io/en/docs/develop/rules).
