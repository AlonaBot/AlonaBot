package data

import (
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/kv"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// DataKVRequest 在 ServeMux 规范化路径前接收不透明的键；管理认证与 CSRF 已完成。
func (s *Handler) DataKVRequest(w http.ResponseWriter, r *http.Request, path string) bool {
	if r.Method != "GET" && r.Method != "HEAD" && r.Method != "PUT" && r.Method != "DELETE" {
		return false
	}
	parts := strings.SplitN(path, "/", 4)
	if len(parts) != 4 || parts[1] != "data" || parts[2] != "kv" {
		return false
	}
	id, err := url.PathUnescape(parts[0])
	if err != nil {
		response.Respond(w, nil, problem.Invalid(err.Error()))
		return true
	}
	key, err := url.PathUnescape(parts[3])
	if err != nil {
		response.Respond(w, nil, problem.Invalid(err.Error()))
		return true
	}
	r.SetPathValue("id", id)
	r.SetPathValue("key", key)
	s.dataHandler(s.dataKV)(w, r)
	return true
}

// dataKVList 按键前缀与页参数从选定的受管库读取 KV 条目。
func (s *Handler) dataKVList(r *http.Request, selected *dataSelection) (any, error) {
	// 1. 核对页参数和 UTF-8 键前缀，供同一次读事务中的两个查询使用。
	offset, limit, err := dataPage(r.URL.Query())
	if err != nil {
		return nil, err
	}
	prefix := r.URL.Query().Get("prefix")
	if !utf8.ValidString(prefix) {
		return nil, problem.Invalid("KV prefix must be UTF-8")
	}

	// 2. 在同一数据库快照中按字节前缀计算总量、读取本页，再转换为管理响应。
	return dataTransaction(r, selected, false, func(tx *sql.Tx) (any, error) {
		const condition = " WHERE substr(CAST(key AS BLOB),1,?) = ?"
		var total int64
		if err := tx.QueryRowContext(r.Context(), "SELECT count(*) FROM "+kv.Table+condition, len(prefix), []byte(prefix)).Scan(&total); err != nil {
			return nil, err
		}
		rows, err := tx.QueryContext(r.Context(), "SELECT key,length(value),updated_at FROM "+kv.Table+condition+" ORDER BY key LIMIT ? OFFSET ?", len(prefix), []byte(prefix), limit, offset)
		if err != nil {
			return nil, err
		}

		type entry struct {
			Key       string    `json:"key"`
			Size      int64     `json:"size"`
			UpdatedAt time.Time `json:"updated_at"`
		}
		items := make([]entry, 0)
		for rows.Next() {
			var item entry
			var millis int64
			if err := rows.Scan(&item.Key, &item.Size, &millis); err != nil {
				return nil, closeDataRows(rows, err)
			}
			item.UpdatedAt = time.UnixMilli(millis).UTC()
			items = append(items, item)
		}
		return struct {
			Items []entry `json:"items"`
			Total int64   `json:"total"`
		}{items, total}, closeDataRows(rows, rows.Err())
	})
}

// dataKV 校验键后，在选定的数据库事务中读取、写入或删除单条 KV。
func (s *Handler) dataKV(r *http.Request, selected *dataSelection) (any, error) {
	key := r.PathValue("key")
	if err := kv.CheckKey(key); err != nil {
		return nil, problem.Invalid(err.Error())
	}

	write := r.Method == "PUT" || r.Method == "DELETE"
	return dataTransaction(r, selected, write, func(tx *sql.Tx) (any, error) {
		switch r.Method {
		case "GET", "HEAD":
			var value []byte
			if err := tx.QueryRowContext(r.Context(), "SELECT value FROM "+kv.Table+" WHERE key = ?", key).Scan(&value); err != nil {
				return nil, err
			}

			response := struct {
				ValueBase64 string  `json:"value_base64"`
				Text        *string `json:"text,omitempty"`
			}{ValueBase64: base64.StdEncoding.EncodeToString(value)}
			if utf8.Valid(value) {
				text := string(value)
				response.Text = &text
			}
			return response, nil

		case "PUT":
			var request struct {
				ValueBase64 *string `json:"value_base64"`
				Text        *string `json:"text"`
			}
			if err := response.Decode(r, &request); err != nil {
				return nil, err
			}
			if (request.ValueBase64 == nil) == (request.Text == nil) {
				return nil, problem.Invalid("provide exactly one of value_base64 or text")
			}

			var value []byte
			if request.Text != nil {
				value = []byte(*request.Text)
			} else {
				var err error
				value, err = base64.StdEncoding.DecodeString(*request.ValueBase64)
				if err != nil {
					return nil, problem.Invalid(err.Error())
				}
			}
			if err := kv.CheckValue(value); err != nil {
				return nil, problem.Invalid(err.Error())
			}

			if _, err := tx.ExecContext(r.Context(), "INSERT INTO "+kv.Table+" (key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at", key, value, time.Now().UnixMilli()); err != nil {
				return nil, err
			}

		case "DELETE":
			result, err := tx.ExecContext(r.Context(), "DELETE FROM "+kv.Table+" WHERE key = ?", key)
			if err := dataAffected(result, err); err != nil {
				return nil, err
			}
		}

		selected.audit = []any{"plugin_id", selected.id, "key", key}
		return struct{}{}, nil
	})
}
