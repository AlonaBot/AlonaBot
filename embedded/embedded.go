// Package embedded 在 Go 主程序中装配 Core，或把 Core 嵌入已有的 HTTP 服务。
package embedded

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"syscall"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/cli/console"
	"github.com/AlonaBot/AlonaBot/internal/cli/development"
	"github.com/AlonaBot/AlonaBot/internal/core/app"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

type builder struct {
	options app.Options
	console bool
	errors  []error
}

// New 创建 Core 建造者，可分步设置，最后调用 Start 或 Run。
//
//	bot := embedded.New().Plugin(plugin)
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func New() *builder { return &builder{} }

// Plugin 登记一个插件或 Agent 对象，身份由组件资源确定。
//
//	bot.Plugin(plugin)
//
// nil、重复组件及资源错误在启动时返回。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Plugin(root *sdk.Plugin) *builder {
	b.options.Owners = append(b.options.Owners, root)
	b.options.Components = append(b.options.Components, development.PluginComponent(root).Resolve)
	return b
}

// Adapter 登记实现 adapter.Adapter[I] 的对象，身份由组件资源确定。
//
//	bot.Adapter(platform)
//
// 类型、重复组件及资源错误在启动时返回。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Adapter[I adapter.Instance](platform adapter.Adapter[I]) *builder {
	b.options.Owners = append(b.options.Owners, platform)
	b.options.Components = append(b.options.Components, func() (launch.Development, error) {
		value := reflect.ValueOf(platform)
		if !value.IsValid() || value.Kind() == reflect.Pointer && value.IsNil() {
			return launch.Development{}, fmt.Errorf("adapter %T is nil", platform)
		}
		return development.AdapterComponent(platform).Resolve()
	})
	return b
}

// WebUI 以 fsys 的根目录作为管理端的开发 WebUI。
//
//	bot.WebUI(os.DirFS("dist"))
//
// 文件系统只能登记一次。开发资源不参与 Admin API 版本检查。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) WebUI(fsys fs.FS) *builder {
	b.options.WebUIs = append(b.options.WebUIs, fsys)
	return b
}

// DataDir 指定状态目录。Start 缺省使用停止时删除的临时目录，Run 缺省使用 data。
//
//	bot.DataDir("/var/lib/alonabot")
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) DataDir(dir string) *builder {
	b.options.DataDir = dir
	return b
}

// Listen 开启管理 HTTP 监听，地址为 host:port，端口可为 0。非回环监听按 Core 设置校验。
//
//	bot.Listen("127.0.0.1:7650")
//
// Start 缺省关闭管理监听。地址无效时启动返回错误。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Listen(addr string) *builder {
	b.options.Listen = &addr
	return b
}

// LogLevel 覆盖 Run 的日志级别，重载文件设置后仍有效。
//
//	bot.LogLevel(slog.LevelDebug)
//
// 与 Start 一起使用时返回错误。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) LogLevel(level slog.Level) *builder {
	b.options.LogLevel = &level
	return b
}

// LogFormat 覆盖 Run 的 stderr 日志格式，接受 text 和 json。
//
//	bot.LogFormat("json")
//
// 与 Start 一起使用或格式无效时返回错误。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) LogFormat(format string) *builder {
	b.options.LogFormat = &format
	return b
}

// Args 追加调优参数或参数文件，后于 ALONABOT_ARGS 应用。
//
//	bot.Args("REQUEST_TIMEOUT=30s")
//
// 参数无效时启动返回错误。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Args(values ...string) *builder {
	b.options.Args = append(b.options.Args, values...)
	return b
}

// Console 启用 Run 的终端对话，并授予本地终端用户管理权限。
//
//	bot.Console()
//
// 与 Start 一起使用时返回错误。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Console() *builder {
	b.console = true
	return b
}

// BaseURL 覆盖运行用的绝对 HTTP(S) 地址，可包含宿主挂载的路径前缀。
//
//	bot.BaseURL("https://example.com/bot")
//
// 地址无效时启动返回错误，地址只保留在内存中。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) BaseURL(raw string) *builder {
	if err := settings.ValidateEmbeddedBaseURL(raw); err != nil {
		b.errors = append(b.errors, fmt.Errorf("BaseURL: %w", err))
	} else {
		b.options.Settings.BaseURL = raw
	}
	return b
}

