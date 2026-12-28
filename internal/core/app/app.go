// Package app 装配 Core、插件 RPC 和后端 HTTP，并把组件启动描述交给运行队列。
//
// 调用方用 [Start] 启动 Core，取消传入的 context 后调用 [Core.Wait] 等待资源释放。
// 嵌入模式下，宿主可通过 [Core.Handler] 挂载公开路由。
// 支持进程重启的入口在停止后消费 [RestartSpec]，再通过 [Reexec] 交接；开发 CLI 可热部署组件。
// 已安装组件仍由独立进程运行。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// Options 汇总一次运行的装配参数；监听与日志覆盖为 nil 时沿用 core_config.json。
type Options struct {
	Harness            *inproc.Harness                     // 本次 Core 与同进程测试套件共享的桥接对象。
	Embedded           bool                                // 由宿主管理进程状态，只在显式 Listen 时开启端口。
	Settings           settings.Overrides                  // 由代码登记的非持久化设置。
	PluginConfigs      map[string]json.RawMessage          // 各组件本次启动的配置覆盖。
	Owners             []any                               // 本次 Core 独占使用的同进程组件对象。
	Validation         error                               // 建造者收集的设置错误。
	ValidateBeforeOpen bool                                // 建造者先汇总代码设置，再打开状态库。
	ConsoleOutput      io.Writer                           // 文本日志与交互提示符共享的输出入口。
	DataDir            string                              // 原样交给 filepath.Abs；不设缺省值
	Args               []string                            // 调优参数与参数文件，后于 ALONABOT_ARGS 应用
	Components         []launch.DevelopmentSource          // 开发组件，按登记顺序。
	Listen             *string                             // 覆盖本次 HTTP 监听地址，仍校验非 loopback 监听的安全条件。
	LogLevel           *slog.Level                         // 覆盖本次全局级别，设置重载后仍优先。nil 时跟随 core_config.json。
	LogFormat          *string                             // 覆盖本次启动的 stderr 日志格式。
	DefaultStderrLevel *slog.Level                         // 未显式传入 LogLevel 时的 stderr 阈值；nil 时沿用来源级别。
	Stdio              bool                                // 本次全部 Native 独立进程使用 stdio；同进程 Session 保持 loopback TCP。
	WebUIs             []fs.FS                             // 开发 WebUI；多于一个或含 nil 时返回原有的用法错误
	RuntimeAdapters    map[string]settings.AdapterSettings // 本次运行的内置 Adapter 归属与实例，不写入设置文件。
	RuntimeAdmins      []settings.Admin                    // 追加到本次运行的 Core Admin，设置重载后仍保留。
	InitialEnviron     []string                            // 启动极早期捕获的未修改环境变量快照；为空时由 Start 入口捕获。
	DevelopmentMode    bool                                // 以开发组件模式（如 alonabot run <dir>）启动时为真，禁止自更新。
	RestartSupported   bool                                // 仅当调用入口（如 CLI）会在 Wait 后接管 RestartSpec 重启进程时为真。
}

