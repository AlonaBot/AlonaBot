// Package manage 提供 Core 与组件生命周期、配置、权限、工具、会话、日志与诊断包的管理服务。
//
// [Service] 共用 Core 的状态库、设置文件与策略；[Service.Handler] 经管理认证保护，
// [Service.WebUI] 提供登录前可读取的静态页面。配置读取隐藏秘密，实例配置写回共享设置文件。
// [CoreLifecycle] 将进程级动作交给宿主；自更新任务随 [Service.Wait] 排空后归还文件与状态访问权。
// 管理 API 的调用方式见 docs/reference/management/api.md。
package manage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/scheduler"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// Components 提供管理服务所需的运行视图，并串行执行组件和实例操作。
type Components interface {
	Candidates
	Do(ctx context.Context, apply func(context.Context) error) error
	State(id string) string
	DevelopmentConfig(id string) (json.RawMessage, map[string][]byte, error)
	CodeConfig(id string) json.RawMessage
	InstanceSchema(ctx context.Context, id string) (*configschema.Schema, error)
	InstanceSchemaForInstall(in component.Install) (*configschema.Schema, error)
	InstanceStatus(ctx context.Context, id, instance string) (state, safeError string, err error)
	RecordInstanceFailure(ctx context.Context, id, instance, message string) error
	StartInstance(ctx context.Context, id, instance string, configuration json.RawMessage) error
	StopInstance(ctx context.Context, id, instance string) error
	ForgetInstance(ctx context.Context, id, instance string) error
	ForgetInstanceFailure(ctx context.Context, id, instance string) error
	Enable(ctx context.Context, id string) error
	RestartManaged(ctx context.Context, id string) error
	Suspend(ctx context.Context, id string) (warnings []string, err error)
	EnsureActive(ctx context.Context, id string, payloadBytes int64) (release func(), err error)
	StopManaged(ctx context.Context, id string, reason pb.StopReason) error
	NotifyProfileOverrides(ctx context.Context, id string) error
	NotifyLogLevel(ctx context.Context, id string, level pb.LogLevel) error
}

// Options 绑定同一个 Core 的持久状态与运行登记。
type Options struct {
	AdminGrants        *adminauth.PageGrants // 与 HTTP 代理共用，校验请求期管理页凭证。
	DebugCall          router.ServiceFunc    // 管理认证后的调用复用 Core 固定服务。
	DebugRelease       func(router.Caller)   // 调用结束时回收消息关联与媒体授权。
	Logs               *logging.Output       // 与 Core 共用的输出、缓冲与级别表。
	Trace              *tracing.Store        // 文件日志启用且追踪库可用时提供查询。
	TraceEnabled       bool                  // 本次启动的文件日志设置。
	Stopping           <-chan struct{}       // Core 开始停机时关闭，在 HTTP Shutdown 等待之前结束日志流。
	Store              *state.Store
	SleepPolicy        func(ctx context.Context, in component.Install) (SleepPolicy, error) // 只读查询；使用休眠策略端点时由 Core 注入。
	Settings           *settings.File
	Policy             *policy.Policy
	Router             *router.Router
	CancelAgentProfile func(pluginID, profileID string) // 配置文件停用 Agent 时结束在途请求与延续。
	Options            *options.Service
	Tools              *tool.Catalog
	Adapters           *adapter.Registry
	Packages           string // 不可变程序包目录，其父目录是 Core data_dir。
	BundledPackages    string // 可执行文件同目录 packages/ 的绝对路径；空串表示没有内置候选。
	Limits             packages.Limits
	ReleaseBaseURL     string                              // 缺省 https://api.github.com，测试可指向回环服务。
	HTTPClient         *http.Client                        // nil 使用 http.DefaultClient。
	BuildEnvironment   map[string]string                   // 本次 Core 的出站代理环境。
	Tuning             *tune.Values                        // nil 使用默认的下载与构建调优值。
	Development        map[string]*manifest.Manifest       // 由库模式登记的只读工程身份。
	RestartDevelopment func(context.Context, string) error // 配置落盘后沿 Core 运行循环重启。
	Components         Components

	DevelopmentPages func(string) (*manifest.Manifest, fs.FS, map[string][]byte, string) // 同次发布的开发清单、资源根、翻译和代次。
	DevelopmentWebUI fs.FS                                                               // 本次运行的静态根目录；nil 时选择已启用的安装包。
	CoreInfo         func() (version, listen string, startedAt time.Time)                // 总览在请求时读取同一个 Core 的构建版本、监听地址与启动时刻。
	CoreLifecycle    CoreLifecycle                                                       // 可选；Core 进程级重启、停机与自更新控制入口。
	Telemetry        *telemetry.Sampler                                                  // 可选；Core 进程与组件资源遥测采样器。

	Scheduler *scheduler.Scheduler

	DebugMedia func(context.Context, router.Caller, adapter.Instance, *pb.AdapterMediaReadRequest) wire.Response // 只读取本实例已登记的入站对象。
}

