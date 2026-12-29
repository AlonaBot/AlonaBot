package plugindata

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// Column 描述受管 SQLite 表的列元数据。
type Column struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	PK      bool   `json:"pk"`
	NotNull bool   `json:"notnull"`
	hidden  int
}

// Table 描述受管 SQLite 表及其行数、写权限和列定义。
type Table struct {
	Name     string   `json:"name"`
	Rows     int64    `json:"rows"`
	Writable bool     `json:"writable"`
	Columns  []Column `json:"columns"`
	rowid    string   // 选择未被真实列遮蔽的 SQLite 隐含主键名。
}

// TableList 返回受管数据库中的全部用户表。
type TableList struct {
	Tables []Table `json:"tables"`
}

// Row 表示单条表记录的隐含行标识与列值。
type Row struct {
	RowID  any            `json:"rowid"`
	Values map[string]any `json:"values"`
}

// RowList 返回分页后的表记录与匹配总数。
type RowList struct {
	Rows  []Row `json:"rows"`
	Total int64 `json:"total"`
}

// RowQuery 指定表记录的等值过滤、排序与分页条件。
type RowQuery struct {
	Where map[string][]string
	Order string
	Desc  bool
	Page  Page
}

// InsertedRow 返回新插入记录的 SQLite rowid。
type InsertedRow struct {
	RowID int64 `json:"rowid"`
}

// quoteIdentifier 转义并引用已选定的 SQLite 标识符，保留名称中的双引号。
func quoteIdentifier(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

// closeRows 关闭查询行并合并先前错误。
func closeRows(rows *sql.Rows, err error) error {
	return errors.Join(err, rows.Close())
}

// readSchema 读取受管 SQLite 的用户表及列元数据，按表属性与代次决定是否可写。
func readSchema(ctx context.Context, tx *sql.Tx, readonly bool, name string) ([]Table, error) {
	// 1. 查询用户表，按代次和表类型计算可写资格，记下可候选的 rowid。
	rows, err := tx.QueryContext(ctx, `SELECT name, type, wr FROM pragma_table_list WHERE schema='main' AND substr(name,1,7) != 'sqlite_' AND (? = '' OR name = ?) ORDER BY name`, name, name)
	if err != nil {
		return nil, err
	}
	tables := make([]Table, 0)
	for rows.Next() {
		var table Table
		var category string
		var withoutRowID int
		if err := rows.Scan(&table.Name, &category, &withoutRowID); err != nil {
			return nil, closeRows(rows, err)
		}
		table.Writable = !readonly && category == "table" && withoutRowID == 0 && !strings.HasPrefix(strings.ToLower(table.Name), "_alonabot_")
		if category == "table" && withoutRowID == 0 {
			table.rowid = "rowid"
		}
		tables = append(tables, table)
	}
	if err := closeRows(rows, rows.Err()); err != nil {
		return nil, err
	}

	// 2. 关闭表游标后读取列声明，找出未被同名列遮蔽的 rowid 别名；无可用别名时禁止写入。
	for i := range tables {
		table := &tables[i]
		columns, err := tx.QueryContext(ctx, `SELECT name, type, pk != 0, "notnull", hidden FROM pragma_table_xinfo(?) ORDER BY cid`, table.Name)
		if err != nil {
			return nil, err
		}
		table.Columns = make([]Column, 0)
		names := make([]string, 0)
		for columns.Next() {
			var column Column
			if err := columns.Scan(&column.Name, &column.Type, &column.PK, &column.NotNull, &column.hidden); err != nil {
				return nil, closeRows(columns, err)
			}
			table.Columns = append(table.Columns, column)
			names = append(names, strings.ToLower(column.Name))
		}
		if err := closeRows(columns, columns.Err()); err != nil {
			return nil, err
		}

		if table.rowid != "" {
			table.rowid = ""
			for _, alias := range []string{"rowid", "_rowid_", "oid"} {
				if !slices.Contains(names, alias) {
					table.rowid = alias
					break
				}
			}
			if table.rowid == "" {
				table.Writable = false
			}
		}
	}
	return tables, nil
}

// findTable 查找精确匹配名称的表，不存在时返回 sql.ErrNoRows。
func findTable(ctx context.Context, tx *sql.Tx, readonly bool, tableName string) (Table, error) {
	tables, err := readSchema(ctx, tx, readonly, tableName)
	if err != nil {
		return Table{}, err
	}
	for _, table := range tables {
		if table.Name == tableName {
			return table, nil
		}
	}
	return Table{}, sql.ErrNoRows
}

// ListTables 在只读事务中列出选定受管库的表、行数及列定义。
func (s *Service) ListTables(ctx context.Context, target Target) (TableList, error) {
	var out TableList
	err := s.withSelection(ctx, target, "list_tables", func(selected *selection) error {
		return runTransaction(ctx, selected, false, func(tx *sql.Tx) error {
			tables, err := readSchema(ctx, tx, selected.readonly, "")
			if err != nil {
				return err
			}
			for i := range tables {
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quoteIdentifier(tables[i].Name)).Scan(&tables[i].Rows); err != nil {
					return err
				}
			}
			out = TableList{Tables: tables}
			return nil
		})
	})
	return out, err
}

