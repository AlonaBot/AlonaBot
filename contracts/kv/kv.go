// Package kv 定义 Core 与 SDK 共用的受管 SQLite 键值表和输入约束。
package kv

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

const (
	// Table 标识受管 SQLite 中保留的键值表。
	Table = "_alonabot_kv"
	// MaxKeyBytes 限定键的 UTF-8 字节数。
	MaxKeyBytes = 512
	// MaxValueBytes 限定单个值的字节数。
	MaxValueBytes = 1 << 20
)

// Schema 创建与组件迁移账本独立的键值表。
const Schema = `CREATE TABLE IF NOT EXISTS ` + Table + ` (
    key TEXT PRIMARY KEY,
    value BLOB NOT NULL,
    updated_at INTEGER NOT NULL
);
`

// CheckKey 检查公共键约束，拒绝 HTTP 路径中的独立点段。
func CheckKey(key string) error {
	const currentDirectory, parentDirectory = ".", ".."
	if key == currentDirectory || key == parentDirectory {
		return fmt.Errorf("KV key must not be %s or %s", currentDirectory, parentDirectory)
	}
	if key == "" || len(key) > MaxKeyBytes || !utf8.ValidString(key) {
		return errors.New("KV key must be 1 to 512 bytes of UTF-8")
	}
	return nil
}

// CheckValue 检查单个值是否超出键值表的写入上限。
func CheckValue(value []byte) error {
	if len(value) > MaxValueBytes {
		return errors.New("KV value exceeds 1 MiB")
	}
	return nil
}
