package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/clock"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk"
	commandapi "github.com/AlonaBot/AlonaBot/sdk/command"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"github.com/AlonaBot/AlonaBot/sdk/sqlitedb"
	taskapi "github.com/AlonaBot/AlonaBot/sdk/task"
	toolapi "github.com/AlonaBot/AlonaBot/sdk/tool"
)

const sleeperID = "sleeper"

// sleeperPlugin 把每次启动和交付写入自己的数据库，跨进程保留供测试核对。
func sleeperPlugin() *sdk.Plugin {
	p := sdk.NewPlugin()
	sqlitedb.Migrate(p, func(ctx context.Context, db *sql.DB) error {
		_, err := db.ExecContext(ctx, "CREATE TABLE events (kind TEXT)") // 同一代次重复迁移会失败。
		return err
	})
	record := func(ctx context.Context, kind string) error {
		db, err := sqlitedb.Open(ctx)
		if err == nil {
			_, err = db.ExecContext(ctx, "INSERT INTO events VALUES (?)", kind)
		}
		return err
	}
	p.OnReady(func(ctx context.Context) error { return record(ctx, "start") })
	p.OnActivated(func(ctx context.Context) {
		// 同步失败时目录不会出现该操作，由测试报告。
		_ = toolapi.SyncOperations(ctx, []toolapi.OperationSpec{{Name: "agent/probe"}, {Name: "mcp/files/write", DefaultPolicy: toolapi.DefaultConfirm, Effect: toolapi.Write}})
	})
	p.Command("nudge").Description("Wake the component").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		time.Sleep(1500 * time.Millisecond) // 跨过一次空闲检查，处理中的组件不应休眠。
		return message.Text("nudged"), record(c, "command")
	})
	p.RPC(rpc.JSON[note, note](sleeperID + "/run")).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, in note) (note, error) {
		return in, record(c, "service")
	})
	p.Tool("echo").Description("Echo the value").Access(toolapi.AccessPublic).
		Handle(func(c *sdk.ToolContext, in note) (note, error) { return in, record(c, "tool") })
	p.OnTask(remind).Handle(func(c *sdk.TaskContext, args reminder) error {
		if err := record(c, "task"); err != nil {
			return err
		}
		_, err := c.SendTo(loopSession, message.Text(args.Text))
		return err
	})
	p.Command("arm").Args("at").Handle(func(c *sdk.CommandContext, at string) error {
		due, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return err
		}
		_, err = remind.At(c, due, reminder{"woken by schedule"}, taskapi.Key("once"))
		return err
	})
	p.Every("pulse", 2*time.Hour).Handle(func(c *sdk.TaskContext) error {
		_, err := c.SendTo(loopSession, message.Text("static wake"))
		return err
	})
	p.Command("repeat").Args("at").Handle(func(c *sdk.CommandContext, at string) error {
		due, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return err
		}
		if _, err := remind.At(c, due, reminder{"expired task"}, taskapi.Key("expired")); err != nil {
			return err
		}
		_, err = remind.Every(c, 90*time.Minute, reminder{"periodic wake"}, taskapi.Key("periodic"))
		return err
	})
	p.Command("events").Args("kind").Handle(func(c *sdk.CommandContext, kind string) (message.Content, error) {
		db, err := sqlitedb.Open(c)
		if err != nil {
			return nil, err
		}
		var count, distinct int
		err = db.QueryRowContext(c, "SELECT count(*), count(DISTINCT kind) FROM events WHERE kind GLOB ?", kind).Scan(&count, &distinct)
		return message.Text(fmt.Sprintf("%d of %d", count, distinct)), err
	})
	p.HTTP(http.MethodGet, "/probe").Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := r.URL.Query().Get("index")
		if err := record(r.Context(), "http "+index); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(index))
	}))
	return p
}

// sleepState 是组件运行状态接口中测试关心的字段。
type sleepState struct {
	GenerationID string `json:"generation_id"`
	State        string `json:"state"`
	Reason       string `json:"reason"`
	ChangedAt    string `json:"changed_at"`
}

// waitRuntime 等待组件进入指定运行状态。
func (b *bot) waitRuntime(id, state string) sleepState {
	b.t.Helper()
	var current sleepState
	eventually(b.t, id+" to become "+state, func() bool {
		current = read[sleepState](b, "/api/v2/plugins/"+id+"/runtime")
		return current.State == state
	})
	return current
}