// ListRows 按表声明读取一页行值，返回 SQLite 值与可用的行标识。
func (s *Service) ListRows(ctx context.Context, target Target, tableName string, query RowQuery) (RowList, error) {
	var out RowList
	err := s.withSelection(ctx, target, "list_rows", func(selected *selection) error {
		return runTransaction(ctx, selected, false, func(tx *sql.Tx) error {
			table, err := findTable(ctx, tx, selected.readonly, tableName)
			if err != nil {
				return err
			}
			out, err = readRows(ctx, tx, table, query)
			return err
		})
	})
	return out, err
}

// readRows 在已选表上核对过滤、排序和分页条件后读取一页记录。
func readRows(ctx context.Context, tx *sql.Tx, table Table, query RowQuery) (RowList, error) {
	// 1. 从表声明选出可见列，核对分页和过滤条件。查询参数中的列名须来自这些列。
	offset, limit, err := normalizePage(query.Page)
	if err != nil {
		return RowList{}, err
	}
	names := make([]string, 0, len(table.Columns))
	for _, column := range table.Columns {
		if column.hidden != 1 {
			names = append(names, column.Name)
		}
	}
	var conditions []string
	var arguments []any
	for _, column := range slices.Sorted(maps.Keys(query.Where)) {
		if !slices.Contains(names, column) {
			return RowList{}, problem.Invalid("unknown column: " + column)
		}
		for _, value := range query.Where[column] {
			conditions = append(conditions, quoteIdentifier(column)+" = ?")
			arguments = append(arguments, value)
		}
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}

	// 2. 用同一过滤条件计算总行数，再按请求或 rowid 排序，查询当前页。
	var total int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quoteIdentifier(table.Name)+where, arguments...).Scan(&total); err != nil {
		return RowList{}, err
	}

	order := ""
	if query.Order != "" {
		if !slices.Contains(names, query.Order) {
			return RowList{}, problem.Invalid("unknown order column: " + query.Order)
		}
		order = " ORDER BY " + quoteIdentifier(query.Order)
		if query.Desc {
			order += " DESC"
		}
	} else if table.rowid != "" {
		order = " ORDER BY " + quoteIdentifier(table.rowid)
	}

	columns := make([]string, 0, len(names)+1)
	if table.rowid != "" {
		columns = append(columns, quoteIdentifier(table.rowid))
	} else {
		columns = append(columns, "NULL")
	}
	for _, name := range names {
		columns = append(columns, quoteIdentifier(name))
	}
	arguments = append(arguments, limit, offset)
	rows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(columns, ",")+" FROM "+quoteIdentifier(table.Name)+where+order+" LIMIT ? OFFSET ?", arguments...)
	if err != nil {
		return RowList{}, err
	}

	// 3. 将各行编码为行标识和列值；BLOB 以 Base64 表示，保留游标读取或关闭错误。
	result := make([]Row, 0)
	for rows.Next() {
		values := make([]any, len(names)+1)
		destinations := make([]any, len(values))
		for i := range values {
			destinations[i] = &values[i]
		}
		if err := rows.Scan(destinations...); err != nil {
			return RowList{}, closeRows(rows, err)
		}

		entry := Row{RowID: values[0], Values: make(map[string]any, len(names))}
		for i, name := range names {
			value := values[i+1]
			if blob, ok := value.([]byte); ok {
				value = map[string]string{"$base64": base64.StdEncoding.EncodeToString(blob)}
			}
			entry.Values[name] = value
		}
		result = append(result, entry)
	}
	return RowList{Rows: result, Total: total}, closeRows(rows, rows.Err())
}

// InsertRow 向指定可写表插入单行记录并返回新行标识。
func (s *Service) InsertRow(ctx context.Context, target Target, tableName string, values map[string]json.RawMessage) (InsertedRow, error) {
	var out InsertedRow
	err := s.withSelection(ctx, target, "insert_row", func(selected *selection) error {
		return runTransaction(ctx, selected, true, func(tx *sql.Tx) error {
			table, err := findTable(ctx, tx, selected.readonly, tableName)
			if err != nil {
				return err
			}
			if !table.Writable {
				return problem.Denied("table is read-only")
			}
			columns, arguments, err := prepareRowColumns(table, values)
			if err != nil {
				return err
			}

			statement := "INSERT INTO " + quoteIdentifier(table.Name) + " DEFAULT VALUES"
			if len(columns) > 0 {
				statement = "INSERT INTO " + quoteIdentifier(table.Name) + " (" + strings.Join(columns, ",") + ") VALUES (" + strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",") + ")"
			}
			var rowID int64
			if err := tx.QueryRowContext(ctx, statement+" RETURNING "+quoteIdentifier(table.rowid), arguments...).Scan(&rowID); err != nil {
				return err
			}
			out = InsertedRow{RowID: rowID}
			selected.audit = []any{"plugin_id", selected.id, "table", table.Name, "rowid", rowID}
			return nil
		})
	})
	return out, err
}

