# Core 状态库不写 SQL

Core 状态库（`internal/core/state`）经 GORM 读写，业务的增删改查不写 SQL 文本，也不写 `Where("plugin_id = ?", id)` 这类字符串条件。

## 表模型与事务

- 各业务子包维护自己的表模型。跨包写入由根包开启事务，各子包接收同一个 `*gorm.DB` 并访问各自的表。职责见[状态归属](../architecture/state-ownership.md)。
- 表名用单数名词的 snake_case，一行表示一个对象，例如 `install`、`pending_config`、`conversation_entry`；关联两个对象的表用两者的名字相连，例如 `plugin_adapter_permission`。模型类型用 `TableName` 指向表名，列名写在 `column` 标签里。

## 等值条件与零值

- 等值条件不写字段名或列名。
  - 单主键表用 `Where(clause.Eq{Column: clause.PrimaryColumn, Value: id})`，主键为空串时同样精确匹配。
  - 按复合主键删除时让目标结构体带上主键值，例如 `Delete(&adapterPermission{PluginID: p, AdapterInstanceID: i})`。
  - 只按部分列匹配时用结构体条件，例如 `Where(&conversationEntry{PluginID: p, ConversationKey: k})`，不在后面追加 `"PluginID"` 这类字段名参数。
- 结构体条件忽略零值字段。全部字段为零时 GORM 拒绝执行，只有部分字段为零时条件会被放宽，删除时会删掉多余的行；目标结构体只带主键值、主键又为空时，`Take` 不加条件，会读到任意一行。可能为空的条件字段在入口校验非空；需要按零值匹配的条件不用结构体表达。

## 插入与更新

- 按主键覆盖写入用 `clause.OnConflict{UpdateAll: true}`，重复插入时不做事用 `clause.OnConflict{DoNothing: true}`，不列出冲突列和更新列。
- 更新在事务内按主键读出行，在 Go 中检查条件（例如「尚未提交」），修改字段后 `Save`；不用结构体 `Updates` 写 false、0 等零值。全表更新用 `Session(&gorm.Session{AllowGlobalUpdate: true})`，不写 `Where("1 = 1")`。

## 范围条件与排序

- 范围条件、排序与取最大值用 `clause` 结构（`clause.Gte`、`clause.OrderByColumn` 等），列名写成包内常量；取最大值按该列降序取一行，不写 `max()`、`coalesce()`。能在 Go 中完成的排序与聚合不写进查询。不引入 GORM CLI 等查询代码生成工具。

## DDL 与数据迁移

- 建表、索引等 DDL 放在 [`state/migration/migrations/`](../../../internal/core/state/migration/migrations/) 的 SQL 文件中，按[分目录规则](code-structure.md#sql-文件)嵌入。测试为构造异常文件临时建的表不在此列。
- Go 数据转换在 `state/migration` 内保留执行该版本时的表模型和键编码。业务模型新增列或改写主键时，旧迁移仍按当时的结构读写，避免访问尚未创建的列。

## 连接管理

- PRAGMA 回读与打开前的只读预检属于连接管理，可以在 Go 代码里写 SQL。

## 事务取消

- 事务返回 `sql.ErrTxDone` 且上下文已结束时，在事务入口保留 `ctx.Err()` 与原错误，确保两者仍可用 `errors.Is` 识别。上下文仍有效时，按事务故障处理。

## 适用范围

- 只约束 Core。插件经 `sdk/sqlitedb` 使用 `database/sql` 是面向插件作者的产品功能，官方插件按[插件开发规范](https://alonabot.github.io/docs/develop/rules)选择入口。
