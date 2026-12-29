package instances

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	adapterconfig "github.com/AlonaBot/AlonaBot/internal/core/component/instances"
)

// ListInstances 汇总已配置 Adapter 实例的组件归属、默认选择和运行状态。
func (s *Handler) ListInstances(w http.ResponseWriter, r *http.Request) {
	result, err := s.InstanceEditor.ListInstances(r.Context())
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	response.Respond(w, struct {
		Instances []adapterconfig.Summary `json:"instances"`
	}{result}, nil)
}
