package tool

import pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"

// toolRoute 返回同名的独立工具路由；缺少声明时返回 nil。
func toolRoute(routes []*pb.RouteDescriptor, name string) *pb.RouteDescriptor {
	for _, route := range routes {
		if route.GetKind() == pb.RouteKind_ROUTE_KIND_TOOL && route.GetTool().GetName() == name {
			return route
		}
	}

	return nil
}
