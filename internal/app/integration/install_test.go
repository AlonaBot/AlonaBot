package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk"
	conversationapi "github.com/AlonaBot/AlonaBot/sdk/conversation"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/sqlitedb"
	taskapi "github.com/AlonaBot/AlonaBot/sdk/task"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

const (
	ledgerID     = "ledger"
	ledgerSchema = `{"token":{"type":"string","description":"Token","secret":true}}`
	// brokenVersion 的迁移在写入数据库后失败。
	brokenVersion = "1.9.0"
)

// ledgerPlugin 在数据库记录一段文本和最近一次迁移的版本，版本取自所在安装包的清单。
func ledgerPlugin() *sdk.Plugin {
	p := sdk.NewPlugin()
	sqlitedb.Migrate(p, func(ctx context.Context, db *sql.DB) error {
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		manifest, err := os.ReadFile(filepath.Join(filepath.Dir(executable), "..", "plugin.yaml"))
		if err != nil {
			return err
		}
		_, version, _ := strings.Cut(string(manifest), "\nversion: ")
		version, _, _ = strings.Cut(version, "\n")
		if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ledger (value TEXT, version TEXT);
			INSERT INTO ledger SELECT 'empty', '' WHERE NOT EXISTS (SELECT 1 FROM ledger)`); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, "UPDATE ledger SET version = ?", version); err != nil {
			return err
		}
		if version == brokenVersion {
			return errors.New("broken migration")
		}
		return nil
	})
	show := func(ctx context.Context) (string, error) {
		db, err := sqlitedb.Open(ctx)
		if err != nil {
			return "", err
		}
		var value, version string
		if err := db.QueryRowContext(ctx, "SELECT value, version FROM ledger").Scan(&value, &version); err != nil {
			return "", err
		}
		return value + " " + version, nil
	}
	p.Command("write").Args("value").Handle(func(c *sdk.CommandContext, value string) error {
		db, err := sqlitedb.Open(c)
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(c, "UPDATE ledger SET value = ?", value); err != nil {
			return err
		}
		if err := conversationapi.Clear(c, "log"); err != nil {
			return err
		}
		if _, err := conversationapi.Append(c, "log", json.RawMessage(`{}`)); err != nil {
			return err
		}
		_, err = remind.Every(c, time.Hour, reminder{value}, taskapi.Key("hourly"))
		return err
	})
	p.Command("show").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		content, err := show(c)
		if err != nil {
			return nil, err
		}
		history, _, _, err := conversationapi.List(c, "log", 0)
		if err != nil {
			return nil, err
		}
		tasks, err := remind.List(c)
		return message.Text(fmt.Sprintf("%s history=%d tasks=%d token=%s", content, len(history), len(tasks), p.Config().String("token"))), err
	})
	taskapi.On(p, remind).Handle(func(*sdk.TaskContext, reminder) error { return nil })
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/show", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content, err := show(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(content))
	})})
	return p
}

// ledgerPackage 打包由插件自行迁移数据库的 ledger。
func ledgerPackage(t *testing.T, version string) string {
	t.Helper()
	return nativePackage(t, ledgerID, version, "migration_mode: self", "prepare_effects: managed_db")
}

// upload 以网页会话提交表单归档，核对状态码和临时文件清理，返回响应正文。
func (b *bot) upload(action, archive string, fields map[string]string, status int) string {
	b.t.Helper()
	raw, err := os.ReadFile(archive)
	if err != nil {
		b.t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("archive", filepath.Base(archive))
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := file.Write(raw); err != nil {
		b.t.Fatal(err)
	}
	for name, value := range fields {
		if err := form.WriteField(name, value); err != nil {
			b.t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		b.t.Fatal(err)
	}
	response, reply := b.request(http.MethodPost, "/api/v1/packages/"+action, &body, b.login().authorize,
		func(r *http.Request) { r.Header.Set("Content-Type", form.FormDataContentType()) })
	if response.StatusCode != status {
		b.t.Fatalf("upload %s = %d %s, want %d", action, response.StatusCode, reply, status)
	}
	if leaked, err := filepath.Glob(filepath.Join(b.dir, "staging", "upload-*")); err != nil || len(leaked) != 0 {
		b.t.Fatalf("uploaded files remain: %v %v", leaked, err)
	}
	return string(reply)
}

// TestComponentUpdate 验证上传安装、更新迁移、失败恢复和 Core 重启期间组件数据与入口的连续性。
func TestComponentUpdate(t *testing.T) {
	b := boot(t, setup{})
	serving := func(want string) {
		t.Helper()
		if response, body := b.request(http.MethodGet, "/plugins/"+ledgerID+"/show", nil); response.StatusCode != http.StatusOK || string(body) != want {
			t.Fatalf("ledger = %d %q, want %q", response.StatusCode, body, want)
		}
	}
	update := func(version string, status int) string {
		t.Helper()
		return b.upload("update", ledgerPackage(t, version), map[string]string{"id": ledgerID, "confirm": "true"}, status)
	}

	// 1. 上传安装先确认来源，启用后才运行组件。
	archive := ledgerPackage(t, "1.0.0")
	if reply := b.upload("install", archive, map[string]string{"confirm": "false"}, http.StatusConflict); !strings.Contains(reply, "trust source") {
		t.Fatalf("unconfirmed install = %s", reply)
	}
	b.upload("install", archive, map[string]string{"confirm": "true"}, http.StatusOK)
	b.packageAction("enable", ledgerID, nil)
	b.expect("alice", "/write kept")
	serving("kept 1.0.0")
	first := b.component(ledgerID)

	// 2. 更新在数据库副本上迁移；迁移失败时原版本继续使用原数据。
	if reply := update(brokenVersion, http.StatusInternalServerError); !strings.Contains(reply, "database migration failed") {
		t.Fatalf("failed update = %s", reply)
	}
	serving("kept 1.0.0")
	if current := b.component(ledgerID); current != first {
		t.Fatalf("failed update changed component: %+v, want %+v", current, first)
	}
	update("2.0.0", http.StatusOK)
	serving("kept 2.0.0")
	second := b.component(ledgerID)
	if second.Version != "2.0.0" || second.State != "Activated" || !second.Enabled || second.Active == first.Active {
		t.Fatalf("updated component = %+v", second)
	}

	// 3. 安装目录被改坏后组件启动失败，保持启用并可由下一次更新恢复。
	schemas, err := filepath.Glob(filepath.Join(b.dir, "packages", ledgerID, "2.0.0-*", "plugin_config_schema.json"))
	if err != nil || len(schemas) != 1 {
		t.Fatalf("installed schema = %v %v", schemas, err)
	}
	if err := os.WriteFile(schemas[0], []byte(`{"other":{"type":"string","description":"Other"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if reply := b.admin(http.MethodPost, "/api/v1/packages/restart", map[string]any{"id": ledgerID}, http.StatusInternalServerError); !strings.Contains(string(reply), "registered config schema hash differs") {
		t.Fatalf("restart = %s", reply)
	}
	if failed := b.component(ledgerID); failed.State != "Degraded" || failed.RuntimeState != "FAILED" || !failed.Enabled || failed.Active != second.Active {
		t.Fatalf("damaged component = %+v", failed)
	}
	update("3.0.0", http.StatusOK)
	serving("kept 3.0.0")

	// 4. Core 重启沿用已提交的代次，HTTP 与命令入口立即可用。
	active := b.component(ledgerID)
	b.stop()
	b = boot(t, setup{dir: b.dir})
	serving("kept 3.0.0")
	b.expect("alice", "/show", "kept 3.0.0 history=1 tasks=1 token=")
	if restored := b.component(ledgerID); restored != active {
		t.Fatalf("restored component = %+v, want %+v", restored, active)
	}
}

// TestComponentUninstall 验证三种卸载范围对数据、会话历史、动态任务、配置和秘密值的保留与清除。
func TestComponentUninstall(t *testing.T) {
	b := boot(t, setup{})
	archive := ledgerPackage(t, "1.0.0")
	b.install(ledgerID, archive)
	for _, tc := range []struct {
		purge int
		want  string
	}{
		{0, "kept 1.0.0 history=1 tasks=1 token=secret"},
		{1, "empty 1.0.0 history=0 tasks=0 token=secret"},
		{2, "empty 1.0.0 history=0 tasks=0 token="},
	} {
		b.admin(http.MethodPut, "/api/v1/plugins/"+ledgerID+"/config/pending", map[string]any{"base_generation": b.component(ledgerID).Active, "config": map[string]any{"token": "secret"}}, http.StatusOK)
		b.admin(http.MethodPost, "/api/v1/plugins/"+ledgerID+"/reload", nil, http.StatusOK)
		b.expect("alice", "/write kept")
		b.expect("alice", "/show", "kept 1.0.0 history=1 tasks=1 token=secret")
		if tc.purge != 0 {
			reply := string(b.admin(http.MethodPost, "/api/v1/packages/uninstall", map[string]any{"id": ledgerID, "purge": tc.purge}, http.StatusConflict))
			if !strings.Contains(reply, ledgerID+":dynamic_task") {
				t.Fatalf("purge %d confirmation = %s", tc.purge, reply)
			}
			b.expect("alice", "/show", "kept 1.0.0 history=1 tasks=1 token=secret")
		}
		b.packageAction("uninstall", ledgerID, map[string]any{"purge": tc.purge})
		if result := b.say("alice", "/show"); len(result.Outcomes)+len(result.Replies) != 0 {
			t.Fatalf("uninstalled component handled a command: %+v", result)
		}
		b.install(ledgerID, archive)
		b.expect("alice", "/show", tc.want)
	}
}
