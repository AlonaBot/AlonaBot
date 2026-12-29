package configuration

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	reply "github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// RPCHandler 将来自 Session 的插件身份、目标配置方案和基础版本交给配置编辑器。
type RPCHandler struct {
	PatchOwn func(ctx context.Context, caller router.Caller, baseRevision uint64, presetID string, patch []byte) (apply.Result, error)
}

// Register 注册更新调用插件自身配置的固定服务。
func (s *RPCHandler) Register(mux *router.Mux) {
	mux.Handle(wire.ServiceConfigPatch, s.callConfigPatch)
}

// callConfigPatch 从可信 Session 取得组件与代次。管理操作可能正在等待当前调用排空，因此只尝试获取包锁。
func (s *RPCHandler) callConfigPatch(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 核对请求版本与写入目标，避免丢失方案 ID 后误写基础配置。
	request := &pb.ConfigPatchRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) {
		return reply.ServiceFailure(problem.Invalid("invalid config patch payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return reply.ServiceFailure(problem.Invalid("decode config patch: " + err.Error()))
	}
	if in.Payload.SchemaVersion != wire.ConfigPatchSchemaVersion(request.PresetId) {
		return reply.ServiceFailure(problem.Invalid("invalid config patch schema version for preset"))
	}
	if request.BaseRevision == 0 && (request.PresetId == "" || request.PresetId == "default") {
		return reply.ServiceFailure(problem.Invalid("base_revision is required"))
	}

	// 2. 已提交的部分随错误一起返回，调用方可据此核对实际写入范围。
	result, err := s.PatchOwn(ctx, caller, request.BaseRevision, request.PresetId, request.PatchJson)
	if result.State != "applied" {
		if err != nil {
			return reply.ServiceFailure(err)
		}
		if result.ErrorMessage != "" {
			return reply.ServiceFailure(problem.Precondition(result.ErrorMessage))
		}
		return reply.ServiceFailure(problem.Precondition("config operation state: " + result.State))
	}
	response := reply.ServiceResponse(&pb.ConfigPatchResponse{Revision: result.Revision, ChangedPaths: result.ChangedPaths})
	if result.ErrorMessage != "" {
		err = errors.Join(err, errors.New(result.ErrorMessage))
	}
	if err != nil {
		response.Err = reply.ServiceFailure(err).Err
	}
	return response
}
