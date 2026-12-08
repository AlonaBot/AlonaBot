// Package manage 提供 Core 与组件生命周期、配置、权限、工具、会话、日志与诊断包的管理服务。
//
// [Service] 共用 Core 的状态库、设置文件与策略；[Service.Handler] 经管理认证保护，
// [Service.WebUI] 提供登录前可读取的静态页面。配置读取隐藏秘密，实例配置写回共享设置文件。
// [CoreLifecycle] 将进程级动作交给宿主；自更新任务随 [Service.Wait] 排空后归还文件与状态访问权。
// 管理 API 的调用方式见 docs/agent/reference/management/api.md。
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
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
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

// Options 绑定同一个 Core 的持久状态与运行登记。
type Options struct {
	AdminGrants            *adminauth.PageGrants                                                         // 与 HTTP 代理共用，校验请求期管理页凭证。
	DebugEvent             func(context.Context, *pb.Event) (adminapi.EventResult, error)                // 管理认证后的标准事件注入及观察。
	DebugCall              router.ServiceFunc                                                            // 管理认证后的调用复用 Core 固定服务。
	DebugRelease           func(router.Caller)                                                           // 调用结束时回收消息关联与媒体授权。
	DebugMenu              func(context.Context, adapter.Instance, *pb.CommandMenuRequest) wire.Response // 复用实例菜单的串行执行入口。
	NotifyProfileOverrides func(ctx context.Context, pluginID string) error                              // 只通知当前在线 Session，完整替换有效集合。
	Logs                   *logging.Output                                                               // 与 Core 共用的输出、缓冲与级别表。
	Trace                  *tracing.Store                                                                // 文件日志启用且追踪库可用时提供查询。
	TraceEnabled           bool                                                                          // 本次启动的文件日志设置。
	Stopping               <-chan struct{}                                                               // Core 开始停机时关闭，在 HTTP Shutdown 等待之前结束日志流。
	NotifyLogLevel         func(ctx context.Context, id string, level pb.LogLevel) error                 // 仅通知当前 Activated Session。
	Store                  *state.Store
	SleepPolicy            func(ctx context.Context, in component.Install) (SleepPolicy, error) // 只读查询；使用休眠策略端点时由 Core 注入。
	Settings               *settings.File
	Policy                 *policy.Policy
	Router                 *router.Router
	Options                *options.Service
	Tools                  *tool.Catalog
	Adapters               *adapter.Registry
	State                  func(id string) string                                             // 必填；返回运行状态，未运行时返回空串。
	InstanceSchema         func(ctx context.Context, id string) (*configschema.Schema, error) // 读取包内的实例声明。
	Packages               string                                                             // 不可变程序包目录，其父目录是 Core data_dir。
	BundledPackages        string                                                             // 可执行文件同目录 packages/ 的绝对路径；空串表示没有内置候选。
	Limits                 packages.Limits
	ReleaseBaseURL         string                                                      // 缺省 https://api.github.com，测试可指向回环服务。
	HTTPClient             *http.Client                                                // nil 使用 http.DefaultClient。
	BuildEnvironment       map[string]string                                           // 本次 Core 的出站代理环境。
	Tuning                 *tune.Values                                                // nil 使用默认的下载与构建调优值。
	Development            map[string]*manifest.Manifest                               // 由库模式登记的只读工程身份。
	DevelopmentConfig      func(id string) (json.RawMessage, map[string][]byte, error) // 读取当前开发资源；返回值只读。
	CodeConfig             func(id string) json.RawMessage                             // 读取本次运行的有效代码配置。
	RestartDevelopment     func(context.Context, string) error                         // 配置落盘后沿 Core 运行循环重启。
	Start                  func(context.Context, string) error
	Stop                   func(context.Context, string, pb.StopReason) error
	Restart                func(context.Context, string) error // 在同一次运行操作内交接两次 Session。
	StartInstance          func(context.Context, string, string, json.RawMessage) error
	StopInstance           func(context.Context, string, string) error // 与组件恢复串行，并保留本次 Core 运行的停用选择。
	ForgetInstance         func(context.Context, string, string) error // 配置创建、删除成功后清除该实例的运行期选择。
	Descriptor             func(string) *pb.AdapterDescriptor          // 返回当前运行 Session 的 Adapter 声明。
	Candidates             Candidates

	DevelopmentWebUI fs.FS                                                // 本次运行的静态根目录；nil 时选择已启用的安装包。
	CoreInfo         func() (version, listen string, startedAt time.Time) // 总览在请求时读取同一个 Core 的构建版本、监听地址与启动时刻。
	CoreLifecycle    CoreLifecycle                                        // 可选；Core 进程级重启、停机与自更新控制入口。
	Telemetry        *telemetry.Sampler                                   // 可选；Core 进程与组件资源遥测采样器。

	Scheduler             *scheduler.Scheduler
	InstanceStatus        func(ctx context.Context, packageID, instanceID string) (state, safeError string, err error) // 远端实例的运行状态；直接装配 Registry 时可省略。
	RecordInstanceFailure func(ctx context.Context, packageID, instanceID, safeError string) error                     // 可选，留存启动前的配置失败。

	DebugMedia func(context.Context, router.Caller, adapter.Instance, *pb.AdapterMediaReadRequest) wire.Response // 只读取本实例已登记的入站对象。
}

// Service 用独立的逐包锁串行管理动作，supervisor 继续持有状态库的进程锁。
type Service struct {
	profileReplacements sync.Map   // 插件到持有凭证、基础配置候选与原草稿；各条目由插件包锁保护。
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
	if opt.Candidates == nil {
		opt.Candidates = unsupportedCandidates{}
	}
	return &Service{opt: opt}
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
	installs, err := s.opt.Store.Component.Installs(ctx)
	if err != nil {
		return nil, failure(err)
	}
	result := make([]Package, 0, len(installs))
	for _, install := range installs {
		unlock := s.lock(install.PluginID)
		item, err := s.describe(ctx, install.PluginID)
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
func (s *Service) describe(ctx context.Context, id string) (Package, error) {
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
	} else if running := s.opt.State(id); running != "" {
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
		Uninstalled: in.Uninstalled, Signed: in.PublisherKeyID != "", Active: active, State: current, RuntimeState: string(runtimeState), Pages: s.pages(id, nil)}

	// 展示信息只是附加字段：已卸载或目录缺失时照常返回状态。
	if m, err := s.manifest(ctx, id); err == nil {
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
	code := pb.ErrorCode_ERROR_CODE_INTERNAL
	var coded interface{ Code() pb.ErrorCode }
	if errors.As(err, &coded) {
		code = coded.Code()
	} else if errors.Is(err, database.ErrNotFound) {
		code = pb.ErrorCode_ERROR_CODE_NOT_FOUND
	} else if errors.Is(err, context.Canceled) || database.Interrupted(err) {
		code = pb.ErrorCode_ERROR_CODE_CANCELLED
	}
	return &validate.Error{Code: code, Message: err.Error()}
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
