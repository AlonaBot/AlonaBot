// Package supervisor 把状态库、进程、传输与 Session 生命周期组装成启动和停止一个插件的完整流程。
//
// Launch 启动进程并完成握手、准备、提交与激活，任何一步失败都会结束整个进程树后再返回；
// Stop 排空并停用插件，WaitExit 在断链或退出时撤销业务入口，确认旧进程树清空后释放调度运行槽。
// Launch、Stop 和 WaitExit 的状态写入与资源清理共用状态库的逐插件锁。
//
// Prepare 返回的候选由 Prepared 持有，Activate 后移交 Running，Close 确认树退出后释放。
// 正式候选的 Journal 与恢复编排由调用方负责。
//
// 包的组成：
//   - [Launch] 启动插件；[Prepare] 只做到可以激活为止，返回 [Prepared]。
//   - [Running] 是已提交的插件进程，[Running.Stop] 停用它，[Running.StopIdle] 因空闲停止它，[Running.WaitExit] 等待它退出。
//   - [Waker] 记录当前 Session 的活动引用，唤醒休眠的插件，并防止停止正在工作的插件。
package supervisor

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/scheduler"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// memoryLimitEnv 指定 Go 运行时读取插件内存软上限的环境变量。
const memoryLimitEnv = "GOMEMLIMIT"

// Core 全局默认语言未配置时使用英语。
const defaultLocale = "en-US"

// 受管 SQLite 的文件仅允许当前用户读写。
const (
	generationDirectoryMode = 0o700
)

// Spec 描述一次插件启动。
type Spec struct {
	Role      component.Role // 必填，来自安装记录
	AdapterID string         // 安装记录绑定的平台类型
	PluginID  string
	// <plugins>/<id>：工作目录与 runtime.lock 所在；可以是相对路径，Launch 会转为绝对路径。
	PluginDir    string
	Executable   string // 已校验的入口可执行文件
	BuildDigest  []byte // 安装时已验证的归档摘要
	GenerationID string // 要激活的代次
	// Bootstrap 携带 generation_id 与候选配置等；阶段预算由 host 填写。
	Bootstrap       *pb.Bootstrap
	ConfigSchema    []byte            // 当前安装包 plugin_config_schema.json 的规范 JSON；没有配置时为 nil
	I18n            map[string][]byte // 当前包 i18n/*.json 原文；无资源时为 nil
	DefaultLocale   string            // 本次 Session 的 Core 默认语言；空值使用 en-US
	Secrets         *secret.Store     // nil 时绑定本次 Launch 使用的状态库
	KeptSecretPaths []string          // 调用方额外提供的旧 secret 路径模式
	// NewCandidate 为 true 时在 ACTIVATE 前提交 ActiveGeneration（期望旧值 ExpectedOld）；
	// false 表示普通 restart，复用已提交的代次。
	NewCandidate bool
	Development  bool   // 开发代次每次读取原始配置，快照以明文直接覆盖。
	ExpectedOld  string // 提交新候选时预期的旧 ActiveGeneration；首次激活为空
	// Stdio 为 true 时使用 stdio 传输，否则使用 TCP loopback。
	Stdio    bool
	Args     []string          // 传给插件进程的额外参数（测试辅助进程使用）
	ExtraEnv map[string]string // 额外环境变量（测试辅助进程使用）
	Limits   host.Limits
	Stop     host.StopTiming
	Log      PluginLog // 接收插件进程的输出，必须设置
	// Handler 处理插件激活后发起的业务调用。
	Handler         wire.Handler
	ObserveRejected func(context.Context, *wire.Inbound, string, pb.ErrorCode)
	Global          *wire.Budget         // Core 全局载荷预算
	MemorySoftLimit int64                // 字节；大于 0 时为插件进程设置 GOMEMLIMIT
	Scheduler       *scheduler.Scheduler // 可选；激活后接入，排空时冻结，进程树清空后释放槽
	HTTP            *httpproxy.Server    // 可选；只绑定已激活 Session 的端点
	Detach          func()               // 可选；STOPPING 或断链时撤销装配层的本次 Session 绑定。
	Acquired        func(*Prepared)      // 可选；监听器或进程取得后，发布同一准备句柄。
	Waker           *Waker               // 已安装独立插件的 Core 活动所有者；开发组件不设置。
}

