// Package permission 按注册时的分组求值，发现阶段仅放宽用户叶子。
package permission

import (
	"context"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// AgentAlias 表示当前安装的 Agent 组件。
const AgentAlias = "@agent"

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