// Instance 为指定平台登记账号。相同实例名的文件配置由代码配置覆盖。
//
//	bot.Instance("telegram", "mybot", map[string]any{"token": token})
//
// config 在登记时编码，nil 表示空对象。重复的实例名、无效配置和未知平台在启动时报告。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Instance(platform, id string, config map[string]any) *builder {
	raw, err := encodeConfig(config)
	if err != nil {
		b.errors = append(b.errors, fmt.Errorf("instance %q: %w", id, err))
	}
	b.options.Settings.Instances = append(b.options.Settings.Instances, settings.InstanceOverride{Platform: platform, ID: id, Config: raw})
	return b
}

// PluginConfig 完整替换本建造者登记组件的配置。
//
//	bot.PluginConfig("alonabot-plugin-notify", values)
//
// values 在登记时编码，nil 表示空对象。编码、Schema 和配置回调错误在启动时报告。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) PluginConfig(id string, values map[string]any) *builder {
	raw, err := encodeConfig(values)
	if err != nil {
		b.errors = append(b.errors, fmt.Errorf("plugin %q configuration: %w", id, err))
	} else if _, err := validate.PluginID(id); err != nil {
		b.errors = append(b.errors, fmt.Errorf("PluginConfig: %w", err))
	} else {
		if b.options.PluginConfigs == nil {
			b.options.PluginConfigs = make(map[string]json.RawMessage)
		}
		b.options.PluginConfigs[id] = raw
	}
	return b
}

// Admin 授予平台用户 Core Admin 权限，用户身份为 platform:userID。
//
//	bot.Admin("telegram:123456")
//
// 格式错误在启动时返回，用户身份只保留在内存中。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Admin(identity string) *builder {
	platform, user, ok := strings.Cut(identity, ":")
	_, err := validate.PluginID(strings.Replace(platform, "-", "_", 1))
	if !ok || err != nil || strings.TrimSpace(user) == "" {
		b.errors = append(b.errors, fmt.Errorf("invalid admin %q: expected platform:userID", identity))
	} else {
		b.options.RuntimeAdmins = append(b.options.RuntimeAdmins, settings.Admin{AdapterID: platform, UserID: user})
	}
	return b
}

// Core 持有一次嵌入运行，取消 Start 的 context 后调用 Wait 取得停止结果。
type Core struct{ core *app.Core }

// Start 激活全部开发组件后交回 Core。取消 ctx 开始停止。
//
//	core, err := bot.Start(ctx)
//
// 设置、启动和清理错误随结果返回。嵌入方式见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Start(ctx context.Context) (*Core, error) {
	options := b.options
	options.Embedded = true
	problems := append([]error(nil), b.errors...)
	if b.console {
		problems = append(problems, errors.New("Console requires Run"))
	}
	if options.LogLevel != nil {
		problems = append(problems, errors.New("LogLevel requires Run"))
	}
	if options.LogFormat != nil {
		problems = append(problems, errors.New("LogFormat requires Run"))
	}
	options.Validation = errors.Join(problems...)
	core, err := app.Start(ctx, options)
	if err != nil {
		return nil, err
	}
	return &Core{core: core}, nil
}

// Run 在主程序中运行 Core，接管 SIGINT 和 SIGTERM，并等待运行资源归还。
//
//	err := bot.Console().Run()
//
// 正常停止返回 nil，设置、运行或停止出错时返回错误。用法见 https://alonabot.github.io/docs/tutorial/project。
func (b *builder) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	options := b.options
	options.ValidateBeforeOpen = true
	options.Validation = errors.Join(b.errors...)
	if options.DataDir == "" {
		options.DataDir = "data"
	}
	var readConsole func(context.Context, *app.Core)
	if b.console {
		readConsole = console.Configure(&options)
	}
	core, err := app.Start(ctx, options)
	if err == context.Canceled {
		return nil
	}
	if err != nil {
		return err
	}
	if readConsole != nil {
		readConsole(ctx, core)
	}
	return core.Wait()
}

// Wait 等待 Core 停止，多次调用返回同一结果。正常停止返回 nil；运行或清理失败时返回原因。
//
//	cancel()
//	err := core.Wait()
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (c *Core) Wait() error { return c.core.Wait() }

// Handler 提供插件路由、平台回调和媒体。私有页面返回 401，停止后返回 503。
//
//	mux.Handle("/bot/", http.StripPrefix("/bot", core.Handler()))
//
// 挂载前缀应与 BaseURL 的路径一致。
//
// 见 https://alonabot.github.io/docs/tutorial/project。
func (c *Core) Handler() http.Handler { return c.core.Handler() }

// encodeConfig 在登记时验证可编码性并冻结配置对象。
func encodeConfig(values map[string]any) (json.RawMessage, error) {
	if values == nil {
		return json.RawMessage("{}"), nil
	}
	return json.Marshal(values)
}