// PluginLog 接收一个插件进程的输出行；Launch 在 Session 建立后调用 SetSession，之后的行带上 session_id。
type PluginLog interface {
	// Line 的签名与 process.LogFunc 相同。
	Line(pluginID, stream string, line []byte)
	SetSession(sessionID []byte)
}

// Running 持有已提交插件的实例与进程，负责 Activated 或 Degraded 实例的停止与清理。
type Running struct {
	Instance  *host.Instance   // 已提交的 Core 侧实例，激活失败时为 Degraded。
	Process   *process.Process // 插件进程及其进程树
	StartedAt time.Time        // 进程启动的墙钟时刻（UTC），供运行时间与遥测展示。
	// store 提供逐插件管理锁。
	store    *component.Store
	pluginID string
	// TCP 传输的 loopback Listener；stdio 时为 nil。
	listener  net.Listener
	timing    host.StopTiming
	scheduler *scheduler.Scheduler
	http      *httpproxy.Server
	onDetach  func()
	runtime   *runtimeRecord
	waker     *Waker

	// released 与 cleanupErr 由逐插件锁保护；进程资源只释放一次。
	released           bool
	schedulerSuspended bool  // 由逐插件锁保护；正常 IDLE 的撤销回调保留调度计划。
	cleanupErr         error // 持有逐插件锁的清理方保存资源门禁。
	exit               ExitResult
	stopResult         host.StopResult
	stopping           bool  // 显式停止已接纳，迟到的断链不触发重启。
	degraded           bool  // 激活或绑定失败需保留管理诊断。
	treeExited         bool  // 已取得 cmd.Wait 与整棵进程树退出的证据。
	releaseErr         error // 已完成进程树核验后发生的句柄释放错误。
	detached           bool
}

// Launch 启动插件并完成准备与激活；保持启动期间的逐插件锁。
func Launch(ctx context.Context, store *component.Store, spec Spec) (*Running, error) {
	unlock := store.LockPlugin(spec.PluginID)
	defer unlock()
	p, err := prepare(ctx, store, spec)
	if err != nil {
		if spec.Acquired == nil && p != nil {
			err = errors.Join(err, p.close(time.Now().Add(spec.Stop.Total)))
			if p.released {
				p.runtime.release()
			}
		}
		return nil, err
	}
	var commit func(context.Context) error
	if spec.NewCandidate {
		commit = func(ctx context.Context) error {
			return store.CommitActive(ctx, spec.PluginID, spec.ExpectedOld, spec.GenerationID)
		}
	}
	return p.activate(ctx, commit, false)
}

// Prepare 启动进程并完成 PREPARED，返回连接和进程树的唯一所有者。
// 失败时若尚未确认树清空，仍返回句柄供调用方 Close。
func Prepare(ctx context.Context, store *component.Store, spec Spec) (*Prepared, error) {
	unlock := store.LockPlugin(spec.PluginID)
	defer unlock()
	return prepare(ctx, store, spec)
}

