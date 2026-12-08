package state

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
)

// TestMain 在设置 STATE_HOLD_DIR 时作为子进程运行：以另一个 Core 的身份打开 data_dir 并持有，直到 stdin 关闭。
func TestMain(m *testing.M) {
	if dir := os.Getenv("STATE_HOLD_DIR"); dir != "" {
		s, err := Open(context.Background(), dir)
		if err != nil {
			os.Stdout.WriteString("error " + err.Error() + "\n")
			os.Exit(2)
		}
		os.Stdout.WriteString("opened\n")
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = s.Close()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// mustOpen 打开 dir 的状态库，测试结束时关闭。
func mustOpen(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestOpenPragmasAndReopen 验证连接设置生效、关闭重开后记录保留且 schema 为当前版本。
func TestOpenPragmasAndReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, pragma := range []struct{ name, want string }{
		{"journal_mode", "wal"},
		{"synchronous", "2"},
		{"foreign_keys", "1"},
		{"busy_timeout", "5000"},
	} {
		var got string
		if err := s.db.WithContext(ctx).Raw("PRAGMA " + pragma.name).Scan(&got).Error; err != nil || got != pragma.want {
			t.Fatalf("PRAGMA %s = %q, want %q: %v", pragma.name, got, pragma.want, err)
		}
	}
	if err := s.AddInstall(ctx, Install{Role: RolePlugin, PluginID: "demo", Source: "local", Entrypoint: "bin/demo", BuildDigest: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2 := mustOpen(t, dir)
	if in, err := s2.GetInstall(ctx, "demo"); err != nil || in.Entrypoint != "bin/demo" {
		t.Fatalf("records lost after reopening: %+v %v", in, err)
	}
	var v int
	if err := s2.db.Table("schema_version").Select("version").Scan(&v).Error; err != nil || v != 6 {
		t.Fatalf("schema version = %d, %v", v, err)
	}
}

// TestSecondCoreRejectedInProcess 验证同一进程内无法重复打开已持锁的 data_dir。
func TestSecondCoreRejectedInProcess(t *testing.T) {
	dir := t.TempDir()
	mustOpen(t, dir)
	if _, err := Open(context.Background(), dir); !errors.Is(err, database.ErrDataDirLocked) {
		t.Fatalf("second Core on the same data_dir should be rejected, got %v", err)
	}
}

// TestSecondCoreRejectedAcrossProcesses 验证跨进程状态目录互斥及持有进程退出后的重新打开。
func TestSecondCoreRejectedAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "STATE_HOLD_DIR="+dir)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "opened\n" {
		t.Fatalf("child Core failed to open: %q %v", line, err)
	}
	if _, err := Open(context.Background(), dir); !errors.Is(err, database.ErrDataDirLocked) {
		t.Fatalf("should be rejected while another process holds data_dir, got %v", err)
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	mustOpen(t, dir) // 持有者确认退出后可以启动
}

// TestCommitActiveChecksExpectedOld 验证陈旧、重复、外来及缺失代次被拒绝，且启用状态可持久化。
func TestCommitActiveChecksExpectedOld(t *testing.T) {
	ctx := context.Background()
	s := mustOpen(t, t.TempDir())
	for _, id := range []string{"a", "b"} {
		if err := s.AddInstall(ctx, Install{Role: RolePlugin, PluginID: id, Source: "local", Entrypoint: "x", BuildDigest: []byte{1}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []struct {
		plugin string // 代次所属插件
		gen    string // 代次 ID
	}{{"a", "a-g1"}, {"a", "a-g2"}, {"a", "a-g3"}, {"b", "b-g1"}} {
		if err := s.AddGeneration(ctx, g.plugin, g.gen, `{}`); err != nil {
			t.Fatal(err)
		}
	}
	if g, _ := s.Active(ctx, "a"); g != "" {
		t.Fatalf("Active should be empty before commit, got %q", g)
	}
	if err := s.CommitActive(ctx, "a", "", "a-g1"); err != nil {
		t.Fatal(err)
	}
	// 两个候选都以「无 Active」为前提：后到的那个是陈旧候选。
	if err := s.CommitActive(ctx, "a", "", "a-g2"); !errors.Is(err, ErrStaleGeneration) {
		t.Fatalf("stale expected generation should be rejected, got %v", err)
	}
	if g, _ := s.Active(ctx, "a"); g != "a-g1" {
		t.Fatalf("Active should stay a-g1 after a stale commit fails, got %q", g)
	}
	if err := s.CommitActive(ctx, "a", "a-g1", "a-g2"); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitActive(ctx, "a", "a-g2", "a-g1"); err == nil {
		t.Fatal("a committed generation cannot be committed again (recovery must use a new generation)")
	}
	if err := s.CommitActive(ctx, "a", "a-g2", "b-g1"); err == nil {
		t.Fatal("another plugin's generation cannot be committed as Active")
	}
	if err := s.CommitActive(ctx, "a", "a-g2", "missing"); err == nil {
		t.Fatal("a nonexistent generation cannot be committed")
	}
	if g, _ := s.Active(ctx, "a"); g != "a-g2" {
		t.Fatalf("a failed commit should not change Active, got %q", g)
	}
	if err := s.CommitActive(ctx, "nope", "", "a-g3"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("an uninstalled plugin should return database.ErrNotFound, got %v", err)
	}
	if err := s.SetEnabled(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Enabled(ctx, "a"); !e {
		t.Fatal("enabled state was not persisted")
	}
}

// TestCorruptStateNotRebuilt 验证损坏或外来的库文件被拒绝且原文保留，失败后可再次取得锁。
func TestCorruptStateNotRebuilt(t *testing.T) {
	foreign := func(t *testing.T, path string) {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("CREATE TABLE other(x int)"); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
	}
	cases := map[string]func(t *testing.T, path string){
		"garbage": func(t *testing.T, path string) {
			_ = os.WriteFile(path, bytes.Repeat([]byte("not sqlite "), 500), 0o600)
		},
		"empty file":              func(t *testing.T, path string) { _ = os.WriteFile(path, nil, 0o600) },
		"another SQLite database": foreign,
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, database.StateFile)
			prepare(t, path)
			before, _ := os.ReadFile(path)
			_, err := Open(context.Background(), dir)
			if err == nil {
				t.Fatal("a corrupted or foreign state database should not open")
			}
			if errors.Is(err, database.ErrDataDirLocked) {
				t.Fatalf("failure should not be caused by the lock: %v", err)
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) {
				t.Fatal("state database file was rewritten (recreating as empty is not allowed)")
			}
			// 打开失败必须释放 core.lock，否则管理员无法修复后重试。
			if _, err2 := Open(context.Background(), dir); errors.Is(err2, database.ErrDataDirLocked) {
				t.Fatal("core.lock was not released after a failed open")
			}
		})
	}
}

// TestNewerSchemaRejected 验证状态库拒绝高于当前程序支持的 schema 版本。
func TestNewerSchemaRejected(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Session(&gorm.Session{AllowGlobalUpdate: true}).Table("schema_version").Update("version", 99).Error; err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := Open(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "newer than") {
		t.Fatalf("a newer schema version should be rejected, got %v", err)
	}
}

// TestLockPluginSerializesSamePlugin 验证管理锁对同一插件互斥，并允许不同插件独立获取。
func TestLockPluginSerializesSamePlugin(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	var inside, maxInside atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := s.LockPlugin("demo")
			defer unlock()
			n := inside.Add(1)
			for {
				m := maxInside.Load()
				if n <= m || maxInside.CompareAndSwap(m, n) {
					break
				}
			}
			inside.Add(-1)
		}()
	}
	wg.Wait()
	if maxInside.Load() != 1 {
		t.Fatalf("concurrency of management operations for one plugin = %d, want 1", maxInside.Load())
	}
	// 不同插件互不阻塞：持有 a 的同时可以取得 b。
	ua := s.LockPlugin("a")
	ub := s.LockPlugin("b")
	ub()
	ua()
}

// TestRelativeDataDirReopens 验证相对路径的 data_dir 可反复打开并读取已写入数据。
func TestRelativeDataDirReopens(t *testing.T) {
	ctx := context.Background()
	t.Chdir(t.TempDir())
	for i := 0; i < 2; i++ {
		s, err := Open(ctx, "reldata")
		if err != nil {
			t.Fatalf("open with a relative path failed on attempt %d: %v", i+1, err)
		}
		if i == 0 {
			if err := s.AddInstall(ctx, Install{Role: RolePlugin, PluginID: "demo", Source: "local", Entrypoint: "x", BuildDigest: []byte{1}}); err != nil {
				t.Fatal(err)
			}
		} else if _, err := s.GetInstall(ctx, "demo"); err != nil {
			t.Fatalf("previous records not readable after reopening: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
