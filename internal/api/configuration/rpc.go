package configuration

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	reply "github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// RPCHandler 将来自 Session 的插件身份、目标配置文件和基础版本交给配置编辑器。
type RPCHandler struct {
	PatchOwn func(ctx context.Context, caller router.Caller, baseRevision uint64, profileID string, patch []byte) (apply.Result, error)
}

// Register 注册更新调用插件自身配置的固定服务。
func (s *RPCHandler) Register(mux *router.Mux) {
	mux.Handle(wire.ServiceConfigPatch, s.callConfigPatch)
}

// callConfigPatch 从可信 Session 取得组件与代次。管理操作可能正在等待当前调用排空，因此只尝试获取包锁。
func (s *RPCHandler) callConfigPatch(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 验证补丁的载荷和秘密边界。
	request := &pb.ConfigPatchRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != 1 {
		return reply.ServiceFailure(problem.Invalid("invalid config patch payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return reply.ServiceFailure(problem.Invalid("decode config patch: " + err.Error()))
	}
	if request.BaseRevision == 0 && (request.ProfileId == "" || request.ProfileId == "default") {
		return reply.ServiceFailure(problem.Invalid("base_revision is required"))
	}
	result, err := s.PatchOwn(ctx, caller, request.BaseRevision, request.ProfileId, request.PatchJson)
	if err != nil {
		return reply.ServiceFailure(err)
	}
	if result.State != "applied" {
		if result.ErrorMessage != "" {
			return reply.ServiceFailure(problem.Precondition(result.ErrorMessage))
		}
		return reply.ServiceFailure(problem.Precondition("config operation state: " + result.State))
	}
	response := reply.ServiceResponse(&pb.ConfigPatchResponse{Revision: result.Revision, ChangedPaths: result.ChangedPaths})
	if result.ErrorMessage != "" {
		response.Err = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: result.ErrorMessage}
	}
	return response
}
