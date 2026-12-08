// configdb 演示配置回调、受管 SQLite、KV、数据目录与本地化的笔记命令。
//
// 默认构建只链接 sqlitedb，使用 configdb_gorm 标签可切换到共用连接的 GORM 入口。
// fail_migration 与 fail_start 供临时 data_dir 中的候选失败验收使用。
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk"
	componentapi "github.com/AlonaBot/AlonaBot/sdk/component"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/kv"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const (
	createNotesMigration = 1
	indexNotesMigration  = 2
	startupKey           = "startup"
	notesTable           = "configdb_note"
	startupTable         = "configdb_startup"
	noteFile             = "note.txt"
)

//go:embed migrations/0001_notes.sql
var notesDDL string

//go:embed migrations/0002_note_index.sql
var noteIndexDDL string

type plugin struct {
	plugin *sdk.Plugin
}

// New 登记配置回调、命令和所选数据库入口的迁移。
func New() *sdk.Plugin {
	p := sdk.NewPlugin()

	state := &plugin{plugin: p}
	p.OnConfigLoad(state.OnConfigLoad)
	p.OnConfigChanged(func(ctx context.Context, change config.Change) error {
		slog.InfoContext(ctx, "configdb configuration updated", "revision", change.Revision, "changed_paths", change.ChangedPaths)
		return nil
	})
	p.OnStart(state.OnStart)
	g := p.Group("note")
	g.Command("set").Handle(func(c *sdk.CommandContext, key, value string) (message.Content, error) {
		if err := saveNote(c, key, value); err != nil {
			return nil, err
		}
		return reply(c, "note.saved", "key", key)
	})
	g.Command("get").Handle(func(c *sdk.CommandContext, key string) (message.Content, error) {
		value, err := readNote(c, key)
		if err != nil {
			return nil, err
		}
		return reply(c, "note.value", "key", key, "value", value)
	})
	g.Command("delete").Handle(func(c *sdk.CommandContext, key string) (message.Content, error) {
		if err := deleteNote(c, key); err != nil {
			return nil, err
		}
		return reply(c, "note.deleted", "key", key)
	})
	g.Command("hello").Handle(func(c *sdk.CommandContext, name string) (message.Content, error) {
		return reply(c, "note.hello", "name", name)
	})
	g.Command("kvset").Handle(func(c *sdk.CommandContext, key, value string) (message.Content, error) {
		if err := kv.Set(c, key, []byte(value)); err != nil {
			return nil, err
		}
		return reply(c, "note.saved", "key", key)
	})
	g.Command("kvget").Handle(func(c *sdk.CommandContext, key string) (message.Content, error) {
		value, ok, err := kv.Get(c, key)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errcode.NotFound.New("KV key does not exist")
		}
		return reply(c, "note.value", "key", key, "value", string(value))
	})
	g.Command("fileset").Handle(func(c *sdk.CommandContext, value string) (message.Content, error) {
		if err := os.WriteFile(filepath.Join(componentapi.DataDir(c), noteFile), []byte(value), 0o600); err != nil {
			return nil, err
		}
		return reply(c, "note.saved", "key", noteFile)
	})
	g.Command("fileget").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		value, err := os.ReadFile(filepath.Join(componentapi.DataDir(c), noteFile))
		if err != nil {
			return nil, err
		}
		return reply(c, "note.value", "key", noteFile, "value", string(value))
	})
	state.registerMigrations(p)
	return p
}

// OnConfigLoad 把旧问候词数组拼接成字符串，保留完整原始对象。
func (*plugin) OnConfigLoad(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, fmt.Errorf("decode config object: %w", err)
	}
	if greeting, exists := object["greeting"]; exists && len(greeting) > 0 && greeting[0] == '[' {
		var words []string
		if err := json.Unmarshal(greeting, &words); err != nil {
			return nil, fmt.Errorf("decode legacy greeting array: %w", err)
		}
		converted, err := json.Marshal(strings.Join(words, " "))
		if err != nil {
			return nil, fmt.Errorf("encode greeting: %w", err)
		}
		object["greeting"] = converted
	}
	return json.Marshal(object)
}

// reply 生成一条本地化的命令自动回复。
func reply(c *sdk.CommandContext, key string, args ...any) (message.Content, error) {
	return message.Chain{message.Text(c.T(key, args...))}, nil
}

// started 按配置决定是否模拟写入启动记录后的失败，否则记录启动完成。
func (p *plugin) started() error {
	if p.plugin.Config().Bool("fail_start") {
		return errors.New("requested failure after startup database write")
	}
	slog.Info("configdb started")
	return nil
}

// main 在独立 Session 中运行配置和数据库示例插件。
func main() {
	if err := sdk.Run(New()); err != nil {
		slog.Error("configdb stopped with an error", "err", err)
		os.Exit(1)
	}
}
