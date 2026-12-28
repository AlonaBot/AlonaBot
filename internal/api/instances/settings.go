package instances

import (
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	adapterconfig "github.com/AlonaBot/AlonaBot/internal/core/component/instances"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// Register 注册 Adapter Schema 查询与实例配置管理入口。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/adapters/{adapter_id}/instance-schema", func(w http.ResponseWriter, r *http.Request) {
		adapterID := r.PathValue("adapter_id")
		owner, err := s.InstanceEditor.AdapterPackage(r.Context(), adapterID, s.Settings.Settings().Adapters[adapterID].Package)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		schema, err := s.Projection.InstanceSchema(r.Context(), owner)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, json.RawMessage(schema.Canonical()), nil)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.InstanceLock.Lock()
		defer s.InstanceLock.Unlock()
		instanceID := r.PathValue("id")
		owner, adapterID, err := s.InstanceEditor.InstanceConfigOwner(r.Context(), instanceID)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}

		// 1. 确认实例存在后，用所属组件的 Schema 准备配置与修正记录。
		schema, err := s.Projection.InstanceSchema(r.Context(), owner)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		_, _, err = s.Settings.PrepareInstances(adapterID, schema)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}

		// 2. 从准备后的设置快照读取该实例的配置和修正记录，遮盖秘密后返回。
		group := s.Settings.Settings().Adapters[adapterID]
		raw := group.Configurations[instanceID]
		var value map[string]any
		if err := apply.DecodeConfigObject(raw, &value); err != nil {
			response.Respond(w, nil, err)
			return
		}
		for _, path := range schema.SecretPaths() {
			apply.RedactSecretPath(value, path)
		}
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, struct {
			Config      map[string]any            `json:"config"`
			Corrections []configschema.Correction `json:"corrections"`
			Unknown     []string                  `json:"unknown"`
		}{value, group.Corrections[instanceID], group.Unknown[instanceID]}, nil)
	})

	mux.HandleFunc("POST "+adminapi.Prefix+"/instances/{id}/prune", func(w http.ResponseWriter, r *http.Request) {
		s.InstanceLock.Lock()
		defer s.InstanceLock.Unlock()
		instanceID := r.PathValue("id")
		owner, adapterID, err := s.InstanceEditor.InstanceConfigOwner(r.Context(), instanceID)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		if s.Settings.CodeInstance(adapterID, instanceID) {
			response.Respond(w, nil, adapterconfig.ErrCodeInstanceConfig)
			return
		}

		unlock := s.Locks.Lock(owner)
		defer unlock()
		schema, err := s.Projection.InstanceSchema(r.Context(), owner)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		err = s.Settings.Update(func(doc *settings.Document) error { return doc.PruneInstance(adapterID, instanceID, schema) })
		response.Respond(w, struct{}{}, err)
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Config json.RawMessage `json:"config"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, s.InstanceEditor.WriteInstance(r.Context(), r.PathValue("id"), request.Config))
	})
}
