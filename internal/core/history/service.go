package history

import (
	"context"
	"log/slog"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const (
	archiveOperationFailed = "message archive operation failed"
	archiveWriteFailed     = "message archive write failed"
)

type service struct {
	store     *Store
	instances *adapter.Registry
	policy    *policy.Policy
}
type reader interface {
	History(context.Context, *pb.HistoryRequest, bool) (*pb.HistoryPage, *pb.ErrorInfo)
}

// Register 将本地查询、补拉、能力发现和管理员清除绑定到同一归档。
func (s *Store) Register(m *router.Mux, instances *adapter.Registry, p *policy.Policy) {
	h := service{s, instances, p}
	instances.Archive = s
	for _, name := range []string{wire.ServiceHistoryGet, wire.ServiceHistoryQuery, wire.ServiceHistoryClear, wire.ServiceHistoryPull, wire.ServiceHistorySupport} {
		m.Handle(name, h.call)
	}
}

// failure 保留服务错误码和原因。
func failure(code pb.ErrorCode, reason string) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: reason}}
}

// response 编码归档页面，内部错误仅记录到日志，对外返回固定提示。
// 平台补拉部分成功且归档写入失败时，在平台安全提示后追加写入失败提示。
func response(page *pb.HistoryPage, safe *pb.ErrorInfo, err error) wire.Response {
	if err != nil {
		slog.Error("message archive request failed", "error", err)
		message := archiveOperationFailed
		if safe != nil {
			message = safe.SafeMessage + "\n" + archiveWriteFailed
		}
		safe = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: message}
	}

	if page == nil {
		return wire.Response{Err: safe}
	}

	body, err := proto.Marshal(page)
	if err != nil {
		slog.Error("message archive page encoding failed", "error", err)
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, archiveOperationFailed)
	}

	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(page), SchemaVersion: 1, Bytes: body}, Err: safe}
}

// call 校验请求身份，本地读取与平台补拉分别处理。
func (h service) call(ctx context.Context, _ router.Caller, in *wire.Inbound) wire.Response {
	q := new(pb.HistoryRequest)
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaVersion != 1 || in.Payload.SchemaID != validate.SchemaID(q) {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid history payload")
	}
	if err := proto.Unmarshal(in.Payload.Bytes, q); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	parent, _ := in.ParentAttach.(*router.Invocation)
	if parent != nil && parent.ToolCall && in.Target == wire.ServiceHistoryClear {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tools cannot clear history")
	}
	if in.Target == wire.ServiceHistoryClear {
		return h.clear(ctx, in)
	}
	t, safe := h.instances.Complete(q.Target)
	if safe != nil {
		return wire.Response{Err: safe}
	}
	q.Target = t
	if parent != nil && parent.ToolCall && (parent.Event.GetTarget() == nil || scope(t) != scope(parent.Event.Target)) {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tools can only read current chat history")
	}
	if t.AccountId == "" || t.AdapterId == "" {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "history account is unavailable")
	}
	p, err := h.store.profiles.ArchiveSettings(ctx, t)
	if err != nil {
		return response(nil, nil, err)
	}
	if in.Target == wire.ServiceHistoryPull || in.Target == wire.ServiceHistorySupport {
		return h.pull(ctx, q, p.Enabled, in.Target == wire.ServiceHistorySupport)
	}
	if !p.Enabled {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "message archive is disabled")
	}
	if (in.Target == wire.ServiceHistoryGet) != (q.PlatformMessageId != "") {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid history message id")
	}
	page, err := h.store.query(ctx, q, p)
	if err == nil && in.Target == wire.ServiceHistoryGet && len(page.Records) == 0 {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "archived message not found")
	}
	return response(page, nil, err)
}

// clear 只使用仍在途的父事件提供的目标和管理员身份。
func (h service) clear(ctx context.Context, in *wire.Inbound) wire.Response {
	parent, ok := in.ParentAttach.(*router.Invocation)
	if in.ParentCallID == 0 || !ok || parent == nil || parent.Event.GetTarget() == nil {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "history clear requires an active chat invocation")
	}
	e := parent.Event
	admin, err := h.policy.IsAdmin(ctx, e.GetAdapterId(), e.Actor)
	if err != nil {
		return response(nil, nil, err)
	}
	if !admin {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "history clear requires core admin")
	}
	return response(&pb.HistoryPage{}, nil, h.store.clear(ctx, e.Target))
}

// pull 在调用平台前记录代次，归档关闭时直接交回平台结果。
func (h service) pull(ctx context.Context, q *pb.HistoryRequest, enabled, discover bool) wire.Response {
	t := q.Target
	instance, ok := h.instances.Resolve(ctx, t.AdapterInstanceId)
	if !ok || instance.AccountID() != t.AccountId || instance.AdapterID() != t.AdapterId {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "history instance is unavailable")
	}
	r, ok := instance.(reader)
	if !ok {
		if discover {
			return response(&pb.HistoryPage{Enabled: enabled}, nil, nil)
		}
		return failure(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "platform history is unsupported")
	}
	s := h.store
	s.mu.Lock()
	generation := s.generations[scope(t)]
	s.mu.Unlock()
	page, safe := r.History(ctx, q, discover)
	if page == nil {
		if safe == nil {
			return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "missing history response")
		}
		return wire.Response{Err: safe}
	}
	page.Enabled = enabled
	page.Source = "platform"
	if discover {
		return response(&pb.HistoryPage{Supported: page.Supported, Enabled: enabled}, safe, nil)
	}
	page.Supported = true
	page.Next = nil
	for _, record := range page.Records {
		record.Key = 0
		record.Source = page.Source
		sanitize(record.Chain)
		if record.Deleted || record.Chain == nil {
			return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid platform history record")
		}
	}
	var err error
	if enabled && len(page.Records) > 0 {
		err = s.write(ctx, t, page.Records, false, &generation)
	}
	return response(page, safe, err)
}