// Service 用独立的逐包锁串行管理动作，supervisor 继续持有状态库的进程锁。
type Service struct {
	pageSessions        sync.Map   // 沙箱资源地址对应的管理会话，随会话失效。
	profileReplacements sync.Map   // 插件到持有凭证、基础配置候选与原草稿；各条目由插件包锁保护。
	bundledManifests    sync.Map   // bundledArchive → *manifest.Manifest，已通过预检的随附归档。
	logs                sync.Mutex // 串行提交日志设置和通知。
	opt                 Options
	admins              sync.Mutex
	instances           sync.Mutex // 实例名跨包唯一，串行化配置创建与删除。
	packages            sync.Map   // 包 ID → *sync.Mutex；锁实例在服务生命周期内保持稳定。
	catalog             sync.Mutex // 安装、同类替换、卸载与依赖图写入共用一个顺序。
	builds              sync.Mutex // 串行化源码构建，以及工具链和构建缓存的下载与删除。
	tasks               sync.Map   // 任务 ID → *task。
	running             sync.WaitGroup
	lifecycle           coreLifecycleState // 进程级重启、停机与自更新的非阻塞互斥与状态追踪。
	githubRateMu        sync.Mutex
	githubRateLimits    map[githubQuota]*githubRateLimited
	githubReleaseMu     sync.Mutex
	githubReleaseCache  map[githubReleaseQuery]*githubReleaseCall
}

// New 创建复用 Core 装配资源的管理服务。
func New(opt Options) *Service {
	if opt.ReleaseBaseURL == "" {
		opt.ReleaseBaseURL = "https://api.github.com"
	}
	if opt.HTTPClient == nil {
		opt.HTTPClient = http.DefaultClient
	}
	if opt.Tuning == nil {
		defaults := tune.Defaults()
		opt.Tuning = &defaults
	}
	opt.HTTPClient = githubClient(opt.HTTPClient)
	return &Service{
		opt:                opt,
		githubRateLimits:   make(map[githubQuota]*githubRateLimited),
		githubReleaseCache: make(map[githubReleaseQuery]*githubReleaseCall),
	}
}

// lock 获取指定组件的管理锁，并返回释放函数。
func (s *Service) lock(id string) func() {
	mutex := s.packageLock(id)
	mutex.Lock()
	return mutex.Unlock
}

