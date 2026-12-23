package router

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

type routeSnapshot struct {
	generationID  string
	routes        []*pb.RouteDescriptor
	session       *pluginSession // 派发仍须重新取得当前 Caller。
	messages      *i18n.Catalog
	defaultLocale string
	committed     bool
	operations    *operationDirectory // 同代次的 Session 与休眠快照共用，由 Router.mu 保护。
}

// SetRouteSnapshot 发布已提交代次的路由定位数据，Session 绑定保持不变。
func (r *Router) SetRouteSnapshot(pluginID, generationID string, routes []*pb.RouteDescriptor) {
	defer r.scheduleCommandSync()
	snapshot := routeSnapshot{generationID: generationID, routes: cloneRoutes(routes), committed: true}
	r.mu.Lock()
	defer r.mu.Unlock()
	if previous := r.snapshots[pluginID]; previous.generationID == generationID {
		snapshot.operations = previous.operations
		snapshot.messages, snapshot.defaultLocale = previous.messages, previous.defaultLocale
	}

	if session := r.plugins[pluginID]; session != nil && session.caller.GenerationID == generationID {
		snapshot.session = session
		snapshot.operations = session.operations
		snapshot.messages, snapshot.defaultLocale = session.plugin.Messages(), session.plugin.DefaultLocale()
	}
	r.snapshots[pluginID] = snapshot
	r.rebuildCommands()
}

// SetSnapshotCatalog 发布休眠路由独立持有的只读文案目录与默认语言，并刷新命令索引。
func (r *Router) SetSnapshotCatalog(pluginID string, catalog *i18n.Catalog, defaultLocale string) {
	defer r.scheduleCommandSync()
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot := r.snapshots[pluginID]
	snapshot.messages, snapshot.defaultLocale = catalog, defaultLocale
	r.snapshots[pluginID] = snapshot
	r.rebuildCommands()
}

// HydrateOperations 把持久化声明发布到休眠快照，操作键与策略保持原值。
func (r *Router) HydrateOperations(pluginID string, specs []*pb.ToolOperationSpec) {
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot := r.snapshots[pluginID]
	declared := make(map[string]*pb.ToolOperationSpec, len(specs))
	for _, spec := range specs {
		declared[spec.GetName()] = proto.CloneOf(spec)
	}
	snapshot.operations = &operationDirectory{declared: declared}
	r.snapshots[pluginID] = snapshot
}

// RouteSnapshot 返回供定位的代次与路由副本，无论该插件是否有活 Session。
func (r *Router) RouteSnapshot(pluginID string) (generationID string, routes []*pb.RouteDescriptor, ok bool) {
	r.mu.Lock()
	snapshot, ok := r.snapshots[pluginID]
	r.mu.Unlock()
	return snapshot.generationID, cloneRoutes(snapshot.routes), ok
}

// RemoveRouteSnapshot 在停用或卸载时撤销路由定位；Detach 单独撤销会话。
func (r *Router) RemoveRouteSnapshot(pluginID string) {
	defer r.scheduleCommandSync()
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.snapshots, pluginID)
	if session := r.plugins[pluginID]; session != nil {
		session.operations = nil
	}

	r.rebuildCommands()
}

// RetainDevelopmentRoutes 在开发重启期间维持匹配，返回的清理函数在启动或失败后重建索引。
func (r *Router) RetainDevelopmentRoutes(id string) func() {
	r.mu.Lock()
	if session := r.plugins[id]; session != nil {
		p := session.plugin
		r.restarting[id] = routeSnapshot{generationID: session.caller.GenerationID, routes: cloneRoutes(p.Routes()), messages: p.Messages(), defaultLocale: p.DefaultLocale()}
	}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.restarting, id)
		r.rebuildCommands()
		r.mu.Unlock()
		r.scheduleCommandSync()
	}
}

// routeSourcesLocked 合并已提交定位数据与常驻组件；调用方持有 r.mu。
func (r *Router) routeSourcesLocked() map[string]routeSnapshot {
	sources := make(map[string]routeSnapshot, len(r.snapshots)+len(r.plugins))
	if r.ensureActive != nil {
		for id, snapshot := range r.restarting {
			sources[id] = snapshot
		}
		for id, snapshot := range r.snapshots {
			sources[id] = snapshot
		}
	}
	for id, session := range r.plugins {
		if _, ok := sources[id]; !ok && session.plugin.Activated() {
			sources[id] = routeSnapshot{generationID: session.caller.GenerationID, routes: session.plugin.Routes(), session: session, messages: session.plugin.Messages(), defaultLocale: session.plugin.DefaultLocale()}
		}
	}
	return sources
}

// available 判断候选是否已有活跃 Session，或能使用已提交代次唤醒组件。
func (r *Router) available(c candidate) bool {
	return r.ensureActive != nil && c.generationID != "" || c.pluginSession != nil && c.plugin.Activated()
}

// cloneRoutes 独立复制路由切片与其中的协议描述。
func cloneRoutes(routes []*pb.RouteDescriptor) []*pb.RouteDescriptor {
	cloned := slices.Clone(routes)
	for i, route := range cloned {
		cloned[i] = proto.CloneOf(route)
	}
	return cloned
}

// PluginRoutes 返回当前绑定的路由，离线时返回已提交的路由快照。
func (r *Router) PluginRoutes(pluginID string) []*pb.RouteDescriptor {
	r.mu.Lock()
	defer r.mu.Unlock()

	if session := r.plugins[pluginID]; session != nil {
		return cloneRoutes(session.plugin.Routes())
	}

	return cloneRoutes(r.snapshots[pluginID].routes)
}

// CallablePluginRoutes 优先返回在线绑定的路由及 Caller，离线时返回可唤醒的路由与已提交代次。
func (r *Router) CallablePluginRoutes(pluginID string) ([]*pb.RouteDescriptor, Caller, string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if session := r.plugins[pluginID]; session != nil && session.plugin.Activated() {
		return cloneRoutes(session.plugin.Routes()), session.caller, ""
	}
	if r.ensureActive != nil {
		snapshot := r.snapshots[pluginID]
		return cloneRoutes(snapshot.routes), Caller{}, snapshot.generationID
	}

	return nil, Caller{}, ""
}

// PluginDeclaration 包含同一代次的路由、操作声明与确认记录；操作声明值只读。
type PluginDeclaration struct {
	Routes             []*pb.RouteDescriptor
	DeclaredOperations map[string]*pb.ToolOperationSpec
	ObservedOperations map[string]pb.ToolEffect
}

// PluginDeclarations 在同一次加锁内取得管理查询所需的路由与操作目录。
func (r *Router) PluginDeclarations() map[string]PluginDeclaration {
	r.mu.Lock()
	defer r.mu.Unlock()

	declarations := make(map[string]PluginDeclaration, len(r.snapshots)+len(r.plugins))
	for id, snapshot := range r.snapshots {
		declared, observed := snapshot.operations.snapshot()
		declarations[id] = PluginDeclaration{cloneRoutes(snapshot.routes), declared, observed}
	}
	for id, session := range r.plugins {
		if snapshot, ok := r.snapshots[id]; ok && snapshot.generationID != session.caller.GenerationID {
			continue
		}

		declared, observed := session.operations.snapshot()
		declarations[id] = PluginDeclaration{cloneRoutes(session.plugin.Routes()), declared, observed}
	}

	return declarations
}