// prepare 在已持有的逐插件锁内启动进程并准备 Session。失败且树未确认退出时返回待清理句柄。
func prepare(ctx context.Context, store *component.Store, spec Spec) (prepared *Prepared, err error) {
	// 1. 发布启动状态，并在失败时恢复原所有者或登记失败。
	if spec.Waker != nil {
		spec.Waker.preparing(spec.PluginID)
		defer func() {
			if err != nil {
				spec.Waker.failed(spec.PluginID, err)
			}
		}()
	}
	var runtime *runtimeRecord
	if spec.Role == component.RolePlugin || spec.Role == component.RoleAgent {
		key := runtimeKey{store, spec.PluginID}
		runtime = &runtimeRecord{key: key}
		previousOwner, _ := runtimeOwners.Load(key)
		var previous component.RuntimeStatus
		previous, err = store.RuntimeStatus(ctx, spec.PluginID)
		if err != nil {
			return nil, err
		}
		if err := runtime.write(ctx, component.RuntimeWaking, "starting"); err != nil {
			return nil, err
		}
		runtimeOwners.Store(key, runtime)
		defer func() {
			if err == nil {
				return
			}
			statusCtx := context.WithoutCancel(ctx)
			if previousOwner != nil {
				// SDK 的跨代次锁仍负责拒绝重复启动，失败后恢复原 Session 的状态。
				runtimeOwners.Store(key, previousOwner)
				restoreErr := store.SetRuntimeStatus(statusCtx, spec.PluginID, previous)
				if restoreErr == nil {
					logRuntimeChange(spec.PluginID, component.RuntimeWaking, previous.State, previous.Reason)
				}
				err = errors.Join(err, restoreErr)
				return
			}
			err = errors.Join(err, runtime.write(statusCtx, component.RuntimeFailed, err.Error()))
			if prepared == nil {
				runtime.release()
			}
		}()
	}

	// 2. 确认是否保存路由快照并预先校验启动资源。
	var snapshotRoutes bool
	if !spec.Development && (spec.Role == component.RolePlugin || spec.Role == component.RoleAgent) {
		in, err := store.GetInstall(ctx, spec.PluginID)
		if err != nil {
			return nil, err
		}
		snapshotRoutes = in.Source != "" && in.Source != component.DevelopmentSource
	}
	messages, schema, err := startupCatalogs(spec)
	if err != nil {
		return nil, err
	}

	// 3. 读取上一快照和路径；restart 的配置以已提交代次为准，新候选使用调用方提供的 Pending 快照。
	boot, secrets, previous, keptPaths, err := startupBootstrap(ctx, store, spec)
	if err != nil {
		return nil, err
	}

	// 4. 从同一绝对目录生成工作目录和 runtime.lock 路径，避免子进程 cwd 改变相对路径含义。
	pluginDir, sessionSecret, env, err := startupProcessEnvironment(spec, boot)
	if err != nil {
		return nil, err
	}

	// 5. TCP 传输先持有 loopback Listener，再把地址交给插件。
	var ln net.Listener
	if spec.Stdio {
		env[wire.EnvTransport] = wire.TransportStdio
	} else {
		if ln, err = wire.ListenLoopback(); err != nil {
			return nil, err
		}
		env[wire.EnvCoreAddr] = ln.Addr().String()
	}

	// 6. 启动进程；之后任何失败都由 fail 终止并确认进程树清空再返回，无法确认时错误中带上原因。
	p := &Prepared{store: store, spec: spec, listener: ln, messages: messages, snapshotRoutes: snapshotRoutes, runtime: runtime}
	startedAt := time.Now()
	p.startedAt = startedAt
	if ln != nil && spec.Acquired != nil {
		spec.Acquired(p)
	}
	proc, err := process.Start(process.Spec{PluginID: spec.PluginID, Path: spec.Executable, Dir: pluginDir,
		Args: spec.Args, Env: env, Stdio: spec.Stdio}, spec.Log.Line)
	if err != nil {
		p.logStartupFailure(err, "process_start")
		closeListener(ln)
		p.released = true
		return nil, err
	}
	p.process = proc
	if spec.Acquired != nil {
		spec.Acquired(p)
	}
	if spec.Waker != nil {
		spec.Waker.started(spec.PluginID, startedAt)
	}
	stage := "connect"
	prepareCalled := false
	var sessionID []byte
	fail := func(err error) (*Prepared, error) {
		attrs := []any{}
		if prepareCalled {
			attrs = append(attrs, "prepare_ns", p.prepareElapsed.Nanoseconds())
		}
		if sessionID != nil {
			attrs = append(attrs, "session_id", hex.EncodeToString(sessionID))
		}
		err = errors.Join(err, p.close(time.Now().Add(spec.Stop.Total)))
		p.logStartupFailure(err, stage, attrs...)
		if !p.released {
			return p, err
		}
		return nil, err
	}

	// 7. 建立连接，注册后抽取快照；新候选先持久化，restart 只核对且保持原代次不变。
	conn, err := connect(ln, proc, spec)
	if err != nil {
		return fail(err)
	}
	p.conn = conn
	exp, err := startupExpectation(ctx, store, spec, schema, secrets, sessionSecret, previous, keptPaths)
	if err != nil {
		return fail(err)
	}

	stage = "prepare"
	prepareStartedAt := time.Now()
	prep, err := host.Prepare(ctx, conn, exp, boot, spec.Limits)
	p.prepareElapsed, prepareCalled = time.Since(prepareStartedAt), true
	if err != nil {
		return fail(err)
	}
	sessionID = prep.SessionID
	for _, correction := range prep.Corrections {
		slog.Warn(fmt.Sprintf("Corrected configuration at %s for component %s: %s", correction.Path, spec.PluginID, correction.Reason), "plugin_id", spec.PluginID, "path", correction.Path, "reason", correction.Reason)
	}
	spec.Log.SetSession(prep.SessionID)
	if snapshotRoutes && !bytes.Equal(prep.Register.GetConfigSchemaHash(), boot.GetConfigSchemaHash()) {
		return fail(&validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "registered config schema hash differs from installed package"})
	}
	if spec.NewCandidate && snapshotRoutes {
		snapshot := component.RouteSnapshot{PluginID: spec.PluginID, GenerationID: spec.GenerationID, Routes: prep.Register.GetRoutes(),
			RouteHash: prep.RouteHash, BuildDigest: spec.BuildDigest}
		if err := store.SaveRouteSnapshot(ctx, snapshot); err != nil {
			return fail(fmt.Errorf("save candidate route snapshot: %w", err))
		}
	}
	p.Registration = prep
	return p, nil
}

