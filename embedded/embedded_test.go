//go:build unix

package embedded_test

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// TestLibraryLifecycle 验证内嵌 Core 示例的启动、重启后数据库内容与 SIGTERM 停止。
func TestLibraryLifecycle(t *testing.T) {
	const startupTimeout = time.Minute
	temp := t.TempDir()
	// 首次 race 编译可能较慢，启动期限从构建完成后开始计算。
	executable, err := pluginkit.CompileApp(t.Context(), generate.Options{Dir: "../examples/devbot"}, temp, "-race")
	if err != nil {
		t.Fatalf("build devbot: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), startupTimeout)
	defer cancel()
	logPath := filepath.Join(temp, "output.log")
	output, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	dir := filepath.Join(temp, "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "core_config.json"), []byte(`{"listen":"127.0.0.1:0","log":{"level":"info","sources":{"alonabot-plugin-devbot":"debug"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, scenario := range []struct {
		name, config, want string
		console            bool
	}{
		{name: "defaults", want: "Hello"},
		{name: "configured", config: `{"greetings":[{"text":"Updated"}]}`, want: "Hello,Updated", console: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if err := output.Truncate(0); err != nil {
				t.Fatal(err)
			}
			if _, err := output.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			if scenario.config != "" {
				path := filepath.Join(dir, "plugins", "alonabot-plugin-devbot", "config.json")
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(scenario.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"-data-dir", dir}
			readyText := "devbot ready"
			if scenario.console {
				args = append(args, "-console")
				readyText = "Hello from devbot!"
			}
			command := exec.CommandContext(ctx, executable, args...)
			if scenario.console {
				command.Stdin = strings.NewReader("/hello\n")
			}
			command.Stdout, command.Stderr = output, output
			// 子进程只使用契约缺省预算，避免开发者环境改变本测试的停止期限。
			for _, variable := range os.Environ() {
				if !strings.HasPrefix(variable, "ALONABOT_ARGS=") {
					command.Env = append(command.Env, variable)
				}
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			finished := false
			exited := make(chan error, 1)
			go func() { exited <- command.Wait() }()
			defer func() {
				if !finished {
					_ = command.Process.Kill()
					<-exited
				}
			}()
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			ready := false
			for !ready {
				select {
				case err := <-exited:
					finished = true
					logs, _ := os.ReadFile(logPath)
					t.Fatalf("devbot exited before ready: %v\n%s", err, logs)
				case <-ctx.Done():
					t.Fatal("devbot readiness timed out")
				case <-ticker.C:
					logs, err := os.ReadFile(logPath)
					if err != nil {
						t.Fatal(err)
					}
					ready = strings.Contains(string(logs), readyText)
				}
			}
			db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "state.sqlite"))+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			rows, err := db.QueryContext(ctx, `SELECT i.plugin_id, i.role, i.source, s.active_generation FROM install i JOIN plugin_state s USING (plugin_id) ORDER BY i.install_seq`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			want := map[string]string{"alonabot-plugin-devbot": "plugin", "alonabot-adapter-devbot": "adapter"}
			if scenario.console {
				want["alonabot-adapter-console"] = "adapter"
			}

			for rows.Next() {
				var id, role, source, generation string
				if err := rows.Scan(&id, &role, &source, &generation); err != nil {
					t.Fatal(err)
				}
				if want[id] != role || source != "dev" || generation != "dev:"+id {
					t.Fatalf("unexpected installation: %s %s %s %s", id, role, source, generation)
				}
				delete(want, id)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			if len(want) != 0 {
				t.Fatalf("missing installations: %v", want)
			}

			pluginDir := filepath.Join(dir, "plugins", "alonabot-plugin-devbot")
			pluginDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(pluginDir, "dev.sqlite"))+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer pluginDB.Close()
			startupRows, err := pluginDB.QueryContext(ctx, "SELECT greeting FROM startup ORDER BY id")
			if err != nil {
				t.Fatal(err)
			}
			var greetings []string
			for startupRows.Next() {
				var greeting string
				if err := startupRows.Scan(&greeting); err != nil {
					t.Fatal(err)
				}
				greetings = append(greetings, greeting)
			}
			if err := startupRows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := startupRows.Close(); err != nil {
				t.Fatal(err)
			}
			if strings.Join(greetings, ",") != scenario.want {
				t.Fatalf("startup greetings = %v, want %s", greetings, scenario.want)
			}
			if _, err := os.Stat(filepath.Join(pluginDir, "generations")); !os.IsNotExist(err) {
				t.Fatalf("unexpected generations directory: %v", err)
			}
			entries, err := os.ReadDir(pluginDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasSuffix(entry.Name(), ".sqlite") && entry.Name() != "dev.sqlite" {
					t.Fatalf("unexpected database copy: %s", entry.Name())
				}
			}
			configPath := filepath.Join(pluginDir, "config.json")
			if scenario.config == "" {
				if _, err := os.Stat(configPath); !os.IsNotExist(err) {
					t.Fatalf("config was written back: %v", err)
				}
			} else {
				raw, err := os.ReadFile(configPath)
				if err != nil {
					t.Fatal(err)
				}
				if string(raw) != scenario.config {
					t.Fatalf("config was rewritten: %s", raw)
				}
			}

			stoppedAt := time.Now()
			if err := command.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-exited:
				finished = true
				if err != nil {
					logs, _ := os.ReadFile(logPath)
					t.Fatalf("devbot shutdown: %v\n%s", err, logs)
				}
				if elapsed := time.Since(stoppedAt); elapsed > tune.Defaults().StopTotal {
					t.Fatalf("shutdown exceeded STOP_TOTAL: %v", elapsed)
				}
			case <-time.After(tune.Defaults().StopTotal):
				t.Fatal("devbot did not exit within shared STOP_TOTAL")
			}
			if scenario.console {
				assertRunLogAttribution(t, dir)
			}
		})
	}
}

// assertRunLogAttribution 验证 Run 启用组件自己的过滤级别并将处理函数的日志关联到步骤。
func assertRunLogAttribution(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "logs", "trace.sqlite"))+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()

	var count int
	err = db.QueryRow(`SELECT COUNT(*) FROM log_locations AS l JOIN spans AS s ON s.span_id=l.span_id
		WHERE l.source=? AND l.level=? AND l.trace_id=s.trace_id AND s.operation='handler.run'`,
		"alonabot-plugin-devbot", slog.LevelDebug).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("Run command logs linked at the component's DEBUG level = %d, want 1, err=%v", count, err)
	}
}
