package manage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

type configApplyRequest struct {
	// 仅由插件固定服务填写，管理 API 始终使用 Pending。
	source         *router.Caller
	patch          []byte
	OperationID    string `json:"operation_id"`
	BaseGeneration string `json:"base_generation"`
	BaseRevision   uint64 `json:"base_revision"`
}

type configApplyResult struct {
	OperationID  string   `json:"operation_id"`
	State        string   `json:"state"`
	Mode         string   `json:"mode"`
	Revision     uint64   `json:"revision"`
	ChangedPaths []string `json:"changed_paths"`
	ErrorMessage string   `json:"error_message,omitempty"`
}

// configApplyRoutes 注册应用配置与查询配置操作结果的管理入口。
func (s *Service) configApplyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/config/apply", func(w http.ResponseWriter, r *http.Request) {
		var request configApplyRequest
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if request.OperationID == "" || request.BaseGeneration == "" || request.BaseRevision == 0 {
			respond(w, nil, invalid("operation_id, base_generation and base_revision are required"))
			return
		}

		unlock := s.lock(r.PathValue("id"))
		defer unlock()
		operation, err := s.applyConfigLocked(r.Context(), r.PathValue("id"), request)
		if err != nil {
			respond(w, nil, err)
			return
		}

		result, err := s.configApplyResult(r.Context(), operation)
		respond(w, result, err)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/config/operations/{operation}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		unlock := s.lock(id)
		defer unlock()
		operation, err := s.opt.Store.Component.ConfigOperation(r.Context(), id, r.PathValue("operation"))
		if errors.Is(err, database.ErrNotFound) {
			respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "config operation not found"})
			return
		}
		if err == nil {
			operation, err = s.reconcileConfig(r.Context(), operation)
		}
		if err != nil {
			respond(w, nil, err)
			return
		}

		result, err := s.configApplyResult(r.Context(), operation)
		respond(w, result, err)
	})
}