// startupBootstrap 克隆启动载荷并解析本次输入配置，保留旧快照与秘密路径供准备结果校验。
func startupBootstrap(ctx context.Context, store *component.Store, spec Spec) (boot *pb.Bootstrap, secrets *secret.Store, previousConfig []byte, keptSecretPaths []string, err error) {
	secrets = spec.Secrets
	if secrets == nil {
		secrets = secret.New(store)
	}
	previousID := spec.ExpectedOld
	if !spec.NewCandidate {
		previousID = spec.GenerationID
	}
	keptSecretPaths = append([]string(nil), spec.KeptSecretPaths...)
	if previousID != "" {
		snapshot, err := store.EffectiveGenerationConfig(ctx, previousID)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		previousConfig = []byte(snapshot)
		paths, err := store.EffectiveGenerationSecretPaths(ctx, previousID)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		keptSecretPaths = append(keptSecretPaths, paths...)
	}
	boot = proto.Clone(spec.Bootstrap).(*pb.Bootstrap)
	currentConfig, err := store.CurrentConfig(ctx, spec.PluginID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	boot.ConfigRevision = currentConfig.Revision
	if spec.NewCandidate || spec.Development {
		boot.ConfigRevision++
	}
	boot.DefaultLocale = spec.DefaultLocale
	if boot.DefaultLocale == "" {
		boot.DefaultLocale = defaultLocale
	}
	input := []byte(boot.GetCandidateConfigJson())
	if !spec.NewCandidate && !spec.Development {
		input = previousConfig
	}
	plaintext := input
	if !spec.Development {
		var err error
		plaintext, err = secrets.Resolve(ctx, spec.PluginID, input)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	boot.CandidateConfigJson = string(plaintext)

	return boot, secrets, previousConfig, keptSecretPaths, nil
}

// startupProcessEnvironment 从绝对插件目录准备数据库路径、进程凭据和基础环境。
func startupProcessEnvironment(spec Spec, boot *pb.Bootstrap) (pluginDir, sessionSecret string, env map[string]string, err error) {
	pluginDir, err = filepath.Abs(spec.PluginDir)
	if err != nil {
		return "", "", nil, err
	}
	if database := boot.GetDatabaseDescriptor(); database.GetBackend() == pb.DatabaseBackend_DATABASE_BACKEND_SQLITE && database.GetSqlitePath() == "" {
		database.SqlitePath = candidate.DatabasePath(pluginDir, spec.GenerationID)
		if spec.NewCandidate {
			if err := os.MkdirAll(filepath.Dir(database.SqlitePath), generationDirectoryMode); err != nil {
				return "", "", nil, err
			}
		}
	}
	sessionSecret, err = process.NewSecret()
	if err != nil {
		return "", "", nil, err
	}
	env = map[string]string{
		wire.EnvPluginID: spec.PluginID, wire.EnvSecret: sessionSecret,
		wire.EnvBuildDigest: hex.EncodeToString(spec.BuildDigest),
		wire.EnvRuntimeLock: filepath.Join(pluginDir, wire.RuntimeLockFile),
		wire.EnvTransport:   wire.TransportTCP,
	}
	for k, v := range spec.ExtraEnv {
		env[k] = v
	}
	if spec.MemorySoftLimit > 0 {
		env[memoryLimitEnv] = strconv.FormatInt(spec.MemorySoftLimit, 10)
	}

	return pluginDir, sessionSecret, env, nil
}

// startupExpectation 绑定握手身份与配置快照规则，候选写入新代次，正式组件重启只核对旧快照。
func startupExpectation(ctx context.Context, store *component.Store, spec Spec, schema *configschema.Schema, secrets *secret.Store, sessionSecret string, previous []byte, keptPaths []string) (host.Expect, error) {
	secretBytes, _ := hex.DecodeString(sessionSecret)
	exp := host.Expect{Role: spec.Role, AdapterID: spec.AdapterID, PluginID: spec.PluginID, Secret: secretBytes, BuildDigest: spec.BuildDigest,
		Offer: validate.Offer{Major: validate.ProtocolMajor, Minor: validate.ProtocolMinor}, ConfigSchema: schema}
	if schema != nil {
		exp.SecretPaths = schema.SecretPaths()
	}
	correctedPaths, err := correctedSecretPaths(spec.ConfigSchema, keptPaths)
	if err != nil {
		return host.Expect{}, fmt.Errorf("map config secret paths: %w", err)
	}
	// 校正记录可能指向原结构或新结构，两组秘密路径都参与原值脱敏。
	for _, paths := range [][]string{keptPaths, correctedPaths} {
		for _, path := range paths {
			exp.SecretPaths = append(exp.SecretPaths, strings.Split(path, "."))
		}
	}
	exp.Snapshot = func(candidate []byte, corrections []configschema.Correction) ([]byte, error) {
		if spec.Development {
			var paths []string
			if schema != nil {
				for _, path := range schema.SecretPaths() {
					paths = append(paths, strings.Join(path, "."))
				}
			}
			if err := store.SetDevGenerationConfig(ctx, spec.GenerationID, string(candidate), paths, corrections); err != nil {
				return nil, err
			}
			return candidate, nil
		}
		snapshot, paths, err := secrets.Extract(ctx, spec.PluginID, spec.ConfigSchema, candidate, previous, correctedPaths)
		if err != nil {
			return nil, err
		}
		if spec.NewCandidate {
			if err := store.SetGenerationConfig(ctx, spec.GenerationID, string(snapshot), paths, corrections); err != nil {
				return nil, err
			}
		} else if !bytes.Equal(snapshot, previous) {
			return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "config snapshot changed during restart"}
		}
		return snapshot, nil
	}

	return exp, nil
}

// startupCatalogs 在读取候选资源前编译包内文案和配置 Schema。缺少 Schema 时返回 nil Schema。
func startupCatalogs(spec Spec) (*i18n.Catalog, *configschema.Schema, error) {
	messages, problems := i18n.Parse(spec.I18n)
	if len(problems) != 0 {
		details := make([]string, 0, len(problems))
		for _, problem := range problems {
			details = append(details, fmt.Sprintf("%s:%s: %s", problem.File, problem.Key, problem.Message))
		}
		return nil, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "invalid message catalog: " + strings.Join(details, "; ")}
	}
	var schema *configschema.Schema
	if len(spec.ConfigSchema) != 0 {
		var problems []configschema.Problem
		schema, problems = configschema.Parse(spec.ConfigSchema)
		if len(problems) != 0 {
			return nil, nil, fmt.Errorf("config schema: %v", problems)
		}
	}
	return messages, schema, nil
}