// Core 持有已装配的运行资源；取消 Start 的 context 后调用 Wait 等待停止结果。
type Core struct {
	assembly            *assembly
	store               *state.Store
	output              *logging.Output
	trace               *tracing.Store
	traceEnabled        bool
	logLevel            *slog.Level // 本次显式覆盖；nil 时随 core_config.json 的 log.level 刷新。
	stderrLevel         *slog.Level // 未覆盖 LogLevel 时的 stderr 额外阈值；nil 表示跟随全局。
	values              tune.Values
	developmentAdapters map[string]string // Adapter ID 到开发组件 ID，供配置实例归属使用。
	stdio               bool              // 热重载描述沿用本次 Native 传输覆盖。
	stopping            chan struct{}     // 关闭后解除仍在等待管理操作的 HTTP 请求。
	dir                 string
	http                *http.Server
	httpErrors          chan error
	handler             *embeddedHTTP
	httpClient          *http.Client
	cancelRuntime       context.CancelFunc

	embedded      bool
	temporary     bool
	releaseOwners func()
	background    sync.WaitGroup     // 停机时等待其后台任务结束后再停止组件与关闭状态库。
	startedAt     time.Time          // Core 启动的 UTC 墙钟时刻。
	telemetry     *telemetry.Sampler // 后台周期采样 Core 与各组件进程树的资源开销。
	monitors      sync.WaitGroup     // 停止后等待退出观察者交还清理权，再关闭共享资源。
	done          chan struct{}      // err 写入后关闭，允许多个 Wait 读取同一结果。
	err           error

	initialEnviron   []string        // 代理环境变量改写前捕获的原始进程环境快照。
	executablePath   string          // 启动早期解析并固定的 Core 可执行文件路径。
	developmentMode  bool            // 本次是否处于开发组件或开发 WebUI 模式。
	restartSupported bool            // 当前启动入口是否支持消费 RestartSpec 执行原地重启。
	lifecycleSignal  chan struct{}   // 独立于管理任务等待组的进程级重启/停机通知通道。
	lifecycleMu      sync.Mutex      // 串行化动作接纳与 stopping 关闭，并保护重启交接结果。
	lifecycleAction  LifecycleAction // 首次接纳后锁存，拒绝的请求保持原状态。
	locksReleased    bool            // shutdown 完整释放全部组件、监听、SQLite 与 core.lock 后置真。
}

// Start 完成身份检查、握手、注册与激活后返回 Core；失败时清理已启动的部分。
// 启动期间 ctx 取消且清理成功时返回 context.Canceled，清理错误随启动错误一起返回。
func Start(ctx context.Context, options Options) (*Core, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	options.PluginConfigs = maps.Clone(options.PluginConfigs)
	var temporary bool
	if options.Embedded && options.DataDir == "" {
		dir, err := os.MkdirTemp("", "alonabot-")
		if err != nil {
			return nil, fmt.Errorf("create temporary Core data directory: %w", err)
		}
		options.DataDir, temporary = dir, true
	}
	return start(ctx, options, temporary)
}

// Wait 等待 Core 停止；组件停止超时或开发组件异常退出时返回含组件 ID 的错误。
func (c *Core) Wait() error {
	<-c.done
	return c.err
}

// Handler 返回嵌入模式下供宿主挂载的公开路由。
func (c *Core) Handler() http.Handler { return c.handler }

// ExecutablePath 返回启动极早期解析并锁定的 Core 可执行文件绝对路径。
func (c *Core) ExecutablePath() string { return c.executablePath }

// DevelopmentMode 报告本次 Core 是否以开发组件或开发 WebUI 模式启动。
func (c *Core) DevelopmentMode() bool { return c.developmentMode }

// CanRestart 报告当前启动入口是否接入了 RestartSpec 接管闭环且解析到可执行文件路径。
func (c *Core) CanRestart() bool { return c.restartSupported && c.executablePath != "" }

// ListenAddr 返回本次 Core 实际监听的 HTTP 地址；未开启 HTTP 监听时返回空串。
func (c *Core) ListenAddr() string {
	if c.http == nil {
		return ""
	}
	return c.http.Addr
}

// ActiveComponentCount 返回当前已激活组件数，exclude 中的内置组件不计入。
func (c *Core) ActiveComponentCount(exclude ...string) int {
	if c.assembly == nil || c.assembly.slots == nil {
		return 0
	}
	return c.assembly.slots.Registry.ActiveCount(exclude...)
}

// StderrLevel 返回当前 stderr 文本日志生效的最低级别。
func (c *Core) StderrLevel() slog.Level {
	if c.stderrLevel != nil {
		return *c.stderrLevel
	}
	if c.logLevel != nil {
		return *c.logLevel
	}
	return c.output.Levels().Global()
}
