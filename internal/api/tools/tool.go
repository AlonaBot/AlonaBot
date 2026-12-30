// Package tools 提供工具授权的管理入口。
package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/permission"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// toolPolicy 描述管理界面的一行策略。它说明怎样保存配置，不表示动作现在可以执行。
type toolPolicy struct {
	PluginID            string                  `json:"plugin_id"`
	Service             string                  `json:"service"`
	Description         string                  `json:"description,omitempty"`
	Identities          []string                `json:"identities"` // 空数组表示只保存了覆盖，没有可用的目录身份。
	Default             string                  `json:"default"`    // unknown 表示没有已知的缺省策略。
	Override            string                  `json:"override"`   // inherit 表示没有全局覆盖。
	Effect              string                  `json:"effect"`     // 副作用说明不参与执行授权。
	Permissions         []string                `json:"permissions"`
	DeclaredPermission  response.PermissionTree `json:"declared_permission"`
	EffectivePermission response.PermissionTree `json:"effective_permission"`
}

// Register 注册工具策略查询和写入，批量修改先完整校验再事务提交。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/tools/policies", func(w http.ResponseWriter, r *http.Request) {
		entries, err := s.Tools.Policies(r.Context())
		result := make([]toolPolicy, 0, len(entries))
		for _, entry := range entries {
			declared := entry.DeclaredPermission
			if declared == nil {
				declared = permission.ExtractUser(nil)
			}
			effective := permission.RestrictUser(declared, entry.Permissions)
			result = append(result, toolPolicy{
				PluginID:            entry.PluginID,
				Service:             entry.Service,
				Description:         entry.Description,
				Identities:          entry.Identities,
				Default:             toolDefaultPolicyName(entry.Default),
				Override:            tool.PolicyName(entry.Override),
				Effect:              toolEffectName(entry.Effect),
				Permissions:         entry.Permissions,
				DeclaredPermission:  response.PermissionTree{Root: declared},
				EffectivePermission: response.PermissionTree{Root: effective},
			})
		}
		response.Respond(w, struct {
			Policies []toolPolicy `json:"policies"`
		}{result}, err)
	})
	mux.HandleFunc("PUT "+httpapi.Prefix+"/tools/policies", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			policies.Update
			Items *[]json.RawMessage `json:"items"` // 非 nil 即批量，空数组也是批量。
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}

		// 批量中的每一项都必须符合相同的 JSON 格式。报错保留下标，便于修正对应条目。
		items := []policies.Update{request.Update}
		if request.Items != nil {
			items = make([]policies.Update, 0, len(*request.Items))
			for index, raw := range *request.Items {
				var item policies.Update
				decoder := json.NewDecoder(bytes.NewReader(raw))
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&item); err != nil {
					response.Respond(w, nil, problem.Invalid(fmt.Sprintf("items[%d]: invalid request JSON: %v", index, err)))
					return
				}
				items = append(items, item)
			}
		}

		response.Respond(w, struct{}{}, s.Policies.Put(r.Context(), items, request.Items != nil))
	})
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
	return tool.PolicyName(value)
}
