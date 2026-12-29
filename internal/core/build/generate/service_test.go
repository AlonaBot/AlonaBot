package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestScanAgentHooksOnDemand 验证独立 Agent 钩子方法与子插件辅助封装按需生成 Schema，未调用钩子时生成零冗余 Schema。
func TestScanAgentHooksOnDemand(t *testing.T) {
	t.Run("modifier and observer via Plugin, SubPlugin and helper", func(t *testing.T) {
		dir, workFile := writeTestPluginModule(t, map[string]string{
			"plugin.go": `package demo

import (
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook"
	"example.com/demo/helper"
)

func New() *sdk.Plugin {
	p := sdk.NewPlugin()
	p.BeforeAgentRequest().Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
		return hook.RequestPatch{}, nil
	})
	helper.RegisterCompactObserver(p.Sub("mem"))
	return p
}
`,
			"helper/helper.go": `package helper

import (
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook/compact"
)

func RegisterCompactObserver(sub *sdk.SubPlugin) {
	sub.AfterAgentCompact().ID("audit").Handle(func(c *sdk.AgentHookContext, out compact.Outcome) error {
		return nil
	})
}
`,
		})

		result, err := Scan(t.Context(), Options{Dir: dir, WorkFile: workFile})
		if err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		if len(result.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", result.Diagnostics)
		}
		schemas := result.Binding.Resources.ServiceSchemas
		for _, want := range []string{
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook.RequestInput",
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook.RequestPatch",
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook/compact.Outcome",
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook.Observed",
		} {
			if _, ok := schemas[want]; !ok {
				t.Fatalf("missing expected schema %q; got keys %v", want, schemaKeys(schemas))
			}
		}
		for _, unwanted := range []string{
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook.RunInput",
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook.StreamInput",
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook.ToolCallInput",
			"github.com/AlonaBot/AlonaBot/sdk/agent/hook/compact.Input",
		} {
			if _, ok := schemas[unwanted]; ok {
				t.Fatalf("unexpected unused hook schema %q was generated", unwanted)
			}
		}
	})

	t.Run("plain plugin without Agent hooks generates no hook schemas", func(t *testing.T) {
		dir, workFile := writeTestPluginModule(t, map[string]string{
			"plugin.go": `package demo

import "github.com/AlonaBot/AlonaBot/sdk"

func New() *sdk.Plugin {
	p := sdk.NewPlugin()
	p.Command("ping").Handle(func(c *sdk.CommandContext) error { return c.Reply("pong") })
	return p
}
`,
		})

		result, err := Scan(t.Context(), Options{Dir: dir, WorkFile: workFile})
		if err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		if len(result.Diagnostics) != 0 {
			t.Fatalf("unexpected diagnostics: %+v", result.Diagnostics)
		}
		if len(result.Binding.Resources.ServiceSchemas) != 0 {
			t.Fatalf("expected no service schemas, got %v", schemaKeys(result.Binding.Resources.ServiceSchemas))
		}
	})
}

// TestScanPubSubNewTypeCheck 验证构建期扫描器按 pubsub.New 校验载荷类型为包级具名非泛型类型。
func TestScanPubSubNewTypeCheck(t *testing.T) {
	dir, workFile := writeTestPluginModule(t, map[string]string{
		"plugin.go": `package demo

import (
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/pubsub"
)

type Box[T any] struct{ Value T }

var badTopic = pubsub.New[Box[int]]("demo/bad")

func New() *sdk.Plugin {
	p := sdk.NewPlugin()
	p.Subscribe(badTopic).Handle(func(c *sdk.SubscriptionContext, v Box[int]) error { return nil })
	return p
}
`,
	})

	result, err := Scan(t.Context(), Options{Dir: dir, WorkFile: workFile})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	found := false
	for _, diag := range result.Diagnostics {
		if strings.Contains(diag.Message, "service type must be a package-level named non-generic type") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected non-generic diagnostic for pubsub.New, got: %+v", result.Diagnostics)
	}
}

// writeTestPluginModule 在临时目录构造指向当前仓库的最小插件工程与临时 go.work，用于离线测试 Scan。
func writeTestPluginModule(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	repoRoot, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	goModRaw, err := os.ReadFile(filepath.Join(repoRoot, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	goVersion := "go 1.25.0"
	for line := range strings.SplitSeq(string(goModRaw), "\n") {
		if strings.HasPrefix(line, "go ") {
			goVersion = strings.TrimSpace(line)
			break
		}
	}

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "demo")
	all := map[string]string{
		"plugin.yaml": "id: demo\nname: Demo\nversion: 0.1.0\nauthor: AlonaBot\nrole: plugin\nsource: example.com/demo\n",
		"go.mod":      "module example.com/demo\n\n" + goVersion + "\n",
	}
	for name, content := range files {
		all[name] = content
	}
	for name, content := range all {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	workFile := filepath.Join(root, "go.work")
	workContent := goVersion + "\n\nuse (\n\t\"" + filepath.ToSlash(repoRoot) + "\"\n\t\"./demo\"\n)\n"
	if err := os.WriteFile(workFile, []byte(workContent), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, workFile
}

// schemaKeys 返回已生成 Schema 的键列表，便于测试失败时定位。
func schemaKeys(schemas map[string][]byte) []string {
	keys := make([]string, 0, len(schemas))
	for k := range schemas {
		keys = append(keys, k)
	}
	return keys
}
