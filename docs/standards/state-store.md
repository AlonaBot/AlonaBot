# Core 状态库不写 SQL

本页规定怎样读写 Core 状态库，面向修改 `internal/core/state` 的贡献者。
更新时机：GORM 用法、表模型归属或 SQL 文件的例外变化时。

Core 状态库经 GORM 读写。业务的增删改查不写 SQL 文本，也不写 `Where("plugin_id = ?", id)` 这类字符串条件。

本页只约束 Core。插件可以经 `sdk/sqlitedb` 使用 `database/sql`，官方插件按[插件开发规范](https://alonabot.github.io/docs/develop/rules)选择入口。

## 表模型与事务

- 每个业务子包维护自己的表模型，职责见[状态归属](../architecture/state-ownership.md)。
- 需要写多个子包的表时，由根包开启事务，各子包接收同一个 `*gorm.DB`，只访问自己的表。
- 表名用 snake_case 的单数名词，一行表示一个对象，例如 `install`、`pending_config`、`conversation_entry`。关联两个对象的表把两者的名字相连，例如 `plugin_adapter_permission`。
- 模型类型用 `TableName` 返回表名，列名写在 `column` 标签里。

事务返回 `sql.ErrTxDone` 而且上下文已经结束时，在事务入口同时保留 `ctx.Err()` 与原错误，两者都能用 `errors.Is` 识别。上下文仍然有效时，按事务故障处理。

## 等值条件与零值

等值条件不写字段名或列名：

| 情况 | 写法 |
| --- | --- |
| 单主键的表 | `Where(clause.Eq{Column: clause.PrimaryColumn, Value: id})`，主键为空串时同样精确匹配 |
| 按复合主键删除 | 目标结构体带上主键值，例如 `Delete(&adapterPermission{PluginID: p, AdapterInstanceID: i})` |
| 只匹配部分列 | 结构体条件，例如 `Where(&conversationEntry{PluginID: p, ConversationKey: k})`，不在后面追加 `"PluginID"` 这类字段名参数 |

**结构体条件会忽略零值字段**，可能读到或删除不该匹配的行：

- 只有部分字段为零时，条件被放宽，删除会删掉多余的行。
- 目标结构体只带主键值而主键为空时，`Take` 没有条件，会读到任意一行。
- 全部字段为零时，GORM 拒绝执行。

所以在入口检查可能为空的条件字段。需要匹配零值时，不用结构体表达。

## 插入与更新

- 按主键覆盖写入用 `clause.OnConflict{UpdateAll: true}`，重复插入时跳过用 `clause.OnConflict{DoNothing: true}`，不列出冲突列和更新列。
- 更新时，在事务内按主键读出行，在 Go 中检查条件（例如「尚未提交」），修改字段后 `Save`。不用结构体 `Updates` 写入 false、0 等零值，它会跳过这些字段。
- 替换一行中主键以外的全部列时，可以用 `Select("*").Updates(value)`，它会写入零值。`value` 的类型不含主键字段，例如 `RuntimeStatus`。
- 更新全表用 `Session(&gorm.Session{AllowGlobalUpdate: true})`，不写 `Where("1 = 1")`。

## 范围条件与排序

- 范围条件、排序与取最大值用 `clause` 结构，例如 `clause.Gte`、`clause.OrderByColumn`，列名写成包内常量。
- 取最大值时按该列降序取一行，不写 `max()`、`coalesce()`。
- 能在 Go 中完成的排序与聚合不写进查询。
- 不引入 GORM CLI 等查询代码生成工具。

## 可以写 SQL 的地方

- **建表、索引等 DDL** 放在 [`state/migration/migrations/`](../../internal/core/state/migration/migrations/) 的 SQL 文件中，按[分目录规则](code-structure.md#sql-文件)嵌入。
- **测试**为构造异常文件而临时建表。
- **连接管理**：读取 PRAGMA，以及打开数据库前的只读检查。

迁移中的 Go 数据转换留在 `state/migration` 内，使用执行该版本时的表模型和键编码。业务模型以后新增列或改写主键时，旧迁移不会访问尚未创建的列。