// TestComponentSleep 验证空闲组件退出后由各入口按需唤醒，期间保留代次、数据和已声明的能力。
func TestComponentSleep(t *testing.T) {
	caller := sdk.NewPlugin()
	caller.Command("service").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		out, err := rpc.JSON[note, note](sleeperID+"/run").Call(c, note{Value: "served"})
		return message.Text(out.Value), err
	})
	caller.Command("tool").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		out, err := toolapi.Invoke(c, sleeperID+"/echo", []byte(`{"value":"used"}`))
		return message.Text(string(out)), err
	})
	caller.Command("tools").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		tools, err := toolapi.List(c)
		if err != nil || len(tools) != 1 {
			return nil, fmt.Errorf("tools = %+v, %w", tools, err)
		}
		return message.Text(tools[0].Name), nil
	})
	now := clock.New(time.Now()) // 只推进任务时钟，空闲检查仍按真实时间进行。
	b := boot(t, setup{clock: now, args: []string{"SLEEP_MIN_UPTIME=50ms,SLEEP_COLD_START_WINDOW=1h,SLEEP_COLD_START_MAX=100"},
		settings:   map[string]any{"sleep": map[string]any{"mode": "component_idle", "idle_timeout": "150ms"}},
		components: []development.Component{native("caller", caller, noteResources())}})
	policy := func(value string) {
		t.Helper()
		b.admin(http.MethodPut, "/api/v2/plugins/"+sleeperID+"/sleep-policy", map[string]any{"policy": value}, http.StatusOK)
	}
	b.install(sleeperID, nativePackage(t, sleeperID, "1.0.0", "migration_mode: self", "prepare_effects: managed_db"))
	policy("150ms")
	generation := b.component(sleeperID).Active
	asleep := func() sleepState {
		t.Helper()
		state := b.waitRuntime(sleeperID, "SUSPENDED")
		if state.GenerationID != generation || state.Reason != "STOP_REASON_IDLE" {
			t.Fatalf("suspended runtime = %+v, want generation %s", state, generation)
		}
		return state
	}

	// 1. 休眠期间仍可查询工具和操作，查询不会唤醒组件。
	before := asleep()
	b.expect("alice", "/tools", sleeperID+"/echo")
	b.toolPolicy(sleeperID, "agent/probe")
	if after := asleep(); after != before {
		t.Fatalf("queries changed suspended runtime: %+v, want %+v", after, before)
	}

	// 2. 命令、服务和工具调用各自唤醒组件，并由新进程完成原请求。
	for _, entry := range [][2]string{{"/nudge", "nudged"}, {"/service", "served"}, {"/tool", `{"value":"used"}`}} {
		b.expect("alice", entry[0], entry[1])
		asleep()
	}

	// 3. 并发 HTTP 请求共享一次唤醒，每个请求恰好处理一次。
	const requests = 50
	type reply struct {
		status int
		body   string
		err    error
	}
	responses := make(chan reply, requests)
	for index := range requests {
		go func() {
			response, body, err := b.exchange(http.MethodGet, fmt.Sprintf("/plugins/%s/probe?index=%d", sleeperID, index), nil)
			if err != nil {
				responses <- reply{err: err}
				return
			}
			responses <- reply{status: response.StatusCode, body: string(body)}
		}()
	}
	var got, want []string
	for index := range requests {
		response := receive(t, "HTTP response", responses)
		if response.err != nil || response.status != http.StatusOK {
			t.Fatalf("HTTP response = %+v", response)
		}
		got, want = append(got, response.body), append(want, strconv.Itoa(index))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("HTTP responses = %v", got)
	}
	asleep()

	// 4. 到期任务唤醒组件，一次性任务只交付一次。
	b.expect("alice", "/arm "+now.Now().Add(time.Hour).Format(time.RFC3339Nano))
	asleep()
	now.Advance(time.Hour)
	eventually(t, "scheduled wake", func() bool { return slices.Contains(b.platform.texts(), "woken by schedule") })
	asleep()

	// 5. 改为常驻立即恢复进程；改回 Core 默认后仍可休眠，全局常驻再次恢复。
	policy("never")
	awake := b.waitRuntime(sleeperID, "ACTIVE")
	for _, entry := range [][2]string{{"command", "1 of 1"}, {"service", "1 of 1"}, {"tool", "1 of 1"}, {"http *", "50 of 50"}, {"task", "1 of 1"}, {"start", "8 of 1"}} {
		b.expect("alice", `/events "`+entry[0]+`"`, entry[1])
	}
	time.Sleep(1500 * time.Millisecond) // 观察窗口覆盖一次空闲检查，常驻组件应保持原进程。
	if state := b.waitRuntime(sleeperID, "ACTIVE"); state != awake {
		t.Fatalf("always-on runtime changed: %+v, want %+v", state, awake)
	}
	policy("150ms")
	asleep()
	b.admin(http.MethodPut, "/api/v2/core/sleep", map[string]any{"mode": "always_on", "idle_timeout": "150ms"}, http.StatusOK)
	b.waitRuntime(sleeperID, "ACTIVE")
}

