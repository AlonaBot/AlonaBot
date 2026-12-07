package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// runInProcess 使用 Core 显式提供的参数运行插件；环境变量、工作目录与默认 Logger 保持进程级含义。
func runInProcess(root *Plugin, l *inproc.Launch) error {
	launch, err := inProcessLaunch(l)
	if err != nil {
		return err
	}
	return run(root, launch, l.Binding)
}

// runAdapterInProcess 使用显式参数运行 Adapter，复用独立进程入口的握手、激活与停止流程。
func runAdapterInProcess(a adapterBinding, l *inproc.Launch) error {
	launch, err := inProcessLaunch(l)
	if err != nil {
		return err
	}
	return runAdapterSession(a, launch, l.Binding, l.AdapterFixture)
}

// inProcessLaunch 将同进程启动参数转为 SDK 的 TCP 启动描述，拒绝 nil 参数。
func inProcessLaunch(l *inproc.Launch) (launch, error) {
	if l == nil {
		return launch{}, errors.New("in-process launch is nil")
	}
	return launch{pluginID: l.PluginID, transport: wire.TransportTCP, addr: l.Addr, secret: l.Secret, digest: l.BuildDigest, runtimeLockPath: l.RuntimeLockPath, log: l.Log, inProcess: true}, nil
}

type componentContextKey struct{}

// componentSession 持有一次启动的全部 SDK 状态；只在独立进程入口发布默认归属。
// callbacks 保留仍在执行的生命周期回调，同进程入口等它们退出后才释放 runtime.lock。
type componentSession struct {
	plugin       *Plugin // 准备期绑定，HTTP 与生命周期共享同一覆盖值所有者。
	ctx          context.Context
	cancel       context.CancelFunc // 准备期断链或 Session 关闭时取消阶段回调。
	database     *dbhook.Session
	active       atomic.Pointer[activation]
	translations atomic.Pointer[translationSession]
	level        slog.LevelVar
	log          slog.Handler // Core 提供的日志目标；nil 时使用默认 Handler。
	source       []slog.Attr
	inProcess    bool
	callbacks    sync.WaitGroup
	callbackMu   sync.Mutex // 与关闭同步，防止看门狗超时后又开始一个用户回调。
	closing      bool
}

var defaultSession atomic.Pointer[componentSession]

// init 将进程内启动入口和分类包所需的组件运行态接入共享登记表。
func init() {
	inproc.Plugin = func(plugin any, l *inproc.Launch) error { return runInProcess(plugin.(*Plugin), l) }
	inproc.PluginEntry = func(plugin any) string { return plugin.(*Plugin).entry }
	inproc.PluginProcess = func(plugin any, binding componentresources.Binding) error {
		return runProcess(plugin.(*Plugin), binding)
	}
	inproc.Adapter = adapterRunner{}
	dbhook.Logger = componentLogger

	registry.Parent = func(ctx context.Context) (*wire.Inbound, bool) {
		c, ok := ctx.Value(rpcContextKey{}).(*invocation)
		if !ok {
			return nil, false
		}
		return c.inbound, c.active.Load()
	}
	registry.Action = func(ctx context.Context, to, name string, version uint32, params any) (json.RawMessage, error) {
		return callAction(ctx, nil, to, name, version, params, "")
	}

	registry.Translate = translateDefault
	registry.DataDir = dataDir
	registry.PackageDir = packageDir
	registry.ProfileOverrides = profileOverrides
	registry.Session = currentSession
	registry.Call = callService
	registry.Decode = decodeInvocation
	registry.Logger = componentLogger
	registry.Runtime = func(ctx context.Context) (string, string, map[string][]byte) {
		l := componentFor(ctx).active.Load().l
		return l.pluginID, l.entryPackage, l.serviceSchemas
	}
}

type adapterRunner struct{}

// Run 将内部桥接调用交给同进程 Adapter 生命周期。
func (adapterRunner) Run(a any, l *inproc.Launch) error {
	return runAdapterInProcess(a.(adapterBinding), l)
}

// RunProcess 启动使用显式资源的测试 Adapter 独立进程。
func (adapterRunner) RunProcess(a any, binding componentresources.Binding) error {
	return runAdapterProcess(a.(adapterBinding), binding)
}

// newComponentSession 创建带取消与数据库作用域的运行状态，独立进程同时发布默认 Session。
func newComponentSession(inProcess bool) *componentSession {
	s := &componentSession{inProcess: inProcess, database: dbhook.New(!inProcess)}
	s.ctx, s.cancel = context.WithCancel(s.context(context.Background()))
	if !inProcess {
		defaultSession.Store(s)
	}
	return s
}

// context 将输入 context 绑定到当前组件及其数据库 Session。
func (s *componentSession) context(ctx context.Context) context.Context {
	return s.database.Context(context.WithValue(ctx, componentContextKey{}, s))
}

// componentFor 优先从输入 context 读取所属组件，否则返回独立进程的默认 Session。
func componentFor(ctx context.Context) *componentSession {
	if s, ok := ctx.Value(componentContextKey{}).(*componentSession); ok {
		return s
	}
	return defaultSession.Load()
}

// close 取消 Session 并关闭回调准入，同进程等待已准入回调退出后归还数据库资源。
func (s *componentSession) close() error {
	s.cancel()
	s.callbackMu.Lock()
	s.closing = true
	s.callbackMu.Unlock()
	if s.inProcess {
		// 看门狗结束协议等待后，用户回调可能仍持有资源；锁保留到回调实际退出。
		s.callbacks.Wait()
	}
	defaultSession.CompareAndSwap(s, nil)
	return s.database.Close()
}

// beginCallback 在关闭前登记一个在途回调；返回 true 时调用方负责调用 callbacks.Done。
func (s *componentSession) beginCallback() bool {
	s.callbackMu.Lock()
	defer s.callbackMu.Unlock()
	if s.closing {
		return false
	}
	s.callbacks.Add(1)
	return true
}

// handler binds each incoming callback to this component and its log destination.
func (s *componentSession) handler(next wire.Handler) wire.Handler {
	return func(ctx context.Context, in *wire.Inbound) wire.Response {
		if !s.beginCallback() {
			return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin session has stopped")
		}
		defer s.callbacks.Done()
		if in.Target == wire.ServiceLogSetLevel {
			return s.changeLogLevel(in)
		}
		ctx = s.context(ctx)
		if s.inProcess && s.log != nil {
			ctx = inproc.WithLogHandler(ctx, componentLogger(ctx).Handler())
		}
		return next(ctx, in)
	}
}

// componentLogger selects the component log destination and binds its session identity in-process.
func componentLogger(ctx context.Context) *slog.Logger {
	s := componentFor(ctx)
	if s == nil || !s.inProcess {
		return slog.Default()
	}
	handler := s.log
	if handler == nil {
		handler = slog.Default().Handler()
	}
	return slog.New(&componentLogHandler{Handler: &callLogHandler{Handler: handler.WithAttrs(s.source)}, session: s})
}

type componentLogHandler struct {
	slog.Handler
	session *componentSession
}

// Enabled 按当前 Session 的动态级别判断是否输出此条日志。
func (h *componentLogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.session.level.Level()
}

// WithAttrs 追加属性并保留所属 Session 和动态级别。
func (h *componentLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &componentLogHandler{Handler: h.Handler.WithAttrs(attrs), session: h.session}
}

// WithGroup 切换属性分组并保留所属 Session 和动态级别。
func (h *componentLogHandler) WithGroup(name string) slog.Handler {
	return &componentLogHandler{Handler: h.Handler.WithGroup(name), session: h.session}
}
