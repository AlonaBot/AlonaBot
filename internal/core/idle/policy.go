// Package idle 根据生效设置、已提交声明和活动快照判定插件的休眠准入与空闲期限。
//
// Controller 由 Core 生命周期循环串行调用；进程停止与唤醒仍由 supervisor 执行。
// 路由判定只读已验证的描述，不启动插件，也不参与消息过滤和权限检查。
//
// 包的组成：
//   - [Resolve] 按设置、组件声明和路由判定能否休眠，返回 [Policy]。
//   - [Controller.CanStop] 按运行状态和活动快照判定此刻能否因空闲停止。
//
// 完整流程见 docs/agent/architecture/runtime/hibernation.md。
package idle

import (
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

const (
	// ReasonAlwaysOn 表示全局常驻模式关闭了自动休眠。
	ReasonAlwaysOn = "always_on"
	// ReasonManifestRequiresResident 表示组件声明或角色要求常驻。
	ReasonManifestRequiresResident = "manifest_requires_resident"
	// ReasonDevelopment 表示独立进程开发组件不参与休眠。
	ReasonDevelopment = "development"
	// ReasonInProcess 表示同进程嵌入组件不参与休眠。
	ReasonInProcess = "in_process"
	// ReasonPolicyNever 表示逐插件策略禁用了两种休眠。
	ReasonPolicyNever = "policy_never"
	// ReasonRouteRequiresResident 表示常驻路由阻止了自动休眠。
	ReasonRouteRequiresResident = "route_requires_resident"
	// ReasonRouteSnapshotUnavailable 表示没有可供唤醒的有效已提交路由快照，仅用于手动休眠。
	ReasonRouteSnapshotUnavailable = "route_snapshot_unavailable"
)

// Mode 标识组件的托管运行形态，用于区分可休眠安装包、开发模式组件与同进程组件。
type Mode uint8

const (
	// ModeInstalled 表示正式安装且具备路由快照的独立进程组件。
	ModeInstalled Mode = iota
	// ModeDevelopment 表示以独立子进程挂载的本地开发组件。
	ModeDevelopment
	// ModeInProcess 表示与 Core 同进程运行的嵌入组件。
	ModeInProcess
)

// Suspension 保存管理员手动休眠的资格；全局 always_on 和常驻路由不影响资格，常驻路由逐条警告。
type Suspension struct {
	Eligible bool
	Reason   string
	Warnings []string
}

// Policy 保存原始覆盖、生效时长与当前准入原因，供决策和管理查询共享。
// Suspension 以外的字段描述自动休眠。
type Policy struct {
	Policy          *string // nil 表示没有逐插件覆盖。
	EffectivePolicy string  // 自动休眠所需的空闲时长，例如 15m0s；不能自动休眠时为 never。
	SleepCapable    bool
	Eligible        bool     // 能否自动休眠。
	Reason          string   // 不能自动休眠的原因，取值为 Reason 开头的常量；能休眠时为空串。
	Warnings        []string // 显式时长放行了常驻路由时，逐条说明哪些路由可能频繁唤醒。
	Suspension      Suspension
}

// Resolve 判定组件能否自动休眠，以及能否由管理员手动休眠；有多个拒绝原因时按固定顺序返回第一个。
// 为单个插件显式设置的时长可以放行带常驻路由的组件，但不能越过全局 always_on、组件声明和运行方式的限制。
// routes 为 nil 时不检查常驻路由，结果可能把带常驻路由的组件判为可以自动休眠，也没有警告。
func Resolve(s settings.Sleep, m *manifest.Manifest, mode Mode, routes []*pb.RouteDescriptor) Policy {
	p := Policy{SleepCapable: m.SleepCapable, EffectivePolicy: "never"}
	if value, ok := s.Plugins[m.ID]; ok {
		p.Policy = &value
	}

	// 1. 组件声明、运行方式和逐插件 never 对两种休眠都生效，通过后收集常驻路由警告。
	switch {
	case !m.SleepCapable || m.Role != manifest.RolePlugin && m.Role != manifest.RoleAgent:
		p.Suspension.Reason = ReasonManifestRequiresResident
	case mode == ModeDevelopment:
		p.Suspension.Reason = ReasonDevelopment
	case mode == ModeInProcess:
		p.Suspension.Reason = ReasonInProcess
	case p.Policy != nil && *p.Policy == "never":
		p.Suspension.Reason = ReasonPolicyNever
	default:
		p.Suspension.Eligible = true
		for _, route := range routes {
			if reason := residentRoute(route); reason != "" {
				p.Suspension.Warnings = append(p.Suspension.Warnings, fmt.Sprintf("route %s: %s may cause frequent wakeups", route.GetRouteId(), reason))
			}
		}
	}

	// 2. 自动休眠另受全局模式约束，没有逐插件时长时常驻路由也会拒绝。
	switch {
	case s.Mode == "always_on":
		p.Reason = ReasonAlwaysOn
	case !p.Suspension.Eligible:
		p.Reason = p.Suspension.Reason
	case p.Policy == nil && len(p.Suspension.Warnings) != 0:
		p.Reason = ReasonRouteRequiresResident
	default:
		p.Eligible = true
		p.Warnings = p.Suspension.Warnings
		p.EffectivePolicy = s.IdleTimeout.String()
		if p.Policy != nil {
			duration, _ := time.ParseDuration(*p.Policy) // settings 已校验，只规范化显示形式。
			p.EffectivePolicy = duration.String()
		}
	}
	return p
}

// residentRoute 返回要求组件常驻的路由类别，其他路由返回空串。
func residentRoute(route *pb.RouteDescriptor) string {
	switch route.GetKind() {
	case pb.RouteKind_ROUTE_KIND_HTTP:
		return "HTTP"
	case pb.RouteKind_ROUTE_KIND_HOOK:
		return "Hook"
	case pb.RouteKind_ROUTE_KIND_BUS_SUBSCRIPTION:
		return "Bus subscription"
	case pb.RouteKind_ROUTE_KIND_COMMAND:
		if route.GetCommand().GetMatch() == pb.CommandMatch_COMMAND_MATCH_RAW {
			return "Raw"
		}
	case pb.RouteKind_ROUTE_KIND_EVENT:
		event := route.GetEvent()
		for _, name := range event.GetEventTypeFilter() {
			switch name {
			case "button.clicked":
			case "message.created", "message.edited", "message.deleted":
				if event.GetMessageFilter() == nil {
					return "unfiltered message event"
				}
			default:
				return "continuous event listener"
			}
		}
	}
	return ""
}
