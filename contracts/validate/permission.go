package validate

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// ManagementOnly 判断页面声明是否只接受管理会话。
func ManagementOnly(p *pb.Permission) bool {
	return p.GetRequest() == pb.RequestPermission_REQUEST_PERMISSION_WEB_UI || p.GetRequest() == pb.RequestPermission_REQUEST_PERMISSION_OWN_PAGE
}

// RoutePermission 在注册和恢复时检查整棵树，包括不会执行的分支。
func RoutePermission(r *pb.RouteDescriptor) error {
	p := r.GetPermission()
	kind := r.GetKind()
	required := false
	switch kind {
	case pb.RouteKind_ROUTE_KIND_COMMAND, pb.RouteKind_ROUTE_KIND_SERVICE, pb.RouteKind_ROUTE_KIND_TOOL, pb.RouteKind_ROUTE_KIND_HTTP:
		required = true
	case pb.RouteKind_ROUTE_KIND_EVENT:
		required = !r.GetEvent().GetAccount()
		for _, name := range r.GetEvent().GetEventTypeFilter() {
			account := name == "bot.online" || name == "bot.offline" || name == "bot.command_menu_ready"
			if IsEventType(name) && account == required {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "route %q has inconsistent event scope", r.GetRouteId())
			}
		}
	}
	if unknownRouteFields(r.ProtoReflect()) {
		return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "route %q has unknown fields", r.GetRouteId())
	}
	if !required && p == nil {
		return nil
	}
	mixed := kind == pb.RouteKind_ROUTE_KIND_SERVICE || kind == pb.RouteKind_ROUTE_KIND_TOOL
	valid, covered := permissionNode(p, mixed, kind == pb.RouteKind_ROUTE_KIND_HTTP)
	if !required || !valid || mixed && !covered {
		return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "route %q has missing or invalid permission", r.GetRouteId())
	}
	return nil
}

// permissionNode 返回结构是否合法，以及每条成功路径是否都检查了调用方。
func permissionNode(p *pb.Permission, mixed, httpRoute bool) (bool, bool) {
	if p == nil {
		return false, false
	}
	switch n := p.GetNode().(type) {
	case *pb.Permission_Anyone:
		return n.Anyone, false
	case *pb.Permission_User:
		return !httpRoute && IsPermissionName(n.User), false
	case *pb.Permission_Request:
		return httpRoute && knownEnum(n.Request) && n.Request != pb.RequestPermission_REQUEST_PERMISSION_UNSPECIFIED, false
	case *pb.Permission_Caller:
		c := n.Caller
		if !mixed || c == nil {
			return false, false
		}
		if c.GetSelf() || c.GetAny() || c.GetId() == agentCallerID {
			return true, true
		}
		_, err := PluginID(c.GetId())
		return err == nil, true
	case *pb.Permission_All, *pb.Permission_Any:
		g := p.GetAll()
		all := g != nil
		if !all {
			g = p.GetAny()
		}
		if len(g.GetChildren()) == 0 {
			return false, false
		}
		covered := !all
		for _, child := range g.GetChildren() {
			valid, hasCaller := permissionNode(child, mixed, httpRoute)
			if !valid {
				return false, false
			}
			if all {
				covered = covered || hasCaller
			} else {
				covered = covered && hasCaller
			}
		}
		return true, covered
	}
	return false, false
}

// unknownRouteFields 检查路由及其嵌套消息，避免忽略未识别的准入条件。
func unknownRouteFields(m protoreflect.Message) bool {
	if len(m.GetUnknown()) != 0 {
		return true
	}
	var unknown bool
	m.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Message() == nil {
			return true
		}
		if field.IsList() {
			list := value.List()
			for i := 0; i < list.Len() && !unknown; i++ {
				unknown = unknownRouteFields(list.Get(i).Message())
			}
		} else {
			unknown = unknownRouteFields(value.Message())
		}
		return !unknown
	})
	return unknown
}