// applyConfigLocked 的调用方持管理包锁，RPC 等待独立于 Core 元数据运行循环。
func (s *Service) applyConfigLocked(ctx context.Context, id string, request configApplyRequest) (component.ConfigOperation, error) {
	if s.opt.Components.CodeConfig(id) != nil {
		return component.ConfigOperation{}, errCodeComponentConfig
	}
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return component.ConfigOperation{}, err
	}
	defer doneWork()

	// 1. 先核对原操作与基线，逐组件串行保证重复提交复用同一结果。
	if operation, err := s.opt.Store.Component.ConfigOperation(ctx, id, request.OperationID); err == nil {
		if operation.BaseGeneration != request.BaseGeneration || operation.BaseRevision != request.BaseRevision {
			return operation, precondition("operation_id has a different base")
		}
		return s.reconcileConfig(ctx, operation)
	} else if !errors.Is(err, database.ErrNotFound) {
		return component.ConfigOperation{}, err
	}
	in, err := s.installed(ctx, id)
	if err != nil {
		return component.ConfigOperation{}, err
	}
	if s.opt.Router == nil {
		return component.ConfigOperation{}, unsupported()
	}
	plugin, caller, online := s.opt.Router.PluginSession(id)
	if request.source != nil && (in.Role != component.RolePlugin || !online || caller != *request.source) {
		return component.ConfigOperation{}, denied("config patch requires the active plugin session")
	}
	if err := s.reconcileBeforeConfigWrite(ctx, id); err != nil {
		return component.ConfigOperation{}, err
	}
	active, err := s.opt.Store.Component.Active(ctx, id)
	if err != nil {
		return component.ConfigOperation{}, err
	}
	current, err := s.opt.Store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return component.ConfigOperation{}, err
	}
	if request.BaseGeneration != active || request.BaseRevision != current.Revision {
		return component.ConfigOperation{}, &configConflict{precondition("base revision is not the current active configuration")}
	}
	if !online {
		// Adapter 与 WebUI 没有休眠记录，仍须核对运行槽的阶段。
		runtime, err := s.opt.Store.Component.RuntimeStatus(ctx, id)
		if err != nil && !errors.Is(err, database.ErrNotFound) {
			return component.ConfigOperation{}, err
		}
		switch runtime.State {
		case component.RuntimeWaking, component.RuntimeQuiescing:
			return component.ConfigOperation{}, precondition("component is changing runtime state")
		case component.RuntimeSuspended:
			release, err := s.opt.Components.EnsureActive(ctx, id, 0)
			if err != nil {
				return component.ConfigOperation{}, err
			}
			release() // 管理锁已阻止手动休眠；继续持有会让重启生效等待自身。
			plugin, caller, online = s.opt.Router.PluginSession(id)
			if !online {
				return component.ConfigOperation{}, precondition("config apply requires an activated component")
			}
		}
	}
	if online && !plugin.Activated() || !online && !s.configOffline(id) {
		return component.ConfigOperation{}, precondition("config apply requires an activated component")
	}
	pending, found, err := s.configurations().Pending(ctx, id)
	if err != nil {
		return component.ConfigOperation{}, err
	}
	input := current.ConfigJSON
	if found {
		if request.source != nil {
			return component.ConfigOperation{}, precondition("configuration has pending edits")
		}
		input = string(pending.ConfigJSON)
	}
	operation := component.ConfigOperation{OperationID: request.OperationID, PluginID: id, BaseGeneration: active, BaseRevision: current.Revision,
		Revision: current.Revision + 1, SessionID: caller.SessionKey, State: "preparing", ConfigJSON: input, SecretPaths: current.SecretPaths,
		Corrections: "[]", ChangedPaths: "[]"}

	// 2. 校验插件补丁后再登记操作。准备前只持久化原快照，准备成功后统一抽取新秘密。
	secrets := secret.New(s.opt.Store.Component)
	plain, resolveErr := secrets.Resolve(ctx, id, []byte(input))
	if request.source != nil && resolveErr == nil {
		schema, err := s.configResources(ctx, id)
		if err != nil {
			return component.ConfigOperation{}, err
		}
		plain, err = preparePlainConfig(schema, plain, request.patch, true)
		if err != nil {
			return component.ConfigOperation{}, err
		}
	}
	if err := s.opt.Store.Component.CreateConfigOperation(ctx, operation); err != nil {
		return operation, err
	}
	if resolveErr != nil {
		return s.failConfig(ctx, operation, resolveErr)
	}
	if !online {
		return s.applyOfflineConfig(ctx, in, operation, current, plain)
	}
	rpc := &pb.ConfigUpdateRequest{OperationId: operation.OperationID, BaseRevision: operation.BaseRevision, Revision: operation.Revision, ConfigJson: string(plain)}
	discardFailed := func(cause error) (component.ConfigOperation, error) {
		_, discardErr := configRPC(context.WithoutCancel(ctx), plugin, wire.ServiceConfigDiscard, &pb.ConfigUpdateRequest{OperationId: operation.OperationID})
		return s.failConfig(ctx, operation, errors.Join(cause, discardErr))
	}
	prepared, err := configRPC(ctx, plugin, wire.ServiceConfigPrepare, rpc)
	if err != nil {
		if request.source == nil && wire.CodeOf(err) == pb.ErrorCode_ERROR_CODE_NOT_FOUND {
			// 服务缺失时没有 SDK 候选；保留 Pending，交给旧配置加载与重启流程。
			operation.Mode = string(configschema.ReloadRestart)
			if _, saveErr := s.configurations().ReplaceRevision(ctx, id, active, current.Revision, []byte(operation.ConfigJSON)); saveErr != nil {
				return s.failConfig(ctx, operation, saveErr)
			}
			slog.Info(fmt.Sprintf("Component %s does not support hot configuration updates; config operation %s is falling back to restart", id, operation.OperationID),
				"plugin_id", id, "operation_id", operation.OperationID, "error", err)
			return s.restartConfig(ctx, operation)
		}
		// Prepare 只做纯变换，尚未调用热更新回调；丢弃原 Session 的候选后保留完整失败。
		return discardFailed(err)
	}

	// 3. 复核原 Session 的准备结果，抽取 secret 后保存候选。
	operation, err = s.persistPreparedConfig(ctx, secrets, operation, current, prepared)
	if err != nil {
		return discardFailed(err)
	}

	// 4. 重启复用候选编排，热更新确认后才切换持久指针；丢失确认查询原 Session。
	if operation.Mode == string(configschema.ReloadRestart) {
		_, discardErr := configRPC(context.WithoutCancel(ctx), plugin, wire.ServiceConfigDiscard, rpc)
		if discardErr != nil {
			return s.failConfig(ctx, operation, discardErr)
		}
		if request.source != nil {
			return s.failConfig(ctx, operation, precondition("plugin config patch requires a restart"))
		}
		return s.restartConfig(ctx, operation)
	}
	operation.State = "applying"
	if err := s.saveConfigOperation(ctx, operation); err != nil {
		return discardFailed(err)
	}
	applied, err := configRPC(ctx, plugin, wire.ServiceConfigApply, rpc)
	if err != nil {
		operation.State, operation.ErrorMessage = "unknown", err.Error()
		if saveErr := s.saveConfigOperation(context.WithoutCancel(ctx), operation); saveErr != nil {
			return operation, errors.Join(err, saveErr)
		}
		return s.reconcileConfig(context.WithoutCancel(ctx), operation)
	}
	return s.acceptConfigResult(ctx, operation, applied)
}

