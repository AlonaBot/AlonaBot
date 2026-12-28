package response

import (
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// ServiceFailure 将确认要求和类型化管理错误转换为固定服务的安全错误。
func ServiceFailure(err error) wire.Response {
	code := pb.ErrorCode_ERROR_CODE_INTERNAL
	var confirmation *problem.ErrNeedsConfirm
	var detail *validate.Error
	if errors.As(err, &confirmation) {
		code = pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION
	} else if errors.As(err, &detail) {
		code = detail.Code
	}
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: err.Error()}}
}

// ServiceResponse 编码固定服务的 Protobuf 响应，编码失败时返回错误响应。
func ServiceResponse(message proto.Message) wire.Response {
	encoded, err := proto.Marshal(message)
	if err != nil {
		return ServiceFailure(err)
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: 1, Bytes: encoded}}
}
