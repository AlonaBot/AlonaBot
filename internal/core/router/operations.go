package router

import (
	"maps"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

type operationDirectory struct {
	declared map[string]*pb.ToolOperationSpec
	observed map[string]pb.ToolEffect
}

// SetOperations 替换当前活跃 Session 的整份声明，调用方交出声明的所有权。
// 清除上一份或本次声明所列操作的确认记录，保留仅通过确认发现的操作和管理员保存的策略覆盖。
func (r *Router) SetOperations(caller Caller, declared map[string]*pb.ToolOperationSpec) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	directory := r.currentOperations(caller)
	if directory == nil {
		return false
	}

	for name := range directory.declared {
		delete(directory.observed, name)
	}
	for name := range declared {
		delete(directory.observed, name)
	}
	directory.declared = declared

	return true
}

// ObserveOperation 记录当前 Session 的操作并返回声明缺省值；同代次的已解绑 Session 仅读取提交快照。
// 调用身份与当前绑定及快照均不匹配时返回 UNSPECIFIED。
func (r *Router) ObserveOperation(caller Caller, name string, effect pb.ToolEffect) pb.ToolPolicy {
	r.mu.Lock()
	defer r.mu.Unlock()

	directory := r.currentOperations(caller)
	if directory != nil {
		if directory.observed == nil {
			directory.observed = make(map[string]pb.ToolEffect)
		}
		directory.observed[name] = effect
	} else {
		snapshot, ok := r.snapshots[caller.PluginID]
		if !ok || snapshot.generationID != caller.GenerationID {
			return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED
		}
		directory = snapshot.operations
	}

	if directory != nil {
		if spec := directory.declared[name]; spec != nil {
			return spec.GetDefaultPolicy()
		}
	}

	return pb.ToolPolicy_TOOL_POLICY_ALLOW
}

// currentOperations 在持有 Router.mu 时核对 Session 和已发布代次，返回可写目录。
func (r *Router) currentOperations(caller Caller) *operationDirectory {
	session := r.plugins[caller.PluginID]
	if session == nil || session.caller != caller {
		return nil
	}
	if snapshot, ok := r.snapshots[caller.PluginID]; ok && snapshot.generationID != caller.GenerationID {
		return nil
	}

	return session.operations
}

// Operations 返回当前代次的操作声明与确认记录；声明值只读，映射由调用方独立持有。
func (r *Router) Operations(pluginID string) (map[string]*pb.ToolOperationSpec, map[string]pb.ToolEffect) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var directory *operationDirectory
	if snapshot, ok := r.snapshots[pluginID]; ok {
		directory = snapshot.operations
	} else if session := r.plugins[pluginID]; session != nil {
		directory = session.operations
	}
	return directory.snapshot()
}

// snapshot 在 Router.mu 下复制操作目录的映射，声明值依旧只读。
func (d *operationDirectory) snapshot() (map[string]*pb.ToolOperationSpec, map[string]pb.ToolEffect) {
	if d == nil {
		return nil, nil
	}

	return maps.Clone(d.declared), maps.Clone(d.observed)
}