// persistPreparedConfig 验证已准备的配置并保存其秘密引用与更正。
// 抽取失败时返回原操作，保存失败时返回已填充的候选操作。
func (s *Service) persistPreparedConfig(ctx context.Context, secrets *secret.Store, operation component.ConfigOperation, current component.ConfigRevision, prepared *pb.ConfigUpdateResponse) (component.ConfigOperation, error) {
	id := operation.PluginID

	// 1. 读取声明，解析当前配置中的秘密值后用于比较。
	schema, err := s.configResources(ctx, id)
	if err != nil {
		return operation, err
	}
	declaration, _ := configschema.Parse(schema)
	if declaration == nil {
		declaration, _ = configschema.Parse([]byte("{}"))
	}
	oldPlain, err := secrets.Resolve(ctx, id, []byte(current.ConfigJSON))
	if err != nil {
		return operation, err
	}

	// 2. 复核 SDK 返回的变更模式、修订号与校正后的配置。
	mode, paths, err := declaration.Changes(oldPlain, []byte(prepared.ConfigJson))
	if err != nil {
		return operation, err
	}
	if prepared.State != "prepared" || prepared.Mode != string(mode) {
		return operation, fmt.Errorf("invalid config preparation result")
	}
	expectedRevision := current.Revision + 1
	if mode == configschema.ReloadNone {
		expectedRevision = current.Revision
	}
	if prepared.Revision != expectedRevision {
		return operation, errors.New("invalid prepared config revision")
	}
	corrected, _, err := declaration.Correct([]byte(prepared.ConfigJson))
	if err != nil {
		return operation, err
	}
	correctedMode, _, err := declaration.Changes(corrected, []byte(prepared.ConfigJson))
	if err != nil {
		return operation, err
	}
	if correctedMode != configschema.ReloadNone {
		return operation, errors.New("prepared config still requires correction")
	}
	corrections, err := host.ConfigCorrections(prepared.Corrections, declaration.SecretPaths())
	if err != nil {
		return operation, err
	}

	// 3. 锁内抽取秘密并保存操作，失败时保留已计算的准备结果供调用方记录。
	operation.Mode, operation.State, operation.Revision = string(mode), "prepared", prepared.Revision
	operation.Corrections, operation.ChangedPaths = configJSON(corrections), configJSON(paths)
	return s.saveConfigCandidate(ctx, operation, schema, []byte(prepared.ConfigJson), []byte(current.ConfigJSON))
}

// saveConfigCandidate 在同一把锁内抽取秘密并登记引用，避免回收尚未发布的值。
func (s *Service) saveConfigCandidate(ctx context.Context, operation component.ConfigOperation, schema, plain, previous []byte) (component.ConfigOperation, error) {
	var kept []string
	if err := json.Unmarshal([]byte(operation.SecretPaths), &kept); err != nil {
		return operation, err
	}
	unlock := s.opt.Store.Component.LockPlugin(operation.PluginID)
	defer unlock()
	snapshot, secretPaths, err := secret.New(s.opt.Store.Component).Extract(ctx, operation.PluginID, schema, plain, previous, kept)
	if err != nil {
		return operation, err
	}
	operation.ConfigJSON, operation.SecretPaths = string(snapshot), configJSON(secretPaths)
	return operation, s.saveConfigOperation(ctx, operation)
}

// restartConfig 记录重启阶段并重载组件，失败时依据实际提交结果决定操作状态。
func (s *Service) restartConfig(ctx context.Context, operation component.ConfigOperation) (component.ConfigOperation, error) {
	// 1. 重启前保存操作状态，失败后核对实际提交结果。
	operation.State = "restarting"
	if err := s.saveConfigOperation(ctx, operation); err != nil {
		return operation, err
	}
	if err := s.opt.Components.Reload(ctx, operation.PluginID, false, nil); err != nil {
		operation.State, operation.ErrorMessage = "unknown", err.Error()
		if saveErr := s.saveConfigOperation(context.WithoutCancel(ctx), operation); saveErr != nil {
			return operation, errors.Join(err, saveErr)
		}
		operation, reconcileErr := s.reconcileConfig(context.WithoutCancel(ctx), operation)
		if reconcileErr == nil && operation.State == "failed" {
			return s.failConfig(ctx, operation, err)
		}
		return operation, reconcileErr
	}

	// 2. 新 Session 可能在启动时校正配置，以实际生效的快照和修订记录结果。
	return s.finishConfigStart(ctx, operation)
}

