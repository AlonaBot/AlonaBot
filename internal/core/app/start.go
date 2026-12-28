// Package app 装配 Core 及管理 HTTP，并把组件启动描述交给运行队列。
//
// 包的组成：[Start] 按 [Options] 装配并等待全部组件激活，调用方取消 context 后经 [Core.Wait] 等待停止。
// 支持进程重启的入口在停止后消费 [RestartSpec]，再通过 [Reexec] 交接；开发 CLI 可热部署组件。
// 已安装组件仍由独立进程运行。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/gc"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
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
	management    *api.Routes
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

// startup 持有各启动阶段之间的参数和恢复快照，完成启动后由 Core 接管运行资源。
type startup struct {
	options Options
	core    *Core

	dir            string
	initialEnviron []string
	executablePath string
	webUI          fs.FS
	values         tune.Values
	overrides      []tune.Override
	stderrLevel    *slog.Level

	file          *settings.File
	configuration settings.Settings
	baseURL       *url.URL
	nonLoopback   bool
	containerHTTP bool
	installs      []component.Install
	components    []launch.Development
	environment   map[string]string

	recovery           []component.Journal
	blocked            []string
	configuredAdapters map[string]bool
	authentication     *adminauth.Auth
	adminMux           *http.ServeMux
	managementReady    chan struct{}
	adminGrants        *adminauth.PageGrants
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

// start 装配 Core，状态库接管前的失败由入口清理临时目录。
func start(ctx context.Context, options Options, temporary bool) (_ *Core, err error) {
	var c *Core
	defer func() {
		if options.Embedded && c == nil && err != nil && err != context.Canceled {
			slog.Error(fmt.Sprintf("Core startup failed: %v", err), "error", err)
		}
		if c == nil && temporary {
			if removeErr := os.RemoveAll(options.DataDir); removeErr != nil {
				err = errors.Join(err, removeErr)
			}
		}
	}()

	// 1. 解析参数并冻结可执行文件与环境快照，供进程重启复用。
	s, err := parseStartupOptions(ctx, options)
	if err != nil {
		return nil, err
	}

	// 2. 先安装启动输出。建造者核对只读输入后，再取得状态目录锁。
	if err := s.bootstrapCore(); err != nil {
		return nil, err
	}
	s.core.temporary = temporary
	defer func() {
		if c == nil {
			if s.core.releaseOwners != nil {
				s.core.releaseOwners()
			}
			if closeErr := s.core.output.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	if s.options.ValidateBeforeOpen {
		if err := s.validateStartupSources(true); err != nil {
			return nil, err
		}
	}
	store, err := state.Open(ctx, s.dir)
	if err != nil {
		if ctx.Err() == context.Canceled && launch.StartupCleanupError(err) == nil {
			return nil, context.Canceled
		}
		return nil, err
	}
	c = s.core
	c.store = store
	fail := func(err error) (*Core, error) {
		c.err = err
		if ctx.Err() == context.Canceled && launch.StartupCleanupError(err) == nil {
			c.err = nil
		}
		shutdownErr := c.shutdown()
		if c.err == nil && shutdownErr == nil {
			return nil, context.Canceled
		}
		return nil, errors.Join(err, shutdownErr)
	}

	// 3. 用状态库中的安装身份核对开发组件，同时校验监听条件。
	s.installs, err = store.Component.Installs(ctx)
	if err != nil {
		return fail(err)
	}
	if err := s.validateStartupSources(false); err != nil {
		return fail(err)
	}

	// 4. 应用实际日志、认证和代理设置，再构造会继承环境的运行服务。
	if err := s.applyStartupSettings(ctx); err != nil {
		return fail(err)
	}

	// 5. 装配业务服务并发布本次运行配置，供恢复流程使用。
	if err := s.assembleCore(ctx); err != nil {
		return fail(err)
	}

	// 6. 清理 Journal 候选并确认旧进程状态，管理服务只接手恢复后的状态。
	if err := s.recoverStartup(ctx); err != nil {
		return fail(err)
	}

	// 7. 装配管理服务和预装包，刷新组件启动所需的安装记录。
	if err := s.prepareManagement(ctx); err != nil {
		return fail(err)
	}

	// 8. 在恢复组件前开放管理 HTTP 读取，写入仍等待启动回收结束。
	if err := s.openManagement(); err != nil {
		return fail(err)
	}

	// 9. 恢复已启用安装包，再激活开发 Adapter 与其余开发组件。
	if err := s.startComponents(ctx); err != nil {
		return fail(err)
	}

	// 10. 先回收资源，再发布路由并接纳管理写入。
	if err := s.collectAndOpenWrites(ctx); err != nil {
		return fail(err)
	}

	// 11. 监控随停止信号取消，运行循环接管已装配的 Core。
	c.startLoop(ctx)
	return c, nil
}

// parseStartupOptions 解析本次运行的参数与目录，并捕获代理改写前的重启快照。
func parseStartupOptions(ctx context.Context, options Options) (*startup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	initialEnviron := slices.Clone(options.InitialEnviron)
	if len(initialEnviron) == 0 {
		initialEnviron = os.Environ()
	}
	executablePath := resolveExecutablePath()

	options.ValidateBeforeOpen = options.ValidateBeforeOpen || options.Embedded
	var webUI fs.FS
	switch {
	case len(options.WebUIs) > 1:
		options.Validation = errors.Join(options.Validation, errors.New("WebUI option may only be registered once"))
	case len(options.WebUIs) == 1 && options.WebUIs[0] == nil:
		options.Validation = errors.Join(options.Validation, errors.New("WebUI file system is required"))
	case len(options.WebUIs) == 1:
		webUI = options.WebUIs[0]
	}
	if !options.Embedded && options.LogFormat != nil && *options.LogFormat != string(logging.FormatText) && *options.LogFormat != string(logging.FormatJSON) {
		err := fmt.Errorf("unknown log format %q (want %s or %s)", *options.LogFormat, logging.FormatText, logging.FormatJSON)
		if !options.ValidateBeforeOpen {
			return nil, startupUsage(err)
		}
		options.Validation = errors.Join(options.Validation, err)
		options.LogFormat = nil
	}

	args := options.Args
	if env := os.Getenv("ALONABOT_ARGS"); env != "" {
		args = append([]string{env}, args...)
	}
	values, overrides, err := tune.Parse(args)
	if err != nil {
		if !options.ValidateBeforeOpen {
			return nil, startupUsage(err)
		}
		options.Validation = errors.Join(options.Validation, err)
		values = tune.Defaults() // 只读核对使用缺省日志缓冲，不启动服务。
		overrides = nil
	}
	dir, err := filepath.Abs(options.DataDir)
	if err != nil {
		return nil, err
	}

	return &startup{options: options, dir: dir, initialEnviron: initialEnviron, executablePath: executablePath,
		webUI: webUI, values: values, overrides: overrides}, nil
}

// bootstrapCore 在读取设置和状态库之前绑定启动输出，嵌入时沿用宿主的 Handler。
func (s *startup) bootstrapCore() error {
	o := s.options
	bootstrap := settings.Defaults()
	s.stderrLevel = o.DefaultStderrLevel
	if !o.Embedded && o.LogLevel != nil {
		bootstrap.LogLevel = *o.LogLevel
		s.stderrLevel = nil
	}
	if !o.Embedded && o.LogFormat != nil {
		bootstrap.LogFormat = *o.LogFormat
	}
	options := logging.Options{Format: logging.Format(bootstrap.LogFormat), Level: bootstrap.LogLevel, StderrLevel: s.stderrLevel, Stderr: os.Stderr, ConsoleOutput: o.ConsoleOutput, BufferRecords: s.values.LogBufferRecords}
	if o.Embedded {
		options.Host = slog.Default().Handler()
	}
	output, err := logging.Open(options)
	if err != nil {
		return startupUsage(err)
	}
	if !o.Embedded {
		slog.SetDefault(output.DefaultLogger())
	}

	s.core = &Core{
		output: output, values: s.values, dir: s.dir, logLevel: o.LogLevel, stderrLevel: s.stderrLevel,
		done: make(chan struct{}), stopping: make(chan struct{}), startedAt: time.Now().UTC(),
		initialEnviron: s.initialEnviron, executablePath: s.executablePath, stdio: o.Stdio,
		restartSupported: o.RestartSupported, lifecycleSignal: make(chan struct{}, 1), embedded: o.Embedded,
	}
	return nil
}

// validateStartupSources 冻结本次启动的设置和安装快照，并核对监听覆盖与开发组件身份。
func (s *startup) validateStartupSources(readOnly bool) error {
	// 1. 在检查组件来源前确定本次生效的监听条件。
	file, err := settings.Load(s.dir, readOnly || s.options.Embedded)
	if err != nil {
		return startupUsage(errors.Join(s.options.Validation, s.options.Settings.ValidateInstances(settings.Settings{}), err))
	}
	s.file = file
	s.configuration = file.Settings()

	// 2. 读取代码登记，再核对当前阶段可用的组件身份。
	o := s.options
	var componentsErr error
	if readOnly || !o.ValidateBeforeOpen {
		s.core.releaseOwners, err = inproc.ClaimComponents(o.Owners)
		if err != nil {
			return startupUsage(errors.Join(o.Validation, o.Settings.ValidateInstances(s.configuration), err))
		}
		componentsErr = s.loadDevelopmentComponents()
	}
	settingsErr := s.applyOverrides(o.Settings)

	// 3. 监听安全条件基于代码覆盖后的 Base URL。
	s.configuration = s.file.Settings()
	if o.LogLevel != nil {
		s.configuration.LogLevel = *o.LogLevel
	}
	if o.LogFormat != nil {
		s.configuration.LogFormat = *o.LogFormat
	}
	if err := errors.Join(o.Validation, componentsErr, validateComponents(s.components, s.installs), settingsErr, s.validateStartupListen()); err != nil {
		return startupUsage(err)
	}
	return nil
}

// validateStartupListen 解析 base_url，校验显式监听覆盖并记录容器监听提示的条件。
// base_url 指向本机且端口与原监听端口相同时，端口随 --listen 改变；经反向代理或由宿主指定的地址保持不变。
func (s *startup) validateStartupListen() error {
	baseURL, err := url.Parse(s.configuration.BaseURL)
	if err != nil {
		return fmt.Errorf("parse base_url: %w", err)
	}
	baseIP, _ := netip.ParseAddr(baseURL.Hostname())
	localBaseURL := baseIP.IsLoopback() || strings.EqualFold(strings.TrimSuffix(baseURL.Hostname(), "."), "localhost")
	if override := s.options.Listen; override != nil {
		if err := settings.ValidateListen(*override); err != nil {
			return startupUsage(fmt.Errorf("--listen: %w", err))
		}
		_, previous, _ := net.SplitHostPort(s.configuration.Listen)
		_, port, _ := net.SplitHostPort(*override)
		if localBaseURL && baseURL.Scheme == "http" && baseURL.Port() == previous && port != "0" && s.options.Settings.BaseURL == "" {
			baseURL.Host = net.JoinHostPort(baseURL.Hostname(), port)
			s.configuration.BaseURL = baseURL.String()
		}
		s.configuration.Listen = *override
	}

	hostname, _, _ := net.SplitHostPort(s.configuration.Listen)
	ip, _ := netip.ParseAddr(hostname)
	nonLoopback := !ip.IsLoopback() && !strings.EqualFold(strings.TrimSuffix(hostname, "."), "localhost")
	containerHTTP := os.Getenv("ALONABOT_CONTAINER") == "1" && baseURL.Scheme == "http" && localBaseURL
	explicitPublicListen := s.options.Listen != nil && nonLoopback
	hasTrustedProxy := len(s.configuration.TrustedProxies) != 0
	if explicitPublicListen && baseURL.Scheme != "https" && !hasTrustedProxy && !containerHTTP {
		return startupUsage(errors.New("--listen: non-loopback listen requires HTTPS base_url or trusted_proxies"))
	}

	s.baseURL = baseURL
	s.nonLoopback = nonLoopback
	s.containerHTTP = containerHTTP
	return nil
}

// loadDevelopmentComponents 读取并核对开发组件，记录开发模式和开发 Adapter 的归属。
func (s *startup) loadDevelopmentComponents() error {
	o, c := s.options, s.core
	var problems []error

	// 1. 拒绝内置 Adapter 与配置文件之间的实例归属冲突，再调用组件来源。
	for id := range o.RuntimeAdapters {
		if len(s.configuration.Adapters[id].Instances) != 0 {
			problems = append(problems, fmt.Errorf("runtime adapter_id %s conflicts with configured instances", id))
		}
	}

	// 2. 按登记顺序读取开发描述，沿用本次传输覆盖与启动错误分类。
	components := make([]launch.Development, 0, len(o.Components))
	c.developmentMode = o.DevelopmentMode || s.webUI != nil
	for _, source := range o.Components {
		entry, err := source()
		if err != nil {
			if len(o.RuntimeAdapters) != 0 {
				err = startupUsage(err)
			}
			problems = append(problems, err)
			continue
		}
		entry.Stdio = o.Stdio
		components = append(components, entry)
		_, builtin := o.RuntimeAdapters[entry.Manifest.AdapterID]
		if !builtin || entry.RunInProcess == nil {
			c.developmentMode = true
		}
	}

	// 3. 记录开发 Adapter，预装阶段据此保留平台配置。
	c.developmentAdapters = make(map[string]string)
	for _, entry := range components {
		if entry.Manifest.Role == component.RoleAdapter {
			c.developmentAdapters[entry.Manifest.AdapterID] = entry.Manifest.ID
		}
	}
	s.components = components
	return errors.Join(problems...)
}

// applyStartupSettings 安装实际日志，准备管理认证并应用代理环境及调优。
func (s *startup) applyStartupSettings(ctx context.Context) error {
	// 1. 先安装配置指定的 logger，认证和环境错误走实际日志入口。
	if err := s.configureStartupLogging(); err != nil {
		return err
	}
	if s.core.temporary {
		slog.Warn("Core is using a temporary data directory", "dir", s.dir)
	}

	// 2. 确保认证可用后才公布管理入口地址。
	if !s.options.Embedded || s.options.Listen != nil {
		if err := s.prepareStartupAuthentication(ctx); err != nil {
			return err
		}
		if s.options.Settings.BaseURL == "" {
			slog.Info("Manage Core at "+s.configuration.BaseURL, "url", s.configuration.BaseURL)
		}
	}

	// 3. 应用代理与运行时调优，后续组件继承本次环境。
	return s.applyStartupEnvironment()
}

// configureStartupLogging 安装配置指定的 logger，设置来源级别并打开启用的文件输出。
func (s *startup) configureStartupLogging() error {
	o, c, configuration := s.options, s.core, s.configuration

	// 1. 从启动日志切到运行日志，后续失败由 Core 清理已安装的输出。
	options := logging.Options{Format: logging.Format(configuration.LogFormat), Level: configuration.LogLevel, StderrLevel: s.stderrLevel, Stderr: os.Stderr, ConsoleOutput: o.ConsoleOutput, BufferRecords: s.values.LogBufferRecords}
	if o.Embedded {
		options.Host = slog.Default().Handler()
	}
	output, err := logging.Open(options)
	if err != nil {
		return startupUsage(err)
	}
	c.output = output
	if !o.Embedded {
		slog.SetDefault(output.DefaultLogger())
	}

	// 2. 应用来源级别，再记录开发 WebUI 提示并启用配置要求的文件输出。
	for id, value := range configuration.LogSources {
		if value == "inherit" {
			continue
		}
		level := logging.LevelOff
		if value == "critical" {
			level = logging.LevelCritical
		} else if value != "off" {
			if err := level.UnmarshalText([]byte(value)); err != nil {
				return err
			}
		}
		output.Levels().SetSource(id, level)
	}
	if s.webUI != nil {
		slog.Warn("development WebUI has no manifest; Admin API version compatibility is not checked")
	}
	c.traceEnabled = configuration.LogFile.Enabled && !o.Embedded
	if c.traceEnabled {
		options := logging.FileOptions{Dir: filepath.Join(s.dir, "logs"), MaxSize: configuration.LogFile.MaxSize, MaxTotal: configuration.LogFile.MaxTotal, MaxAgeDays: configuration.LogFile.MaxAgeDays}
		trace, err := tracing.Open(options, func() tracing.Retention { return tracing.Retention(s.file.ExecutionRetention()) }, output.ReportTraceError)
		if err != nil {
			output.ReportTraceError(err)
		} else {
			c.trace = trace
			options.Notify, options.Lost = trace.Wake, trace.LogFailure
		}
		if err := output.EnableFile(options); err != nil {
			return err
		}
	}
	return nil
}

// prepareStartupAuthentication 准备首次登录凭证，并把现有凭证交给已登记的同进程套件。
func (s *startup) prepareStartupAuthentication(ctx context.Context) error {
	if err := adminauth.FirstToken(ctx, s.core.store.Admin, s.dir); err != nil {
		return err
	}

	if harness := s.options.Harness; harness != nil {
		token, err := os.ReadFile(filepath.Join(s.dir, adminauth.FirstTokenFile))
		if err != nil {
			return err
		}
		harness.DebugToken = strings.TrimSpace(string(token))
	}
	return nil
}

// applyStartupEnvironment 更新进程代理变量，捕获组件继承值并应用 Core 内存调优。
func (s *startup) applyStartupEnvironment() error {
	// 1. 先写入代理覆盖，再读取组件将继承的值。
	if s.configuration.Proxy != "" && !s.options.Embedded {
		for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY"} {
			if err := os.Setenv(name, s.configuration.Proxy); err != nil {
				return fmt.Errorf("set %s: %w", name, err)
			}
		}
	}
	s.environment = make(map[string]string)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		value, exists := os.LookupEnv(name)
		if s.options.Embedded && value == "" {
			if lower := os.Getenv(strings.ToLower(name)); lower != "" {
				value, exists = lower, true
			}
		}
		if exists {
			s.environment[name] = value
		}
	}
	if s.options.Embedded && s.configuration.Proxy != "" {
		s.environment["HTTP_PROXY"], s.environment["HTTPS_PROXY"] = s.configuration.Proxy, s.configuration.Proxy
		s.core.httpClient = outboundClient(s.configuration.Proxy, s.environment["NO_PROXY"])
	}

	// 2. 记录调优覆盖来源并应用 Core 内存软限额。
	if len(s.overrides) > 0 {
		attrs := make([]any, 0, len(s.overrides))
		descriptions := make([]string, 0, len(s.overrides))
		for _, override := range s.overrides {
			attrs = append(attrs, slog.Group(override.Name, "value", override.Value, "origin", override.Origin))
			descriptions = append(descriptions, fmt.Sprintf("%s is %s (from %s)", override.Name, override.Value, override.Origin))
		}
		slog.Warn("Tuning parameters overridden: "+strings.Join(descriptions, "; "), attrs...)
	}
	if !s.options.Embedded && s.values.CoreMemorySoftLimit > 0 {
		debug.SetMemoryLimit(s.values.CoreMemorySoftLimit)
	}
	return nil
}

// assembleCore 装配 Core 的业务服务，登记开发描述并发布本次运行设置。
func (s *startup) assembleCore(ctx context.Context) error {
	c, o := s.core, s.options

	// 1. 完成内部装配后交给 Core，后续阶段失败时由 Core 停止这些服务。
	lifetime := ctx
	if o.Embedded {
		lifetime, c.cancelRuntime = context.WithCancel(context.WithoutCancel(ctx))
	}
	assembled, err := assemble(c.store, c.trace, s.dir, s.values, s.file, componentInputs{
		Harness:  o.Harness,
		Lifetime: lifetime, Stopping: c.stopping, Output: c.output, Environment: s.environment,
		Stdio: o.Stdio, RuntimeAdapters: o.RuntimeAdapters, PluginConfigs: o.PluginConfigs,
	})
	if err != nil {
		return err
	}
	c.assembly = assembled

	// 2. 发布恢复和首次服务请求所需的开发描述、入口及权限。
	for _, entry := range s.components {
		assembled.slots.Registry.SetDevelopment(entry)
	}
	assembled.broker.Register(assembled.mux)
	assembled.media.AddURLService(assembled.mux, s.baseURL)
	var runtimeAdmins []policy.Admin
	for _, admin := range o.RuntimeAdmins {
		runtimeAdmins = append(runtimeAdmins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	assembled.policy.SetRuntimeAdmins(runtimeAdmins)
	c.applySettings(s.configuration)
	return nil
}

// recoverStartup 保留待恢复的 Journal 快照并回收候选，记录仍占用运行资源的组件。
func (s *startup) recoverStartup(ctx context.Context) error {
	// 1. 恢复前保留 Journal 快照，后续组件启动据此识别提交与未提交代次。
	recovery, err := s.core.store.Component.Journals(ctx, "")
	if err != nil {
		return err
	}
	s.recovery = recovery

	// 2. 先恢复 Journal，再把仍可能运行的旧进程交给运行状态恢复。
	controller := s.core.assembly.slots
	blocked, err := controller.RecoverJournal(ctx)
	if err != nil {
		return err
	}
	for _, id := range blocked {
		slog.Error(fmt.Sprintf("The previous process of component %s may still be running", id), "plugin_id", id)
	}
	s.blocked, err = controller.RecoverRuntime(ctx, s.installs, blocked)
	return err
}

// prepareManagement 创建认证路由与管理服务，登记预装和配置启用意图后刷新安装快照。
func (s *startup) prepareManagement(ctx context.Context) error {
	c := s.core

	// 1. 建立管理写入门禁，设置发布在启动回收前由启动流程独占。
	s.authentication = adminauth.New(c.store.Admin, time.Now, s.baseURL, s.dir)
	s.adminMux = http.NewServeMux()
	s.authentication.Routes(s.adminMux)
	s.managementReady = make(chan struct{})
	s.adminGrants = &adminauth.PageGrants{}
	values := s.values
	management, bundles, err := c.newManagement(ctx, s.components, s.webUI, &values, s.managementReady, s.adminGrants, s.environment)
	if err != nil {
		return err
	}

	// 2. 按预装与配置启用的结果重读安装记录，供组件启动使用。
	if !s.options.Embedded {
		if err := c.preinstall(ctx, management, bundles); err != nil {
			return err
		}
	}
	s.configuredAdapters, err = c.configuredAdapters(ctx, management, bundles)
	if err != nil {
		return err
	}
	s.installs, err = c.store.Component.Installs(ctx)
	return err
}

// openManagement 绑定管理与组件共用的 HTTP 监听器，并记录监听条件。
func (s *startup) openManagement() error {
	s.core.bindHTTP(s.baseURL, s.authentication, s.adminGrants)
	if s.options.Embedded && s.options.Listen == nil {
		slog.Info("Core started")
		return nil
	}
	if err := s.core.serveHTTP(s.baseURL, s.configuration.Listen, s.authentication, s.adminMux, s.managementReady); err != nil {
		return err
	}

	containerWithoutProxies := s.containerHTTP && len(s.configuration.TrustedProxies) == 0
	if s.nonLoopback && containerWithoutProxies {
		slog.Warn("listening on all interfaces inside a container; publish the port to the host loopback only")
	}
	slog.Info("HTTP listener started at "+s.core.http.Addr, "listen", s.core.http.Addr)
	slog.Info("Core started")
	return nil
}

// startComponents 先恢复已启用安装包，再按开发组件的依赖顺序启动。
func (s *startup) startComponents(ctx context.Context) error {
	if err := s.core.restoreInstalled(ctx, s.installs, s.blocked, s.recovery, s.configuredAdapters); err != nil {
		return err
	}
	return s.core.startDevelopmentComponents(ctx, s.components, s.blocked)
}

// collectAndOpenWrites 完成启动回收后发布路由并接纳管理写入。
// 进入回收前 ctx 已取消，或回收返回错误时，保留管理写入门禁。
func (s *startup) collectAndOpenWrites(ctx context.Context) error {
	// 1. 检查进入回收前的上下文状态，再回收未引用资源。
	if err := ctx.Err(); err != nil {
		return err
	}
	c := s.core
	if _, err := gc.Collect(ctx, c.store, secret.New(c.store.Component), filepath.Join(s.dir, "packages")); err != nil {
		return err
	}

	// 2. 路由接管派发后，才允许管理写入进入运行队列。
	c.assembly.router.Start()
	close(s.managementReady)
	return nil
}

// restoreInstalled 恢复已启用的适用安装包，按恢复状态决定记录故障或中止启动。
func (c *Core) restoreInstalled(ctx context.Context, installs []component.Install, blocked []string, recovery []component.Journal, configuredAdapters map[string]bool) error {
	controller := c.assembly.slots
	for _, install := range installs {
		if install.Source == component.DevelopmentSource || install.Uninstalled {
			continue
		}
		enabled, err := c.store.Component.Enabled(ctx, install.PluginID)
		if err != nil {
			return err
		}
		if !enabled {
			continue
		}

		if slices.Contains(blocked, install.PluginID) {
			continue
		}
		active, err := c.store.Component.Active(ctx, install.PluginID)
		if err != nil {
			return err
		}
		// 已提交的 Active Journal 继续保留恢复失败诊断，未完成的 Journal 另行阻止休眠水合。
		recovering, unfinished := false, false
		for _, record := range recovery {
			if record.PluginID != install.PluginID || record.Phase == component.JournalCleaned {
				continue
			}
			unfinished = unfinished || record.Unfinished()
			if record.Phase != component.JournalCommitted || record.NewGeneration == active {
				recovering = true
			}
		}
		if recovering && active == "" {
			continue // 首装未提交时保留未激活状态。
		}
		if install.UsesRouteSnapshot() && active != "" && !unfinished {
			status, err := c.store.Component.RuntimeStatus(ctx, install.PluginID)
			if err != nil {
				return err
			}
			if status.State == component.RuntimeSuspended {
				kept, err := controller.RestoreSuspended(ctx, install)
				if err != nil {
					slog.Error(fmt.Sprintf("Failed to restore suspended component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "generation_id", active, "error", err)
					continue
				}
				if kept {
					continue
				}
			}
		}
		recoverFailure := recovering || active != "" && install.UsesRouteSnapshot()
		err = controller.Restore(ctx, install, recoverFailure)
		if err != nil && install.Role == component.RoleWebUI && install.Entrypoint == "" {
			slog.Error(fmt.Sprintf("Failed to restore WebUI component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "error", err)
			continue
		}
		if err != nil && recoverFailure {
			slog.Log(context.Background(), logging.LevelCritical, fmt.Sprintf("Failed to recover committed generation %s of component %s: %v", active, install.PluginID, err), "plugin_id", install.PluginID, "generation_id", active, "error", err)
			continue
		}
		if err != nil && configuredAdapters[install.PluginID] {
			slog.Error(fmt.Sprintf("Failed to start configured adapter component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "error", err)
			continue
		}
		if err != nil && controller.Registry.State(install.PluginID) != host.StateDegraded.String() {
			return fmt.Errorf("start %s: %w", install.PluginID, err)
		}
	}
	return nil
}

// startDevelopmentComponents 启动显式登记的开发组件；任一启动失败时由调用方清理已运行组件。
func (c *Core) startDevelopmentComponents(ctx context.Context, components []launch.Development, blocked []string) error {
	controller := c.assembly.slots

	// 1. 开发 Adapter 先完成 REGISTER，依赖检查才能读取真实的扩展与动作声明。
	for i := range components {
		if components[i].Manifest.Role != component.RoleAdapter {
			continue
		}
		if id := components[i].Manifest.ID; slices.Contains(blocked, id) {
			return fmt.Errorf("start %s: old process may still be running", id)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := controller.StartDevelopment(ctx, components[i]); err != nil {
			return fmt.Errorf("start %s: %w", components[i].Manifest.ID, err)
		}
	}

	// 2. 校验其余开发组件的依赖，再按登记顺序启动。
	for i := range components {
		if components[i].Manifest.Role == component.RoleAdapter {
			continue
		}
		if id := components[i].Manifest.ID; slices.Contains(blocked, id) {
			return fmt.Errorf("start %s: old process may still be running", id)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		installed, err := catalog.InstalledDependencies(ctx, c.store.Component)
		if err != nil {
			return err
		}
		// 同次运行的开发插件与 Agent 都参与版本检查，保留目录参数的先后自由。
		for _, entry := range components {
			if entry.Manifest.Role != component.RoleAdapter {
				installed.Plugins[entry.Manifest.ID] = entry.Manifest.Version
			}
		}
		if err := catalog.CheckDependencies(components[i].Manifest, installed); err != nil {
			return fmt.Errorf("start %s: %w", components[i].Manifest.ID, err)
		}
		if err := controller.StartDevelopment(ctx, components[i]); err != nil {
			return fmt.Errorf("start %s: %w", components[i].Manifest.ID, err)
		}
	}
	return nil
}

// startupUsage 附加管理入口识别的无效参数错误码。
func startupUsage(err error) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: err.Error()}
}
