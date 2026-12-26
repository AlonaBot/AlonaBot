package manage

import (
	"context"
	"fmt"
	"net/http"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// SleepPolicy 返回插件覆盖、生效策略与自动休眠的准入原因，Suspension 单独说明手动休眠。
type SleepPolicy struct {
	Policy          *string    `json:"policy"` // nil 输出 null，表示没有逐插件覆盖。
	EffectivePolicy string     `json:"effective_policy"`
	SleepCapable    bool       `json:"sleep_capable"`
	Eligible        bool       `json:"eligible"`
	Reason          string     `json:"reason"`
	Warnings        []string   `json:"warnings,omitempty"`
	Suspension      Suspension `json:"suspension"`
}

// Suspension 返回手动休眠的资格、不可用原因与常驻路由警告；是否正在运行或忙碌由运行状态和休眠请求判定。
type Suspension struct {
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

// sleepRoutes 注册 Core 及单组件休眠设置和运行状态入口。
func (s *Service) sleepRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/sleep", func(w http.ResponseWriter, r *http.Request) {
		sleep := s.opt.Settings.Settings().Sleep
		respond(w, struct {
			Mode        string            `json:"mode"`
			IdleTimeout string            `json:"idle_timeout"`
			Plugins     map[string]string `json:"plugins"`
		}{sleep.Mode, sleep.IdleTimeout.String(), sleep.Plugins}, nil)
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/core/sleep", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Mode        *string `json:"mode"`
			IdleTimeout *string `json:"idle_timeout"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if request.Mode == nil || request.IdleTimeout == nil {
			respond(w, nil, invalid("mode and idle_timeout are required"))
			return
		}

		err := s.opt.Settings.Update(func(doc *settings.Document) error {
			if err := doc.SetSleep(*request.Mode, *request.IdleTimeout); err != nil {
				return invalid(err.Error())
			}
			return nil
		})
		respond(w, struct{}{}, err)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/sleep-policy", func(w http.ResponseWriter, r *http.Request) {
		in, err := s.sleepInstall(r.Context(), r.PathValue("id"))
		if err != nil {
			respond(w, nil, err)
			return
		}
		if s.opt.SleepPolicy == nil {
			respond(w, nil, precondition("sleep policy is unavailable"))
			return
		}
		policy, err := s.opt.SleepPolicy(r.Context(), in)
		respond(w, policy, err)
	})

	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/sleep-policy", func(w http.ResponseWriter, r *http.Request) {
			in, err := s.sleepInstall(r.Context(), r.PathValue("id"))
			if err != nil {
				respond(w, nil, err)
				return
			}

			var request struct {
				Policy *string `json:"policy"`
			}
			if method == http.MethodPut {
				if err := decode(r, &request); err != nil {
					respond(w, nil, err)
					return
				}
				if request.Policy == nil {
					respond(w, nil, invalid("policy is required"))
					return
				}
			}

			// Update 的发布者在文件锁和生命周期循环外等待恢复，此处也不持逐包锁。
			err = s.opt.Settings.Update(func(doc *settings.Document) error {
				if err := doc.SetSleepPolicy(in.PluginID, request.Policy); err != nil {
					return invalid(err.Error())
				}
				return nil
			})
			respond(w, struct{}{}, err)
		})
	}

	mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/suspend", func(w http.ResponseWriter, r *http.Request) {
		warnings, err := s.Suspend(r.Context(), r.PathValue("id"))
		respond(w, struct {
			Warnings []string `json:"warnings,omitempty"`
		}{warnings}, err)
	})
	mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/wake", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.Wake(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/runtime", s.sleepRuntime)
}

// Suspend 让空闲的插件或 Agent 立即休眠并返回常驻路由警告，休眠策略保持不变。
func (s *Service) Suspend(ctx context.Context, id string) (warnings []string, err error) {
	defer finish(&err)
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return nil, err
	}
	defer doneWork()

	unlock := s.lock(id)
	defer unlock()
	if _, err := s.sleepInstall(ctx, id); err != nil {
		return nil, err
	}
	return s.opt.Components.Suspend(ctx, id)
}

// Wake 唤醒处于休眠态的插件或 Agent；组件已在运行且激活时直接成功。
func (s *Service) Wake(ctx context.Context, id string) (err error) {
	defer finish(&err)
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	unlock := s.lock(id)
	defer unlock()
	if _, err := s.sleepInstall(ctx, id); err != nil {
		return err
	}
	enabled, err := s.opt.Store.Component.Enabled(ctx, id)
	if err != nil {
		return err
	}
	if !enabled {
		return precondition("component " + id + " cannot be woken because it is not enabled")
	}
	status, err := s.opt.Store.Component.RuntimeStatus(ctx, id)
	if err != nil {
		return err
	}
	switch status.State {
	case component.RuntimeActive:
		return nil
	case component.RuntimeSuspended, component.RuntimeWaking:
		release, err := s.opt.Components.EnsureActive(ctx, id, 0)
		if err != nil {
			return err
		}
		release()
		return nil
	default:
		return precondition(fmt.Sprintf("component %s cannot be woken from state %s", id, status.State))
	}
}

// sleepInstall 查询可配置休眠的已安装插件或 Agent。
func (s *Service) sleepInstall(ctx context.Context, id string) (component.Install, error) {
	in, err := s.opt.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return component.Install{}, err
	}
	if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
		return component.Install{}, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "plugin not found"}
	}
	return in, nil
}

// sleepRuntime 返回组件的启用状态、Active 代次和最近唤醒与休眠记录。
func (s *Service) sleepRuntime(w http.ResponseWriter, r *http.Request) {
	in, err := s.sleepInstall(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	enabled, err := s.opt.Store.Component.Enabled(r.Context(), in.PluginID)
	if err != nil {
		respond(w, nil, err)
		return
	}
	generation, err := s.opt.Store.Component.Active(r.Context(), in.PluginID)
	if err != nil {
		respond(w, nil, err)
		return
	}
	status, err := s.opt.Store.Component.RuntimeStatus(r.Context(), in.PluginID)
	if err != nil {
		respond(w, nil, err)
		return
	}

	result := sleepRuntime{Enabled: enabled, GenerationID: generation, State: status.State, Reason: status.Reason, ChangedAt: status.ChangedAt.UTC().Format(time.RFC3339)}
	if !status.LastWakeAt.IsZero() {
		result.LastWake = &sleepEvent{Reason: status.LastWakeReason, At: status.LastWakeAt.UTC().Format(time.RFC3339)}
	}
	if !status.LastSuspendAt.IsZero() {
		result.LastSuspend = &sleepEvent{Reason: "idle", At: status.LastSuspendAt.UTC().Format(time.RFC3339)}
	}
	respond(w, result, nil)
}