// TestComponentSleepRestart 验证休眠水合保留目录与计时器，按需交付并遵守离线修改后的常驻设置。
func TestComponentSleepRestart(t *testing.T) {
	reader := sdk.NewPlugin()
	reader.Command("catalog").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		entries, err := commandapi.List(c)
		for _, entry := range entries {
			if entry.PluginID == sleeperID && entry.RouteID == "cmd.nudge" {
				return message.Text(entry.Description), err
			}
		}
		return nil, fmt.Errorf("suspended command is missing: %v", err)
	})
	now := clock.New(time.Now())
	options := setup{clock: now, args: []string{"SLEEP_MIN_UPTIME=50ms,SLEEP_COLD_START_WINDOW=1h,SLEEP_COLD_START_MAX=100"},
		settings:   map[string]any{"default_locale": "zh-CN", "sleep": map[string]any{"mode": "component_idle", "idle_timeout": "150ms", "plugins": map[string]any{sleeperID: "150ms"}}},
		components: []development.Component{native("reader", reader, noteResources())}}
	b := boot(t, options)
	b.install(sleeperID, nativePackage(t, sleeperID, "1.0.0", "migration_mode: self", "prepare_effects: managed_db"))
	b.expect("alice", "/arm "+now.Now().Add(time.Hour).Format(time.RFC3339Nano))
	b.expect("alice", "/repeat "+now.Now().Add(30*time.Minute).Format(time.RFC3339Nano))
	b.toolPolicy(sleeperID, "mcp/files/write")
	b.admin(http.MethodPut, "/api/v2/tools/policies", map[string]any{"plugin_id": sleeperID, "service": "mcp/files/write", "policy": "deny"}, http.StatusOK)
	before := b.waitRuntime(sleeperID, "SUSPENDED")

	// 1. 离线期间过期的一次性任务丢弃；重启读取目录保持原休眠状态与本地化说明。
	b.stop()
	now.Advance(40 * time.Minute)
	options.dir = b.dir
	b = boot(t, options)
	if after := b.waitRuntime(sleeperID, "SUSPENDED"); after != before {
		t.Fatalf("restart changed suspended runtime: %+v, want %+v", after, before)
	}
	for _, name := range []string{"agent/probe", "mcp/files/write"} {
		entry := b.toolPolicy(sleeperID, name)
		if name == "mcp/files/write" && (entry.Default != "confirm" || entry.Override != "deny") {
			t.Fatalf("hydrated operation = %+v", entry)
		}
	}
	b.expect("alice", "/catalog", "唤醒组件")
	if after := b.waitRuntime(sleeperID, "SUSPENDED"); after != before {
		t.Fatalf("catalog queries woke component: %+v, want %+v", after, before)
	}

	// 2. 未来的一次性、周期和静态计划各自唤醒原代次，命令随后仍可按需唤醒。
	for _, tick := range []struct {
		advance time.Duration
		text    string
	}{{20 * time.Minute, "woken by schedule"}, {30 * time.Minute, "periodic wake"}, {30 * time.Minute, "static wake"}} {
		now.Advance(tick.advance)
		eventually(t, tick.text, func() bool { return slices.Contains(b.platform.texts(), tick.text) })
		if state := b.waitRuntime(sleeperID, "SUSPENDED"); state.GenerationID != before.GenerationID {
			t.Fatalf("schedule changed generation: %+v", state)
		}
	}
	if slices.Contains(b.platform.texts(), "expired task") {
		t.Fatal("expired one-time task was delivered")
	}
	b.expect("alice", "/nudge", "nudged")
	b.waitRuntime(sleeperID, "SUSPENDED")
	b.expect("alice", "/events start", "6 of 1")
	b.waitRuntime(sleeperID, "SUSPENDED")

	// 3. 停机后更改全局或逐插件策略，下一次启动立即恢复进程。
	for _, change := range []struct{ mode, policy string }{{"always_on", "150ms"}, {"component_idle", "never"}} {
		b.stop()
		path := filepath.Join(b.dir, "core_config.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var configuration map[string]any
		if err := json.Unmarshal(raw, &configuration); err != nil {
			t.Fatal(err)
		}
		configuration["sleep"] = map[string]any{"mode": change.mode, "idle_timeout": "150ms", "plugins": map[string]any{sleeperID: change.policy}}
		writeJSON(t, path, configuration)
		b = boot(t, options)
		if state := b.waitRuntime(sleeperID, "ACTIVE"); state.GenerationID != before.GenerationID {
			t.Fatalf("resident recovery changed generation: %+v", state)
		}
		b.admin(http.MethodPut, "/api/v2/core/sleep", map[string]any{"mode": "component_idle", "idle_timeout": "150ms"}, http.StatusOK)
		b.admin(http.MethodPut, "/api/v2/plugins/"+sleeperID+"/sleep-policy", map[string]any{"policy": "150ms"}, http.StatusOK)
		b.waitRuntime(sleeperID, "SUSPENDED")
	}

	// 4. 包内文案损坏时保留失败诊断，撤销路由与动态声明。
	b.stop()
	paths, err := filepath.Glob(filepath.Join(b.dir, "packages", sleeperID, "*", "i18n", "zh-CN.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("installed catalog = %v, %v", paths, err)
	}
	if err := os.WriteFile(paths[0], []byte(`{"commands":`), 0o600); err != nil {
		t.Fatal(err)
	}
	b = boot(t, options)
	if state := b.waitRuntime(sleeperID, "FAILED"); state.GenerationID != before.GenerationID || !strings.Contains(state.Reason, "installed message catalog") {
		t.Fatalf("invalid catalog runtime = %+v", state)
	}
	if entry := b.toolPolicy(sleeperID, "mcp/files/write"); entry.Default != "unknown" || len(entry.Identities) != 0 {
		t.Fatalf("invalid catalog exposed declarations: %+v", entry)
	}
}