// connect 在握手期限内建立与插件的连接：TCP 等待插件拨入（进程提前退出则放弃），stdio 直接使用管道。
func connect(ln net.Listener, proc *process.Process, spec Spec) (*wire.Conn, error) {
	// 1. stdio 直接使用子进程的双向管道，无需等待拨号。
	if spec.Stdio {
		return wire.NewConn(proc.Stdout, proc.Stdin, closers{proc.Stdin, proc.Stdout}), nil
	}

	// 2. TCP 在握手期限内等待连接；进程先退出时关闭监听并关闭同时拨入的连接。
	// accepted 记录一次 Accept 的结果。
	type accepted struct {
		c   net.Conn // 插件拨入的连接
		err error    // Accept 的错误（含握手期限到期）
	}
	ch := make(chan accepted, 1)
	if tl, ok := ln.(*net.TCPListener); ok {
		_ = tl.SetDeadline(time.Now().Add(spec.Limits.Handshake))
	}
	go func() { c, err := ln.Accept(); ch <- accepted{c, err} }()

	select {
	case a := <-ch:
		if a.err != nil {
			return nil, fmt.Errorf("wait for plugin connection (handshake deadline %v): %w", spec.Limits.Handshake, a.err)
		}
		if tl, ok := ln.(*net.TCPListener); ok {
			_ = tl.SetDeadline(time.Time{})
		}
		return wire.NewStreamConn(a.c), nil
	case <-proc.Exited():
		closeListener(ln)
		if a := <-ch; a.c != nil {
			_ = a.c.Close()
		}
		return nil, fmt.Errorf("plugin process exited before connecting: %v", proc.ExitState())
	}
}