// finishConfigStart 在启动成功后记录实际修订，开发组件每次启动都会重新发布编辑文件。
func (s *Service) finishConfigStart(ctx context.Context, operation component.ConfigOperation) (component.ConfigOperation, error) {
	current, err := s.opt.Store.Component.CurrentConfig(ctx, operation.PluginID)
	if err != nil {
		return operation, err
	}
	operation.State, operation.Revision = "applied", current.Revision
	operation.ConfigJSON, operation.SecretPaths, operation.Corrections = current.ConfigJSON, current.SecretPaths, current.Corrections
	return operation, s.saveConfigOperation(ctx, operation)
}

// configJSON 将内部配置操作的已知载荷序列化为 JSON 字符串。
func configJSON(value any) string { raw, _ := json.Marshal(value); return string(raw) }

// configRPC 在指定 Session 执行配置更新请求并解码 Protobuf 响应。
func configRPC(ctx context.Context, plugin router.Plugin, target string, request *pb.ConfigUpdateRequest) (*pb.ConfigUpdateResponse, error) {
	encoded, err := proto.Marshal(request)
	if err != nil {
		return nil, err
	}
	response, err := plugin.Call(ctx, wire.Request{Target: target, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF,
		SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: encoded}})
	if err != nil {
		return nil, err
	}
	if response.Err != nil {
		return nil, &wire.CallError{ErrorInfo: response.Err}
	}
	result := &pb.ConfigUpdateResponse{}
	if response.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || response.Payload.SchemaID != validate.SchemaID(result) || response.Payload.SchemaVersion != 1 {
		return nil, errors.New("invalid config response metadata")
	}
	err = proto.Unmarshal(response.Payload.Bytes, result)
	return result, err
}

// failConfig 将失败原因写入操作记录并返回失败状态，即使请求已取消。
func (s *Service) failConfig(ctx context.Context, operation component.ConfigOperation, cause error) (component.ConfigOperation, error) {
	operation.State, operation.ErrorMessage = "failed", cause.Error()
	return operation, s.saveConfigOperation(context.WithoutCancel(ctx), operation)
}

// acceptConfigResult 根据可信 Session 的结果发布有效配置或记录失败，保留尚待对账的状态。
func (s *Service) acceptConfigResult(ctx context.Context, operation component.ConfigOperation, response *pb.ConfigUpdateResponse) (component.ConfigOperation, error) {
	// 1. 将明确未应用的结果记为失败。状态、模式或修订不符时留待对账。
	if response.State == "failed" {
		return s.failConfig(ctx, operation, errors.New(response.ErrorMessage))
	}
	if response.State == "prepared" || response.State == "discarded" {
		return s.failConfig(ctx, operation, errors.New("configuration was not applied by the original session"))
	}
	if response.State != "applied" || response.Mode != operation.Mode || response.Revision != operation.Revision {
		operation.State = "unknown"
		return operation, s.saveConfigOperation(ctx, operation)
	}

	// 2. SDK 已发布新修订，请求取消后仍须完成基线读取、提交和文件同步。
	ctx = context.WithoutCancel(ctx)
	old, err := s.opt.Store.Component.CurrentConfig(ctx, operation.PluginID)
	if err != nil {
		return operation, err
	}
	operation.State = "applied"
	return s.commitConfig(ctx, operation, old)
}

// commitConfig 原子发布修订并消费 Pending，文件同步失败时保留已提交的结果。
func (s *Service) commitConfig(ctx context.Context, operation component.ConfigOperation, old component.ConfigRevision) (component.ConfigOperation, error) {
	// 1. 调用方已解除请求取消，提交事务和同步文件使用同一上下文。
	operation.ErrorMessage, operation.PublicErrorMessage = "", ""
	unlock := s.opt.Store.Component.LockPlugin(operation.PluginID)
	err := s.opt.Store.Component.CommitConfigOperation(ctx, operation)
	unlock()
	if err != nil {
		return operation, err
	}

	// 2. 按组件来源同步配置文件，把同步错误记录在已应用的操作中。
	in, err := s.installed(ctx, operation.PluginID)
	if err != nil {
		return operation, err
	}

	if in.Source == component.DevelopmentSource {
		plain, resolveErr := secret.New(s.opt.Store.Component).Resolve(ctx, operation.PluginID, []byte(operation.ConfigJSON))
		if resolveErr != nil {
			return operation, resolveErr
		}
		err = replaceDevelopmentConfig(filepath.Join(filepath.Dir(s.opt.Packages), "plugins", operation.PluginID, config.SnapshotFile), plain)
	} else {
		err = s.configurations().SyncSnapshot(ctx, operation.PluginID, operation.BaseGeneration, []byte(old.ConfigJSON))
	}
	if err != nil {
		operation.ErrorMessage = err.Error()
		return operation, s.saveConfigOperation(context.WithoutCancel(ctx), operation)
	}
	return operation, nil
}

