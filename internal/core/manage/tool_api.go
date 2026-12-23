package manage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
)

// toolPolicy 描述管理界面的一行策略。它说明怎样保存配置，不表示动作现在可以执行。
type toolPolicy struct {
	PluginID   string   `json:"plugin_id"`
	Service    string   `json:"service"`
	Identities []string `json:"identities"` // 空数组表示只保存了覆盖，没有可用的目录身份。
	Default    string   `json:"default"`    // unknown 表示没有已知的缺省策略。
	Override   string   `json:"override"`   // inherit 表示没有全局覆盖。
	Effect     string   `json:"effect"`     // 副作用说明不参与执行授权。
}

// toolPolicyUpdate 按组件 ID 和服务名修改全局策略。传入 inherit 会删除这条覆盖。
type toolPolicyUpdate struct {
	PluginID string `json:"plugin_id"`
	Service  string `json:"service"` // 平台动作使用 adapter.action/<限定名>@<版本>。
	Policy   string `json:"policy"`
}

// toolRoutes 注册工具策略查询和写入，批量修改先完整校验再事务提交。
func (s *Service) toolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/tools/policies", func(w http.ResponseWriter, r *http.Request) {
		entries, err := s.opt.Tools.Policies(r.Context())
		result := make([]toolPolicy, 0, len(entries))
		for _, entry := range entries {
			result = append(result, toolPolicy{entry.PluginID, entry.Service, entry.Identities, toolDefaultPolicyName(entry.Default), toolPolicyName(entry.Override), toolEffectName(entry.Effect)})
		}
		respond(w, struct {
			Policies []toolPolicy `json:"policies"`
		}{result}, err)
	})
	mux.HandleFunc("PUT "+adminapi.Prefix+"/tools/policies", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			toolPolicyUpdate
			Items *[]json.RawMessage `json:"items"` // 非 nil 即批量，空数组也是批量。
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}

		// 批量中的每一项都必须符合相同的 JSON 格式。报错保留下标，便于修正对应条目。
		items := []toolPolicyUpdate{request.toolPolicyUpdate}
		if request.Items != nil {
			items = make([]toolPolicyUpdate, 0, len(*request.Items))
			for index, raw := range *request.Items {
				var item toolPolicyUpdate
				decoder := json.NewDecoder(bytes.NewReader(raw))
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&item); err != nil {
					respond(w, nil, invalid(fmt.Sprintf("items[%d]: invalid request JSON: %v", index, err)))
					return
				}
				items = append(items, item)
			}
		}

		respond(w, struct{}{}, s.putToolPolicies(r.Context(), items, request.Items != nil))
	})
}

// putToolPolicies 按安装替换的锁顺序校验并提交策略；批量请求保留条目索引与错误码映射。
func (s *Service) putToolPolicies(ctx context.Context, items []toolPolicyUpdate, batch bool) error {
	// 1. 锁住本次修改涉及的安装记录，避免校验通过后、提交前组件身份发生变化。
	// 批量请求遵循目录锁在前、组件锁按 ID 排序的顺序。
	if batch {
		s.catalog.Lock()
		defer s.catalog.Unlock()
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.PluginID)
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		unlock := s.lock(id)
		defer unlock()
	}

	// 2. 为整批策略核对安装归属与策略值。有无效条目时只返回错误，不写库。
	rows := make([]policy.Tool, 0, len(items))
	for index, item := range items {
		row, err := s.checkToolPolicy(ctx, item)
		if err != nil {
			if !batch {
				return err
			}

			var detail *validate.Error
			errors.As(failure(err), &detail)
			code := detail.Code
			if code == pb.ErrorCode_ERROR_CODE_NOT_FOUND || code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
				code = pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
			}
			return &validate.Error{Code: code, Message: fmt.Sprintf("items[%d]: %s", index, detail.Message)}
		}

		rows = append(rows, row)
	}

	// 3. 所有条目通过后在同一次事务写入，管理员不会只保存成功的几项。
	return s.opt.Tools.SetPolicy(ctx, rows...)
}

// checkToolPolicy 检查 item 是否属于已安装组件，返回要写入的全局策略。
// 即使 Adapter 离线，也能为它的动作设置策略。
// 设置策略不会注册动作，也不会触发执行。
func (s *Service) checkToolPolicy(ctx context.Context, item toolPolicyUpdate) (policy.Tool, error) {
	// 按安装记录判断组件角色。请求中的动作键不能替组件声明身份。
	row := policy.Tool{PluginID: item.PluginID, Service: item.Service}
	installed, err := s.installed(ctx, item.PluginID)
	if err != nil {
		return row, err
	}
	if installed.Role == component.RoleAdapter {
		if !profile.IsAdapterActionOperation(installed.AdapterID, item.Service) {
			return row, invalid("adapter tool policy requires a versioned action operation in its namespace")
		}
	} else if !validate.IsServiceName(item.Service) {
		// 操作名独立于 Service 语法，只接纳目录已记录的完整名字。
		entries, err := s.opt.Tools.Policies(ctx)
		if err != nil {
			return row, err
		}
		if item.Service == "" || !slices.ContainsFunc(entries, func(entry tool.ToolPolicyEntry) bool {
			return entry.PluginID == item.PluginID && entry.Service == item.Service
		}) {
			return row, invalid("invalid tool service or unknown operation name")
		}
	}

	// inherit 只移除全局覆盖，不修改已注册的动作或默认策略。
	switch item.Policy {
	case "inherit":
		row.Policy = pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED
	case "allow":
		row.Policy = pb.ToolPolicy_TOOL_POLICY_ALLOW
	case "confirm":
		row.Policy = pb.ToolPolicy_TOOL_POLICY_CONFIRM
	case "deny":
		row.Policy = pb.ToolPolicy_TOOL_POLICY_DENY
	default:
		return row, invalid("unknown tool policy")
	}
	return row, nil
}

// toolEffectName 将协议中的工具副作用转换为管理 API 名称。
func toolEffectName(value pb.ToolEffect) string {
	switch value {
	case pb.ToolEffect_TOOL_EFFECT_READ_ONLY:
		return "read_only"
	case pb.ToolEffect_TOOL_EFFECT_WRITE:
		return "write"
	case pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE:
		return "destructive"
	default:
		return "unspecified"
	}
}

// toolDefaultPolicyName 将未声明的默认策略标为 unknown，其余返回声明值。
func toolDefaultPolicyName(value pb.ToolPolicy) string {
	if value == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
		return "unknown"
	}
	return toolPolicyName(value)
}

// toolPolicyName 将工具策略覆盖转换为管理 API 名称，未覆盖时返回 inherit。
func toolPolicyName(value pb.ToolPolicy) string {
	switch value {
	case pb.ToolPolicy_TOOL_POLICY_ALLOW:
		return "allow"
	case pb.ToolPolicy_TOOL_POLICY_CONFIRM:
		return "confirm"
	case pb.ToolPolicy_TOOL_POLICY_DENY:
		return "deny"
	default:
		return "inherit"
	}
}