// closers 把多个 Closer 合成一个，用于 stdio 传输同时关闭两条管道。
type closers []io.Closer

// Close 依次关闭全部成员并合并错误。
func (cs closers) Close() error {
	var errs []error
	for _, c := range cs {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}

// closeListener 关闭 Listener；ln 为 nil 时什么也不做。
func closeListener(ln net.Listener) {
	if ln != nil {
		_ = ln.Close()
	}
}

// Stop 停用插件，确认进程树清空后关闭 Listener、释放进程资源。
// 与 Launch 共用逐插件管理锁：停止完成前，同一插件的下一次启动不会开始。
// 进程已先行退出并由 WaitExit 清理时，只返回该次清理的错误。
func (r *Running) Stop(t0 time.Time, reason pb.StopReason) host.StopResult {
	unlock := r.store.LockPlugin(r.pluginID)
	defer unlock()
	return r.stop(t0, reason, nil)
}

// StopIdle 因空闲停止插件，停止前再核对一次调用方的判断是否仍然成立。
// 先在逐插件锁内核对：插件仍启用且正在运行，当前代次没有变化。
// 再在 Waker.mu 内核对：Session 已就绪、没有活动引用，最后一次活动仍结束于 lastActivityAt。
// 新活动登记引用时也要取得 Waker.mu，所以核对通过后不会有新活动进入这个 Session。
// 任何一项不成立都返回 Cancelled，原 Session 继续工作；读取状态失败时通过 Err 返回，同样不停止。
func (r *Running) StopIdle(t0 time.Time, lastActivityAt time.Time) host.StopResult {
	unlock := r.store.LockPlugin(r.pluginID)
	defer unlock()
	ctx := context.Background()
	enabled, err := r.store.Enabled(ctx, r.pluginID)
	if err != nil {
		return host.StopResult{Err: err}
	}
	generation, err := r.store.Active(ctx, r.pluginID)
	if err != nil {
		return host.StopResult{Err: err}
	}
	status, err := r.store.RuntimeStatus(ctx, r.pluginID)
	if err != nil {
		return host.StopResult{Err: err}
	}
	if !enabled || generation != r.Instance.GenerationID || status.State != component.RuntimeActive {
		return host.StopResult{Cancelled: true}
	}
	return r.stop(t0, pb.StopReason_STOP_REASON_IDLE, &lastActivityAt)
}

// stop 接纳显式停止，复用同一进程树已经取得的退出证据和资源结果。
func (r *Running) stop(t0 time.Time, reason pb.StopReason, lastActivityAt *time.Time) host.StopResult {
	if r.released || r.treeExited {
		res := r.stopResult
		res.Cancelled, res.Exited, res.CleanupErr = lastActivityAt != nil, r.treeExited, r.cleanupErr
		res.StateErr = r.exit.StateErr
		res.Err = errors.Join(res.CleanupErr, res.StateErr)
		return res
	}
	if r.waker != nil && !r.waker.stopping(r, reason == pb.StopReason_STOP_REASON_IDLE, lastActivityAt) {
		if lastActivityAt != nil {
			return host.StopResult{Cancelled: true}
		}
		return host.StopResult{Err: wakeError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin still has active work")}
	}
	r.stopping = true
	r.degraded = r.degraded || r.Instance.State() == host.StateDegraded
	r.schedulerSuspended = r.scheduler != nil && reason == pb.StopReason_STOP_REASON_IDLE
	if r.schedulerSuspended {
		r.scheduler.Suspend(r.pluginID)
	}

	// 1. 停止已被接纳，冻结业务入口；期限沿用 Session 停止预算。
	ctx := context.Background()
	var runtimeErr error
	res := r.Instance.Stop(t0, reason, r.Process, r.timing, host.StopHooks{
		Frozen: func(deadline time.Time) {
			if !r.degraded {
				runtimeErr = r.runtime.writeIfCurrent(ctx, component.RuntimeQuiescing, reason.String())
			}
			if r.scheduler != nil && !r.schedulerSuspended {
				r.scheduler.Drain(r.pluginID)
			}
			if r.http != nil {
				r.http.Drain(r.pluginID, deadline)
			}
		},
		Stopping: func() {
			r.detach(r.onDetach)
		},
	})

	// 2. 先确认退出并归还进程资源，再发布可唤醒的持久状态。
	r.treeExited, r.cleanupErr = res.Exited, res.CleanupErr
	r.release(t0.Add(r.timing.Total))
	res.CleanupErr = r.cleanupErr
	if failure := errors.Join(res.CleanupErr, runtimeErr); failure != nil {
		runtimeErr = errors.Join(runtimeErr, r.runtime.writeIfCurrent(ctx, component.RuntimeFailed, failure.Error()))
	} else if !r.degraded {
		next := component.RuntimeStopped
		if reason == pb.StopReason_STOP_REASON_IDLE {
			next = component.RuntimeSuspended
		}
		if err := r.runtime.writeIfCurrent(ctx, next, reason.String()); err != nil {
			runtimeErr = errors.Join(err, r.runtime.writeIfCurrent(ctx, component.RuntimeFailed, err.Error()))
		}
	}
	res.StateErr, res.Err = runtimeErr, errors.Join(res.CleanupErr, runtimeErr)
	if res.Err != nil && r.schedulerSuspended {
		r.schedulerSuspended = false
		r.scheduler.Detach(r.pluginID)
	}
	r.publishRelease(res.Err)
	r.stopResult = res
	r.exit = ExitResult{State: fmt.Sprint(r.Process.ExitState()), CleanupErr: res.CleanupErr, StateErr: res.StateErr}
	return res
}

// ExitResult 区分进程退出状态、资源归还错误和持久状态错误。
type ExitResult struct {
	Abnormal   bool
	State      string
	RunErr     error
	CleanupErr error
	StateErr   error
}

// WaitExit 等待退出触发信号并清理，返回进程状态和清理或落盘错误。
func (r *Running) WaitExit() (abnormal bool, exitState string, err error) {
	select {
	case <-r.Instance.Session.Done():
	case <-r.Process.Exited():
	}
	result := r.ObserveExit(r.onDetach)
	return result.Abnormal, result.State, errors.Join(result.CleanupErr, result.StateErr)
}

// ObserveExit 撤销断开的 Session，确认领头进程和整棵进程树退出后归还资源。
// onDetach 可由调用方在运行队列内先执行；此时传 nil。
func (r *Running) ObserveExit(onDetach func()) ExitResult {
	total := time.Now().Add(r.timing.Total)
	unlock := r.store.LockPlugin(r.pluginID)
	defer unlock()
	if r.released {
		return r.exit
	}
	r.degraded = r.degraded || r.Instance.State() == host.StateDegraded

	// 1. 使当前 Session 立即失效，进程树退出且句柄归还前保留运行槽。
	_ = r.Instance.Session.Close()
	r.Instance.ObserveExit(false)
	if r.waker != nil {
		r.waker.stopping(r, false, nil)
	}
	r.detach(onDetach)

	// 2. 取得真实退出状态后才能释放句柄，已取得的退出证据无需重复查询进程组。
	if !r.treeExited {
		empty, err := r.Process.WaitTree(total)
		if err == nil && !empty {
			err = r.Process.KillTree()
		}
		r.cleanupErr = err
		if err == nil {
			<-r.Process.Exited()
			r.treeExited = true
			r.Instance.ObserveExit(true)
		}
	}
	r.release(total)
	st := r.Process.ExitState()
	result := ExitResult{State: fmt.Sprint(st), CleanupErr: r.cleanupErr}
	if runErr := r.Process.ExitError(); !r.stopping && runErr != nil {
		result.Abnormal = true
		result.RunErr = fmt.Errorf("component %s exited: %w", r.pluginID, runErr)
	}
	if !r.degraded {
		next, reason := component.RuntimeStopped, result.State
		if failure := errors.Join(result.RunErr, result.CleanupErr); failure != nil {
			next, reason = component.RuntimeFailed, failure.Error()
		}
		result.StateErr = r.runtime.writeIfCurrent(context.Background(), next, reason)
	}
	r.publishRelease(errors.Join(result.CleanupErr, result.StateErr))
	r.exit = result
	return result
}

// publishRelease 发布本次清理门禁和唤醒失败；调用方持有逐插件锁。
func (r *Running) publishRelease(err error) {
	if r.released {
		r.runtime.release()
		if r.waker != nil {
			r.waker.released(r)
		}
	}
	if r.waker != nil && err != nil {
		r.waker.failed(r.pluginID, err)
	}
}

// detach 撤销本实例的注册；Stop 与 ObserveExit 在逐插件锁内调用，只有第一次生效。
func (r *Running) detach(onDetach func()) {
	if r.detached {
		return
	}
	r.detached = true
	closeListener(r.listener)
	if onDetach != nil {
		onDetach()
	}
	if r.http != nil {
		r.http.Unbind(r.pluginID, r.Instance.GenerationID, r.Instance.HTTPProxyToken)
	}
	if r.scheduler != nil && !r.schedulerSuspended {
		r.scheduler.Detach(r.pluginID)
	}
}

// drainLogs 等待进程的日志管道读完，插件最后的输出才不会因 Core 随后退出而丢失。
func drainLogs(proc *process.Process, deadline time.Time) {
	if !proc.WaitLogsUntil(deadline) {
		slog.Warn(fmt.Sprintf("Stopped reading output from component %s because its drain deadline elapsed", proc.PluginID), "plugin_id", proc.PluginID)
	}
}

// release 依据已确认的退出证据归还资源；调用方持有逐插件锁。
func (r *Running) release(deadline time.Time) {
	if !r.treeExited || r.released {
		return
	}
	drainLogs(r.Process, deadline)
	closeListener(r.listener)
	if r.releaseErr != nil {
		return
	}
	r.releaseErr = r.Process.Release()
	r.cleanupErr = r.releaseErr
	if r.cleanupErr != nil {
		return
	}
	r.released = true
	if r.scheduler != nil {
		r.scheduler.Released(r.pluginID)
	}
}
