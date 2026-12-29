package packages

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
)

// Generations 返回组件的有效与保留代次，以及各代次可用的数据库状态。
func (s *HTTPHandler) Generations(w http.ResponseWriter, r *http.Request) {
	result, err := s.Inventory.Generations(r.Context(), r.PathValue("id"))
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	response.Respond(w, struct {
		Generations []components.Generation `json:"generations"`
	}{result}, nil)
}