// UpdateRow 按行标识更新指定可写表的列值，无匹配记录时返回未找到。
func (s *Service) UpdateRow(ctx context.Context, target Target, tableName string, rowID int64, values map[string]json.RawMessage) error {
	return s.withSelection(ctx, target, "update_row", func(selected *selection) error {
		return runTransaction(ctx, selected, true, func(tx *sql.Tx) error {
			table, err := findTable(ctx, tx, selected.readonly, tableName)
			if err != nil {
				return err
			}
			if !table.Writable {
				return problem.Denied("table is read-only")
			}
			columns, arguments, err := prepareRowColumns(table, values)
			if err != nil {
				return err
			}
			if len(columns) == 0 {
				return problem.Invalid("at least one column is required")
			}
			for i := range columns {
				columns[i] += " = ?"
			}
			arguments = append(arguments, rowID)
			result, err := tx.ExecContext(ctx, "UPDATE "+quoteIdentifier(table.Name)+" SET "+strings.Join(columns, ",")+" WHERE "+quoteIdentifier(table.rowid)+" = ?", arguments...)
			if err := checkAffected(result, err); err != nil {
				return err
			}
			selected.audit = []any{"plugin_id", selected.id, "table", table.Name, "rowid", rowID}
			return nil
		})
	})
}

// DeleteRow 按行标识删除指定可写表的单条记录，无匹配记录时返回未找到。
func (s *Service) DeleteRow(ctx context.Context, target Target, tableName string, rowID int64) error {
	return s.withSelection(ctx, target, "delete_row", func(selected *selection) error {
		return runTransaction(ctx, selected, true, func(tx *sql.Tx) error {
			table, err := findTable(ctx, tx, selected.readonly, tableName)
			if err != nil {
				return err
			}
			if !table.Writable {
				return problem.Denied("table is read-only")
			}
			result, err := tx.ExecContext(ctx, "DELETE FROM "+quoteIdentifier(table.Name)+" WHERE "+quoteIdentifier(table.rowid)+" = ?", rowID)
			if err := checkAffected(result, err); err != nil {
				return err
			}
			selected.audit = []any{"plugin_id", selected.id, "table", table.Name, "rowid", rowID}
			return nil
		})
	})
}

// prepareRowColumns 校验可写普通列名并将 JSON 编辑值转换为 SQLite 绑定参数。
func prepareRowColumns(table Table, values map[string]json.RawMessage) ([]string, []any, error) {
	if values == nil {
		return nil, nil, problem.Invalid("values object is required")
	}
	names := slices.Sorted(maps.Keys(values))
	columns := make([]string, 0, len(names))
	arguments := make([]any, 0, len(names))
	for _, name := range names {
		index := slices.IndexFunc(table.Columns, func(c Column) bool { return c.Name == name && c.hidden == 0 })
		if index < 0 {
			return nil, nil, problem.Invalid("unknown or generated column: " + name)
		}
		value, err := decodeValue(values[name])
		if err != nil {
			return nil, nil, err
		}
		columns = append(columns, quoteIdentifier(name))
		arguments = append(arguments, value)
	}
	return columns, arguments, nil
}

// checkAffected 核对单行写操作的受影响行数，无匹配时返回未找到。
func checkAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// decodeValue 将 JSON 编辑值转换为 SQLite 参数，拒绝不支持的类型。
func decodeValue(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, problem.Invalid(err.Error())
	}

	switch v := value.(type) {
	case map[string]any:
		encoded, ok := v["$base64"].(string)
		if !ok || len(v) != 1 {
			return nil, problem.Invalid("BLOB must contain only $base64")
		}
		blob, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, problem.Invalid(err.Error())
		}
		return blob, nil
	case json.Number:
		if integer, err := v.Int64(); err == nil {
			return integer, nil
		}
		number, err := v.Float64()
		if err != nil {
			return nil, problem.Invalid(err.Error())
		}
		return number, nil
	case []any:
		return nil, problem.Invalid("array is not a SQLite value")
	case nil, string, bool:
		return value, nil
	default:
		return nil, fmt.Errorf("unsupported SQLite value %T", value)
	}
}
