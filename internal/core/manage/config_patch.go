package manage

import (
	"context"
	"crypto/rand"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// RegisterConfigPatch 注册仅更新调用插件自身基础配置的固定服务。
func (s *Service) RegisterConfigPatch(mux *router.Mux) {
	mux.Handle(wire.ServiceConfigPatch, s.callConfigPatch)
}

// callConfigPatch 从可信 Session 取得组件与代次。管理操作可能正在等待当前调用排空，因此只尝试获取包锁。
func (s *Service) callConfigPatch(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 验证补丁的载荷和秘密边界。
	request := &pb.ConfigPatchRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != 1 {
		return serviceFailure(invalid("invalid config patch payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return serviceFailure(invalid("decode config patch: " + err.Error()))
	}
	if request.BaseRevision == 0 {
		return serviceFailure(invalid("base_revision is required"))
	}
	patch, err := config.Canonical(request.PatchJson)
	if err != nil {
		return serviceFailure(err)
	}
	var fields map[string]any
	if err := decodeConfigObject(patch, &fields); err != nil {
		return serviceFailure(err)
	}
	if err := rejectSecretMarkers(fields); err != nil {
		return serviceFailure(err)
	}

	// 2. 与管理入口串行，直接基于 Active 准备候选，保留用户已有的 Pending。
	mutex := s.packageLock(caller.PluginID)
	if !mutex.TryLock() {
		return serviceFailure(precondition("plugin management is in progress"))
	}
	defer mutex.Unlock()
	operation, err := s.applyConfigLocked(ctx, caller.PluginID, configApplyRequest{OperationID: "config-" + rand.Text(), BaseGeneration: caller.GenerationID, BaseRevision: request.BaseRevision, source: &caller, patch: patch})
	if err != nil {
		return serviceFailure(err)
	}

	// 3. 只返回本次操作的公开结果。文件同步失败时仍返回已提交的修订。
	result, err := s.configApplyResult(ctx, operation)
	if err != nil {
		return serviceFailure(err)
	}
	if result.State != "applied" {
		if result.ErrorMessage != "" {
			return serviceFailure(precondition(result.ErrorMessage))
		}
		return serviceFailure(precondition("config operation state: " + result.State))
	}
	response := serviceResponse(&pb.ConfigPatchResponse{Revision: result.Revision, ChangedPaths: result.ChangedPaths})
	if result.ErrorMessage != "" {
		response.Err = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: result.ErrorMessage}
	}
	return response
}