// reconcileBeforeConfigWrite 在包锁内先补交原 Session 已发布的修订，避免旧操作消费稍后保存的新草稿。
func (s *Service) reconcileBeforeConfigWrite(ctx context.Context, id string) error {
	operations, err := s.opt.Store.Component.UnfinishedConfigOperations(ctx, id)
	if err != nil {
		return err
	}
	for _, operation := range operations {
		operation, err = s.reconcileConfig(ctx, operation)
		if err != nil {
			return err
		}
		if operation.State != "applied" && operation.State != "failed" {
			_, caller, online := s.opt.Router.PluginSession(id)
			if online && operation.SessionID == caller.SessionKey {
				return precondition("component has an unfinished config operation: " + operation.OperationID)
			}
		}
	}
	return nil
}

// reconcileConfig 对未结束的配置操作重新读取运行结果并核对已提交状态。
func (s *Service) reconcileConfig(ctx context.Context, operation component.ConfigOperation) (component.ConfigOperation, error) {
	// 1. 已结束的操作直接返回；其余操作须先获得生命周期的工作许可。
	if operation.State == "applied" || operation.State == "failed" {
		return operation, nil
	}
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return operation, err
	}
	defer doneWork()

	// 2. 离线启动前已提交修订，进程中断后仅凭修订无法确认启动结果。
	if operation.SessionID == "" && operation.Mode == "restart" && (operation.State == "restarting" || operation.State == "unknown") {
		operation.State = "unknown"
		return operation, s.saveConfigOperation(ctx, operation)
	}
	// 在线重启类操作用当前修订和配置内容判断是否已提交。
	if operation.State == "restarting" || operation.State == "unknown" && operation.Mode == "restart" {
		current, err := s.opt.Store.Component.CurrentConfig(ctx, operation.PluginID)
		if err != nil {
			return operation, err
		}
		if current.Revision == operation.Revision && current.ConfigJSON == operation.ConfigJSON {
			operation.State = "applied"
		} else if current.Revision == operation.BaseRevision {
			operation.State = "failed"
		}
		return operation, s.saveConfigOperation(context.WithoutCancel(ctx), operation)
	}

	// 3. 对 Session 内应用的操作，向原 Session 查询状态。原 Session 已结束时，只有确定尚未应用的操作记为失败。
	plugin, caller, online := s.opt.Router.PluginSession(operation.PluginID)
	if !online || caller.SessionKey != operation.SessionID {
		if operation.State == "preparing" || operation.State == "prepared" {
			operation.State = "failed"
			operation.ErrorMessage = "original config session ended before apply"
		} else {
			operation.State = "unknown"
		}
		return operation, s.saveConfigOperation(context.WithoutCancel(ctx), operation)
	}
	result, err := configRPC(ctx, plugin, wire.ServiceConfigStatus, &pb.ConfigUpdateRequest{OperationId: operation.OperationID})
	if err != nil {
		operation.State = "unknown"
		operation.ErrorMessage = err.Error()
		return operation, s.saveConfigOperation(context.WithoutCancel(ctx), operation)
	}

	if result.State == "prepared" {
		result, err = configRPC(context.WithoutCancel(ctx), plugin, wire.ServiceConfigDiscard, &pb.ConfigUpdateRequest{OperationId: operation.OperationID})
		if err != nil {
			return operation, err
		}
	}
	return s.acceptConfigResult(ctx, operation, result)
}

// configApplyResult 读取持久化的配置操作结果，返回公开错误与更正。
func (s *Service) configApplyResult(ctx context.Context, operation component.ConfigOperation) (configApplyResult, error) {
	// 公开副本在保存操作时生成，避免秘密删除后重新解析出不同的错误文本。
	stored, err := s.opt.Store.Component.ConfigOperation(ctx, operation.PluginID, operation.OperationID)
	if err != nil {
		return configApplyResult{}, err
	}
	result := configApplyResult{OperationID: stored.OperationID, State: stored.State, Mode: stored.Mode, Revision: stored.Revision,
		ChangedPaths: []string{}, ErrorMessage: stored.PublicErrorMessage}
	if err := json.Unmarshal([]byte(stored.ChangedPaths), &result.ChangedPaths); err != nil {
		return result, err
	}
	return result, nil
}