// packageLock 返回按组件 ID 共享的管理互斥锁，首次访问时登记。
func (s *Service) packageLock(id string) *sync.Mutex {
	value, _ := s.packages.LoadOrStore(id, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// directory 根据安装身份计算不可变程序包的目录路径。
func (s *Service) directory(in component.Install) string {
	return filepath.Join(s.opt.Packages, in.PluginID, packages.DirectoryName(in.Version, in.BuildDigest))
}

// manifest 读取开发声明或已安装程序包的 manifest。
func (s *Service) manifest(ctx context.Context, id string) (*manifest.Manifest, error) {
	if m, ok := s.opt.Development[id]; ok {
		return m, nil
	}
	in, err := s.opt.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return nil, failure(err)
	}
	raw, err := os.ReadFile(filepath.Join(s.directory(in), "plugin.yaml"))
	if err != nil {
		return nil, failure(err)
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		return nil, failure(err)
	}
	return parsed.Manifest, nil
}

// Package 返回组件的公开管理状态，省略实例配置与凭证。
type Package struct {
	Target                                              *InstallTarget `json:",omitempty"`
	Incompatible                                        []string       `json:",omitempty"`
	ID, AdapterID, Version, Source, PublisherKeyID, Pin string
	Role                                                manifest.Role
	Enabled, Uninstalled, Signed                        bool
	Active, State                                       string
	Name, Description, Author                           string   `json:",omitempty"` // 取自包内 plugin.yaml；读不到时省略。
	AvailableUpdate                                     string   `json:"available_update,omitempty"`
	RuntimeState                                        string   `json:",omitempty"` // 仅插件和 Agent 持久化实际运行状态。
	Warnings                                            []string `json:",omitempty"` // 仅安装结果携带清单警告。
	Affected                                            []string `json:",omitempty"` // 安装时确认的来源信任与同类替换对象。
	Pages                                               []page   `json:"pages"`
}

// List 按安装顺序列出组件及其当前运行状态。
func (s *Service) List(ctx context.Context) ([]Package, error) {
	return s.list(ctx, pageRequest{})
}

// list 在包锁内按请求语言读取同次发布的页面。
func (s *Service) list(ctx context.Context, request pageRequest) ([]Package, error) {
	installs, err := s.opt.Store.Component.Installs(ctx)
	if err != nil {
		return nil, failure(err)
	}
	result := make([]Package, 0, len(installs))
	for _, install := range installs {
		unlock := s.lock(install.PluginID)
		item, err := s.describe(ctx, install.PluginID, request)
		if err == nil {
			_, version, candidateErr := s.bundledUpdate(ctx, install.PluginID)
			if candidateErr != nil {
				slog.Error(fmt.Sprintf("Rejected the bundled update for component %s: %v", install.PluginID, candidateErr), "plugin_id", install.PluginID, "error", candidateErr)
			} else {
				item.AvailableUpdate = version
			}
		}
		unlock()
		if err != nil {
			return nil, failure(err)
		}
		result = append(result, item)
	}
	return result, nil
}

// describe 将安装、启用和运行状态合并为公开组件记录。
func (s *Service) describe(ctx context.Context, id string, request pageRequest) (Package, error) {
	// 1. 读取安装记录、启用状态和 Active 代次，取得推导公开状态所需的持久信息。
	in, err := s.opt.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return Package{}, err
	}
	enabled, err := s.opt.Store.Component.Enabled(ctx, id)
	if err != nil {
		return Package{}, err
	}
	active, err := s.opt.Store.Component.Active(ctx, id)
	if err != nil {
		return Package{}, err
	}

	// 2. 结合运行状态和静态 WebUI 规则确定当前状态，插件或 Agent 的显式挂起优先展示。
	current := "Stopped"
	if active == "" && !in.Uninstalled {
		current = "Installed"
	}
	if enabled && !in.Uninstalled && in.Role == component.RoleWebUI && in.Entrypoint == "" {
		current = "Activated"
	} else if running := s.opt.Components.State(id); running != "" {
		current = running
	} else if enabled && active != "" && !in.Uninstalled {
		current = "Degraded"
	}

	var runtimeState component.RuntimeState
	if in.Role == component.RolePlugin || in.Role == component.RoleAgent {
		status, err := s.opt.Store.Component.RuntimeStatus(ctx, id)
		if err != nil {
			return Package{}, err
		}
		runtimeState = status.State
		if runtimeState == component.RuntimeSuspended {
			current = "Suspended"
		}
	}

	// 3. 返回组件记录；安装包声明可读时补充展示信息和静态 WebUI 的兼容状态。
	item := Package{ID: id, Role: in.Role, AdapterID: in.AdapterID, Version: in.Version,
		Source: in.Source, PublisherKeyID: in.PublisherKeyID, Pin: in.Pin, Enabled: enabled,
		Uninstalled: in.Uninstalled, Signed: in.PublisherKeyID != "", Active: active, State: current, RuntimeState: string(runtimeState), Pages: []page{}}

	// 展示信息只是附加字段：已卸载或目录缺失时照常返回状态。
	m, _, translations, revision, err := s.pageSource(ctx, in)
	if err == nil {
		if enabled && !in.Uninstalled && m.Pages != nil && revision != "" {
			item.Pages = s.pages(in, m.Pages, translations, revision, request)
		}

		item.Name, item.Description, item.Author = m.Name, m.Description, m.Author
		if enabled && !in.Uninstalled && in.Role == component.RoleWebUI && in.Entrypoint == "" && packages.CheckWebUIVersion(m) != nil {
			item.State = "Degraded"
		}
	}
	return item, nil
}

// failure 将底层管理错误映射为公开错误，已类型化的错误仍原样传递。
func failure(err error) error {
	if err == nil {
		return nil
	}
	var confirm *ErrNeedsConfirm
	if errors.As(err, &confirm) {
		return err
	}
	var typed *validate.Error
	if errors.As(err, &typed) {
		return err
	}
	code, message := pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()
	var coded interface{ Code() pb.ErrorCode }
	if errors.As(err, &coded) {
		code = coded.Code()
		// 组件调用错误的文本以错误码开头，validate.Error 会再写一次。
		message = strings.TrimPrefix(message, code.String()+": ")
	} else if errors.Is(err, database.ErrNotFound) {
		code = pb.ErrorCode_ERROR_CODE_NOT_FOUND
	} else if errors.Is(err, context.Canceled) || database.Interrupted(err) {
		code = pb.ErrorCode_ERROR_CODE_CANCELLED
	}
	return &validate.Error{Code: code, Message: message}
}

// finish 将返回的错误指针更新为对外的管理错误，保留成功的 nil。
func finish(err *error) { *err = failure(*err) }

// invalid 构造请求参数无效的管理错误。
func invalid(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: message}
}

// precondition 构造操作前置条件未满足的管理错误。
func precondition(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: message}
}

// denied 构造权限不足的管理错误。
func denied(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, Message: message}
}
