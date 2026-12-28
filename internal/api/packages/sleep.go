package packages

import (
	"net/http"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// sleepPolicy 返回插件覆盖、生效策略与自动休眠的准入原因，Suspension 单独说明手动休眠。
type sleepPolicy struct {
	Policy          *string    `json:"policy"` // nil 输出 null，表示没有逐插件覆盖。
	EffectivePolicy string     `json:"effective_policy"`
	SleepCapable    bool       `json:"sleep_capable"`
	Eligible        bool       `json:"eligible"`
	Reason          string     `json:"reason"`
	Warnings        []string   `json:"warnings,omitempty"`
	Suspension      suspension `json:"suspension"`
}

// suspension 返回手动休眠的资格、不可用原因与常驻路由警告；是否正在运行或忙碌由运行状态和休眠请求判定。
type suspension struct {
	Eligible bool     `json:"eligible"`
	Reason   string   `json:"reason"`
	Warnings []string `json:"warnings,omitempty"`
}

type sleepEvent struct {
	Reason string `json:"reason"`
	At     string `json:"at"`
}

type sleepRuntime struct {
	Enabled      bool                   `json:"enabled"`
	GenerationID string                 `json:"generation_id"`
	State        component.RuntimeState `json:"state"`
	Reason       string                 `json:"reason"`
	ChangedAt    string                 `json:"changed_at"`
	LastWake     *sleepEvent            `json:"last_wake,omitempty"`
	LastSuspend  *sleepEvent            `json:"last_suspend,omitempty"`
}

// SleepRoutes 注册 Core 及单组件休眠设置和运行状态入口。
func (s *HTTPHandler) SleepRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/sleep", func(w http.ResponseWriter, r *http.Request) {
		sleep := s.Settings.Settings().Sleep
		response.Respond(w, struct {
			Mode        string            `json:"mode"`
			IdleTimeout string            `json:"idle_timeout"`
			Plugins     map[string]string `json:"plugins"`
		}{sleep.Mode, sleep.IdleTimeout.String(), sleep.Plugins}, nil)
	})

	mux.HandleFunc("PUT "+httpapi.Prefix+"/core/sleep", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Mode        *string `json:"mode"`
			IdleTimeout *string `json:"idle_timeout"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		if request.Mode == nil || request.IdleTimeout == nil {
			response.Respond(w, nil, problem.Invalid("mode and idle_timeout are required"))
			return
		}

		err := s.Settings.Update(func(doc *settings.Document) error {
			if err := doc.SetSleep(*request.Mode, *request.IdleTimeout); err != nil {
				return problem.Invalid(err.Error())
			}
			return nil
		})
		response.Respond(w, struct{}{}, err)
	})

	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/sleep-policy", func(w http.ResponseWriter, r *http.Request) {
		in, err := s.Sleep.SleepInstall(r.Context(), r.PathValue("id"))
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		if s.SleepPolicy == nil {
			response.Respond(w, nil, problem.Precondition("sleep policy is unavailable"))
			return
		}
		policy, err := s.SleepPolicy(r.Context(), in)
		response.Respond(w, sleepPolicy{
			Policy: policy.Policy, EffectivePolicy: policy.EffectivePolicy, SleepCapable: policy.SleepCapable,
			Eligible: policy.Eligible, Reason: policy.Reason, Warnings: policy.Warnings,
			Suspension: suspension(policy.Suspension),
		}, err)
	})

	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/plugins/{id}/sleep-policy", func(w http.ResponseWriter, r *http.Request) {
			in, err := s.Sleep.SleepInstall(r.Context(), r.PathValue("id"))
			if err != nil {
				response.Respond(w, nil, err)
				return
			}

			var request struct {
				Policy *string `json:"policy"`
			}
			if method == http.MethodPut {
				if err := response.Decode(r, &request); err != nil {
					response.Respond(w, nil, err)
					return
				}
				if request.Policy == nil {
					response.Respond(w, nil, problem.Invalid("policy is required"))
					return
				}
			}

			// Update 的发布者在文件锁和生命周期循环外等待恢复，此处也不持逐包锁。
			err = s.Settings.Update(func(doc *settings.Document) error {
				if err := doc.SetSleepPolicy(in.PluginID, request.Policy); err != nil {
					return problem.Invalid(err.Error())
				}
				return nil
			})
			response.Respond(w, struct{}{}, err)
		})
	}

	mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/suspend", func(w http.ResponseWriter, r *http.Request) {
		warnings, err := s.Sleep.Suspend(r.Context(), r.PathValue("id"))
		response.Respond(w, struct {
			Warnings []string `json:"warnings,omitempty"`
		}{warnings}, err)
	})
	mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/wake", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct{}{}, s.Sleep.Wake(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/runtime", s.sleepRuntime)
}

// sleepRuntime 返回组件的启用状态、Active 代次和最近唤醒与休眠记录。
func (s *HTTPHandler) sleepRuntime(w http.ResponseWriter, r *http.Request) {
	in, err := s.Sleep.SleepInstall(r.Context(), r.PathValue("id"))
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	enabled, err := s.Store.Component.Enabled(r.Context(), in.PluginID)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	generation, err := s.Store.Component.Active(r.Context(), in.PluginID)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	status, err := s.Store.Component.RuntimeStatus(r.Context(), in.PluginID)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}

	result := sleepRuntime{Enabled: enabled, GenerationID: generation, State: status.State, Reason: status.Reason, ChangedAt: status.ChangedAt.UTC().Format(time.RFC3339)}
	if !status.LastWakeAt.IsZero() {
		result.LastWake = &sleepEvent{Reason: status.LastWakeReason, At: status.LastWakeAt.UTC().Format(time.RFC3339)}
	}
	if !status.LastSuspendAt.IsZero() {
		result.LastSuspend = &sleepEvent{Reason: "idle", At: status.LastSuspendAt.UTC().Format(time.RFC3339)}
	}
	response.Respond(w, result, nil)
}
