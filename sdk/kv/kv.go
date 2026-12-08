// Package kv stores small pieces of plugin state as key-value pairs.
//
// Use it for toggles, timestamps and similar values. For data that needs queries
// or sorting, use package [sqlitedb] instead.
//
// [Get], [Set] and [Delete] work on a single key, and [List] pages through keys
// by prefix. Pass the context of a handler or lifecycle callback to each of them.
// The SDK owns the connection, so there is nothing to open or close. See
// [Key-value storage] for a walkthrough.
//
// # Keys and values
//
//   - A key is 1 to 512 bytes of UTF-8, and is not "." or "..".
//   - A value is at most 1 MiB and may be empty.
//
// A key or value outside these limits fails with [errcode.InvalidArgument].
//
// # Storage
//
// Pairs live in the plugin's managed SQLite database, in the reserved table
// _alonabot_kv. They survive restarts, and they roll back with the database when
// a plugin update fails.
//
// In a plugin without a managed database, every function fails with
// [errcode.FailedPrecondition], and the error matches [sqlitedb.ErrNoDatabase].
//
// [Key-value storage]: https://alonabot.github.io/en/docs/tutorial/storage#key-value-storage
package kv

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/kv"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/sqlitedb"
)

// Page is one page of keys returned by [List].
type Page struct {
	Keys []string // in byte order
	Next string   // cursor for the next page; empty when there are no more keys
}

// Get returns the value stored under key.
//
//	value, ok, err := kv.Get(c, "last-user")
//	if err != nil {
//		return err
//	}
//	if !ok {
//		return c.Reply("Nobody yet.")
//	}
//	return c.Reply("Last used by " + string(value))
//
// ok reports whether the key exists, which tells a missing key from an empty
// value. A missing key is not an error.
func Get(ctx context.Context, key string) (value []byte, ok bool, err error) {
	if err := kv.CheckKey(key); err != nil {
		return nil, false, errcode.InvalidArgument.New(err.Error())
	}
	db, err := connection(ctx)
	if err != nil {
		return nil, false, err
	}
	err = db.QueryRowContext(ctx, "SELECT value FROM "+kv.Table+" WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return value, err == nil, err
}

// Set stores value under key, replacing any existing value.
//
//	err := kv.Set(c, "last-user", []byte(c.User()))
//
// A nil value is stored as an empty one; use [Delete] to remove a key.
func Set(ctx context.Context, key string, value []byte) error {
	if err := kv.CheckKey(key); err != nil {
		return errcode.InvalidArgument.New(err.Error())
	}
	if err := kv.CheckValue(value); err != nil {
		return errcode.InvalidArgument.New(err.Error())
	}
	db, err := connection(ctx)
	if err != nil {
		return err
	}
	if value == nil {
		value = []byte{} // database/sql encodes nil as NULL, but an empty value must be stored as a BLOB.
	}
	_, err = db.ExecContext(ctx, "INSERT INTO "+kv.Table+" (key, value, updated_at) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at", key, value, time.Now().UnixMilli())
	return err
}

// Delete removes key and its value. Deleting a missing key succeeds.
//
//	err := kv.Delete(c, "last-user")
func Delete(ctx context.Context, key string) error {
	if err := kv.CheckKey(key); err != nil {
		return errcode.InvalidArgument.New(err.Error())
	}
	db, err := connection(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "DELETE FROM "+kv.Table+" WHERE key = ?", key)
	return err
}

// List returns up to limit keys that start with prefix, in byte order.
//
//	page, err := kv.List(c, "subscription/", "", 100)
//	// page.Keys contains up to 100 keys. Pass page.Next to continue if it is nonempty.
//
// prefix matches literally; an empty prefix matches every key. Pass an empty
// cursor for the first page and the previous [Page.Next] for each later one.
// limit must be positive.
//
// An invalid prefix, cursor or limit fails with [errcode.InvalidArgument].
// A scan or close error can accompany keys already collected.
func List(ctx context.Context, prefix, cursor string, limit int) (page Page, err error) {
	// 1. Validate the prefix and page boundary before opening a database query.
	if !utf8.ValidString(prefix) {
		return Page{}, errcode.InvalidArgument.New("KV prefix must be UTF-8")
	}
	if cursor != "" {
		if err := kv.CheckKey(cursor); err != nil {
			return Page{}, errcode.InvalidArgument.New(err.Error())
		}
	}
	if limit <= 0 {
		return Page{}, errcode.InvalidArgument.New("KV list limit must be positive")
	}

	// 2. Query in key order after the cursor. Compare prefix bytes so NULs and wildcards match literally.
	db, err := connection(ctx)
	if err != nil {
		return Page{}, err
	}

	rows, err := db.QueryContext(ctx, "SELECT key FROM "+kv.Table+" WHERE substr(CAST(key AS BLOB), 1, ?) = ? AND key > ? ORDER BY key", len(prefix), []byte(prefix), cursor)
	if err != nil {
		return Page{}, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	// 3. Read one extra key to tell whether the page needs a continuation cursor.
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return page, err
		}
		if len(page.Keys) == limit {
			page.Next = page.Keys[len(page.Keys)-1]
			break
		}
		page.Keys = append(page.Keys, key)
	}
	return page, rows.Err()
}

// connection returns the session's managed connection. Without a database, the
// error keeps [sqlitedb.ErrNoDatabase] in its chain.
func connection(ctx context.Context) (*sql.DB, error) {
	db, err := sqlitedb.Open(ctx)
	if errors.Is(err, sqlitedb.ErrNoDatabase) {
		return nil, errors.Join(errcode.FailedPrecondition.New("plugin has no managed SQLite database"), err)
	}
	return db, err
}
