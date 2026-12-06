// Package journal 编排候选的准备、原子提交、激活与失败恢复。
//
// Prepare 先完成静态检查，再持久化 started，停止旧写入者后依次登记数据库、
// 代次与 PREPARED Session。PreparedCandidate 持有候选，调用方须继续提交或调用 Abort。
// Abort 确认两棵进程树退出后才清理引用，按原运行状态决定是否恢复旧版；失败保留 Journal。
// Commit 在事务外复核持久资源，事务内切换 Active 与 COMMITTED，再激活同一 Session；
// 返回的 Running 由调用方装配或保留 Degraded 诊断，提交后失败保持新代次权威。
// 运行所有者串行执行组件操作，config 和 supervisor 各自取得 Store 的插件锁。
package journal

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
)

// OperationType 指定候选的配置与数据库来源。
type OperationType string

const (
	// OperationFirstInstall 准备首个代次。
	OperationFirstInstall OperationType = "first_install"
	// OperationReload 以 Pending 或编辑快照准备新代次。
	OperationReload OperationType = "reload"
	// OperationUpdate 使用预检通过的新包准备候选。
	OperationUpdate OperationType = "update"
	// OperationRollback 从保留代次准备候选。
	OperationRollback OperationType = "rollback"
)

const (
	phaseStarted        = "started"
	phaseStoppedOld     = "stopped_old"
	phaseCandidateReady = "candidate_ready"
	phasePrepared       = "prepared"
	phaseFailed         = "failed"
	phaseCleaned        = "cleaned"
	phaseCommitted      = "committed"
	emptyConfig         = "{}"
	packageDigestPrefix = 12 // 与程序包目录摘要前缀一致。
)

// Operation 绑定单次候选输入，BuildSpec 接收 Journal 选定的安装记录、包路径及 Bootstrap。
type Operation struct {
	Type                    OperationType
	PluginID                string
	Staged                  *packages.Staged // 仅更新提供暂存包。
	RollbackGeneration      string           // 仅回退提供保留代次。
	ManualMigrationApproved bool             // 只传给本次候选 Session。
	SnapshotInput           []byte           // 重载实际导入的编辑快照，应用已有 Pending 时为 nil。
	BuildSpec               func(context.Context, state.Install, string, *pb.Bootstrap) (supervisor.Spec, error)
}

// Options 绑定同一 Core 的状态、配置和运行循环入口。
// Stop/Resume 直接在操作所有者内执行，回调不再排入 Core 的操作队列。
type Options struct {
	Store    *state.Store
	Secrets  *secret.Store
	Config   *config.Service
	Settings *settings.File
	DataDir  string
	State    func(id string) string
	Stop     func(ctx context.Context, id string, reason pb.StopReason) error
	Resume   func(ctx context.Context, id string) error
	Blocked  func(id string) bool // 仍由当前 Core 持有未交回的进程资源。
}

// Orchestrator 持有准备与恢复使用的依赖，运行所有者串行调用。
type Orchestrator struct {
	opt Options
}

// PreparedCandidate 交接同一候选代次和 PREPARED Session，内部保存清理与恢复所有权。
type PreparedCandidate struct {
	OpID, Generation string
	Database         *candidate.Prepared // Prepare 对 NONE 后端留空；恢复时由代次推导清理路径。
	Session          *supervisor.Prepared
	record           state.Journal
	pluginDir        string
	stopAttempted    bool
	oldStopped       bool
	resumed          bool
	generationOwned  bool
	cause            error  // Abort 重入保留首次失败。
	snapshotInput    []byte // 本次首装或重载实际应用的编辑快照，供提交后核对。
}

// KeepRunning 决定提交后是否保留候选 Session。更新按原启用意图启动新代次，即使旧 Session 已丢失。
func (r *PreparedCandidate) KeepRunning() bool {
	return r.record.Kind == string(OperationFirstInstall) || r.record.WasEnabled &&
		(r.record.Kind == string(OperationUpdate) || r.record.WasRunning || r.record.ExpectedOld == "")
}

// WasEnabled 报告开始操作时持久化的组件启用意图。
func (r *PreparedCandidate) WasEnabled() bool { return r.record.WasEnabled }

// New 返回绑定 opt 的候选编排器。
func New(opt Options) *Orchestrator { return &Orchestrator{opt: opt} }

// precondition 报告当前状态禁止执行候选操作。
func precondition(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: message}
}

// save 保存本操作取得的资源引用，成功后才更新内存阶段。
func (o *Orchestrator) save(ctx context.Context, r *PreparedCandidate, phase string) error {
	next := r.record
	next.Phase = phase
	if err := o.opt.Store.UpdateJournal(ctx, next); err != nil {
		return err
	}
	r.record = next
	return nil
}
