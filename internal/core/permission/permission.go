// Package permission 按注册时的分组求值，发现阶段仅放宽用户叶子。
package permission

import (
	"context"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

// AgentAlias 表示当前安装的 Agent 组件。
const AgentAlias = "@agent"

const (
	// userPermission 表示 Core 已核实身份的用户。
	userPermission = "user"
	// adminPermission 表示 Core 管理员。
	adminPermission = "admin"
)

// Result 只有 HTTP 回调需要提供方继续判断。
type Result int

const (
	// Denied 表示拒绝。
	Denied Result = iota
	// Allowed 表示通过。
	Allowed
	// Pending 表示尚需执行 Check。
	Pending
)

// Input 只接受 Core 核实的身份与用户权限。
type Input struct {
	Caller, Provider string
	Agent            func(context.Context) (string, error)
	Granted          []string
	Discover         bool
	WebUI, OwnPage   bool
}

// Evaluate 按短路顺序求值，同一次判断只解析一次 Agent。
func (in Input) Evaluate(ctx context.Context, p *pb.Permission) (Result, error) {
	var agent string
	var visit func(*pb.Permission) (Result, error)
	visit = func(p *pb.Permission) (Result, error) {
		ok := false
		switch n := p.GetNode().(type) {
		case *pb.Permission_Anyone:
			ok = n.Anyone
		case *pb.Permission_User:
			ok = in.Discover || slices.Contains(in.Granted, n.User)
		case *pb.Permission_Caller:
			c := n.Caller
			ok = in.Caller == "" || in.Caller == in.Provider || c.GetAny() || c.GetId() == in.Caller
			if !ok && c.GetId() == AgentAlias {
				if in.Agent != nil {
					var err error
					agent, err = in.Agent(ctx)
					if err != nil {
						return Denied, err
					}
					in.Agent = nil
				}
				ok = agent == in.Caller
			}
		case *pb.Permission_Request:
			switch n.Request {
			case pb.RequestPermission_REQUEST_PERMISSION_CHECK:
				return Pending, nil
			case pb.RequestPermission_REQUEST_PERMISSION_WEB_UI:
				ok = in.WebUI
			case pb.RequestPermission_REQUEST_PERMISSION_OWN_PAGE:
				ok = in.WebUI && in.OwnPage
			}
		case *pb.Permission_All, *pb.Permission_Any:
			group, stop, result := p.GetAll(), Denied, Allowed
			if group == nil {
				group, stop, result = p.GetAny(), Allowed, Denied
			}
			for _, child := range group.GetChildren() {
				v, err := visit(child)
				if err != nil || v == stop {
					return v, err
				}
				if v == Pending {
					result = Pending
				}
			}
			return result, nil
		}
		if ok {
			return Allowed, nil
		}
		return Denied, nil
	}
	return visit(p)
}

// User 按实际授予的名称判断纯用户条件。
func User(p *pb.Permission, granted []string) bool {
	v, _ := (Input{Granted: granted}).Evaluate(context.Background(), p)
	return v == Allowed
}

// CoreGranted 保留 Core 自行计算、不依赖会话的权限名称，去掉平台给出的权限。
func CoreGranted(granted []string) []string {
	var kept []string
	for _, name := range granted {
		if name == userPermission || name == adminPermission {
			kept = append(kept, name)
		}
	}
	return kept
}

// Override 将显式覆盖列表转换为任一条件，空列表允许任何人。
func Override(names []string) *pb.Permission {
	if len(names) == 0 {
		return &pb.Permission{Node: &pb.Permission_Anyone{Anyone: true}}
	}
	group := new(pb.PermissionGroup)
	for _, name := range names {
		group.Children = append(group.Children, &pb.Permission{Node: &pb.Permission_User{User: name}})
	}
	return &pb.Permission{Node: &pb.Permission_Any{Any: group}}
}

// ExtractUser 从路由权限树提取纯用户权限条件，忽略调用方与请求上下文节点。
// 未声明任何用户限制时返回 anyone。
func ExtractUser(p *pb.Permission) *pb.Permission {
	anyone := &pb.Permission{Node: &pb.Permission_Anyone{Anyone: true}}
	if p == nil {
		return anyone
	}
	switch n := p.GetNode().(type) {
	case *pb.Permission_Anyone:
		return &pb.Permission{Node: &pb.Permission_Anyone{Anyone: n.Anyone}}
	case *pb.Permission_User:
		return &pb.Permission{Node: &pb.Permission_User{User: n.User}}
	case *pb.Permission_Caller, *pb.Permission_Request:
		return anyone
	case *pb.Permission_All:
		var children []*pb.Permission
		for _, child := range n.All.GetChildren() {
			extracted := ExtractUser(child)
			if a, ok := extracted.GetNode().(*pb.Permission_Anyone); ok {
				if !a.Anyone {
					return &pb.Permission{Node: &pb.Permission_Anyone{Anyone: false}}
				}
				continue
			}
			children = append(children, extracted)
		}
		if len(children) == 0 {
			return anyone
		}
		if len(children) == 1 {
			return children[0]
		}
		return &pb.Permission{Node: &pb.Permission_All{All: &pb.PermissionGroup{Children: children}}}
	case *pb.Permission_Any:
		var children []*pb.Permission
		for _, child := range n.Any.GetChildren() {
			extracted := ExtractUser(child)
			if a, ok := extracted.GetNode().(*pb.Permission_Anyone); ok {
				if a.Anyone {
					return anyone
				}
				continue
			}
			children = append(children, extracted)
		}
		if len(children) == 0 {
			return &pb.Permission{Node: &pb.Permission_Anyone{Anyone: false}}
		}
		if len(children) == 1 {
			return children[0]
		}
		return &pb.Permission{Node: &pb.Permission_Any{Any: &pb.PermissionGroup{Children: children}}}
	default:
		return anyone
	}
}

// RestrictUser 将管理员附加的任一用户权限以 AND 方式叠加到组件声明的用户权限上。
func RestrictUser(declared *pb.Permission, extra []string) *pb.Permission {
	base := ExtractUser(declared)
	if len(extra) == 0 {
		return base
	}
	var added *pb.Permission
	if len(extra) == 1 {
		added = &pb.Permission{Node: &pb.Permission_User{User: extra[0]}}
	} else {
		added = Override(extra)
	}
	if a, ok := base.GetNode().(*pb.Permission_Anyone); ok {
		if a.Anyone {
			return added
		}
		return base
	}
	if proto.Equal(base, added) {
		return base
	}
	return &pb.Permission{Node: &pb.Permission_All{All: &pb.PermissionGroup{Children: []*pb.Permission{base, added}}}}
}
