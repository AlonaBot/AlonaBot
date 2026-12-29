package plugindata

import (
	"context"
	"database/sql"
	"encoding/base64"
	"time"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/kv"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// KVEntry 描述一条受管 KV 记录的元数据。
type KVEntry struct {
	Key       string    `json:"key"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updated_at"`
}

// KVList 返回分页后的 KV 条目与匹配总数。
type KVList struct {
	Items []KVEntry `json:"items"`
	Total int64     `json:"total"`
}

// KVValue 表示单条 KV 的二进制与可选 UTF-8 文本视图。
type KVValue struct {
	ValueBase64 string  `json:"value_base64"`
	Text        *string `json:"text,omitempty"`
}

// KVWrite 指定写入单条 KV 时二选一的编码载荷。
type KVWrite struct {
	ValueBase64 *string `json:"value_base64"`
	Text        *string `json:"text"`
}

// ListKV 按键前缀与页参数从选定的受管库读取 KV 条目。
func (s *Service) ListKV(ctx context.Context, target Target, prefix string, page Page) (KVList, error) {
	var out KVList
	err := s.withSelection(ctx, target, "list_kv", func(selected *selection) error {
		// 1. 核对页参数和 UTF-8 键前缀，供同一次读事务中的两个查询使用。
		offset, limit, err := normalizePage(page)
		if err != nil {
			return err
		}
		if !utf8.ValidString(prefix) {
			return problem.Invalid("KV prefix must be UTF-8")
		}

		// 2. 在同一数据库快照中按字节前缀计算总量、读取本页并转换时间戳。
		return runTransaction(ctx, selected, false, func(tx *sql.Tx) error {
			const condition = " WHERE substr(CAST(key AS BLOB),1,?) = ?"
			var total int64
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+kv.Table+condition, len(prefix), []byte(prefix)).Scan(&total); err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, "SELECT key,length(value),updated_at FROM "+kv.Table+condition+" ORDER BY key LIMIT ? OFFSET ?", len(prefix), []byte(prefix), limit, offset)
			if err != nil {
				return err
			}

			items := make([]KVEntry, 0)
			for rows.Next() {
				var item KVEntry
				var millis int64
				if err := rows.Scan(&item.Key, &item.Size, &millis); err != nil {
					return closeRows(rows, err)
				}
				item.UpdatedAt = time.UnixMilli(millis).UTC()
				items = append(items, item)
			}
			if err := closeRows(rows, rows.Err()); err != nil {
				return err
			}
			out = KVList{Items: items, Total: total}
			return nil
		})
	})
	return out, err
}

// GetKV 校验键后读取单条 KV 的二进制与可选 UTF-8 文本。
func (s *Service) GetKV(ctx context.Context, target Target, key string) (KVValue, error) {
	var out KVValue
	err := s.withSelection(ctx, target, "get_kv", func(selected *selection) error {
		if err := kv.CheckKey(key); err != nil {
			return problem.Invalid(err.Error())
		}
		return runTransaction(ctx, selected, false, func(tx *sql.Tx) error {
			var value []byte
			if err := tx.QueryRowContext(ctx, "SELECT value FROM "+kv.Table+" WHERE key = ?", key).Scan(&value); err != nil {
				return err
			}
			out = KVValue{ValueBase64: base64.StdEncoding.EncodeToString(value)}
			if utf8.Valid(value) {
				text := string(value)
				out.Text = &text
			}
			return nil
		})
	})
	return out, err
}

// PutKV 校验键和值后在写事务中插入或更新单条 KV，并记录审计字段。
func (s *Service) PutKV(ctx context.Context, target Target, key string, input KVWrite) error {
	return s.withSelection(ctx, target, "put_kv", func(selected *selection) error {
		if err := kv.CheckKey(key); err != nil {
			return problem.Invalid(err.Error())
		}
		return runTransaction(ctx, selected, true, func(tx *sql.Tx) error {
			if (input.ValueBase64 == nil) == (input.Text == nil) {
				return problem.Invalid("provide exactly one of value_base64 or text")
			}

			var value []byte
			if input.Text != nil {
				value = []byte(*input.Text)
			} else {
				var err error
				value, err = base64.StdEncoding.DecodeString(*input.ValueBase64)
				if err != nil {
					return problem.Invalid(err.Error())
				}
			}
			if err := kv.CheckValue(value); err != nil {
				return problem.Invalid(err.Error())
			}

			if _, err := tx.ExecContext(ctx, "INSERT INTO "+kv.Table+" (key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at", key, value, time.Now().UnixMilli()); err != nil {
				return err
			}
			selected.audit = []any{"plugin_id", selected.id, "key", key}
			return nil
		})
	})
}

// DeleteKV 校验键后删除单条 KV，无匹配记录时返回未找到。
func (s *Service) DeleteKV(ctx context.Context, target Target, key string) error {
	return s.withSelection(ctx, target, "delete_kv", func(selected *selection) error {
		if err := kv.CheckKey(key); err != nil {
			return problem.Invalid(err.Error())
		}
		return runTransaction(ctx, selected, true, func(tx *sql.Tx) error {
			result, err := tx.ExecContext(ctx, "DELETE FROM "+kv.Table+" WHERE key = ?", key)
			if err := checkAffected(result, err); err != nil {
				return err
			}
			selected.audit = []any{"plugin_id", selected.id, "key", key}
			return nil
		})
	})
}
