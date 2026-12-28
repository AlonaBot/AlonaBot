package slots

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// NotifyProfileOverrides 从新快照读取有效覆盖并通知在线 Session。
// 失败时，只有 ctx 对应该 Session 上仍在途的请求，才等该请求的响应写出后关闭。
// 其他情况立即关闭，例如由 HTTP 管理请求触发的更新。
func (a *Controller) NotifyProfileOverrides(ctx context.Context, id string) error {
	return a.Queue.Do(ctx, func(ctx context.Context) error { return a.notifyProfileOverrides(ctx, id) })
}

// notifyProfileOverrides 在运行队列内向当前 Session 交付覆盖并处理失败。
func (a *Controller) notifyProfileOverrides(ctx context.Context, id string) (err error) {
	plugin, online := a.Bindings.Router.Plugin(id)
	if !online || !plugin.Activated() {
		return nil
	}
	current := a.Registry.Instance(id)
	if current == nil {
		return nil
	}
	defer func() {
		if err != nil {
			current.Session.CloseAfterResponse(ctx, err)
		}
	}()

	// 1. 读取同一次操作的有效集合，离线插件在下次 launch.Bootstrap 接收。
	schema, err := profile.ReadActiveSchema(ctx, a.Registry.store.Component, id, a.Registry.ProfileSchema)
	if err != nil {
		return err
	}
	raw, err := profile.ReadOverridesJSON(ctx, a.Registry.store, a.settings, id, schema)
	if err != nil {
		return err
	}
	request := &pb.ProfileSetOverridesRequest{ProfileOverridesJson: string(raw)}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return err
	}

	// 2. 等待完整替换确认；任何发送、业务或协议错误沿原 Session 退出路径处理。
	response, err := plugin.Call(ctx, wire.Request{Target: wire.ServiceProfileSetOverrides, RejectOversize: true, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: encoded}})
	if err != nil {
		return err
	}
	if response.Err != nil {
		return &wire.CallError{ErrorInfo: response.Err}
	}
	reply := &pb.ProfileSetOverridesResponse{}
	if response.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || response.Payload.SchemaID != validate.SchemaID(reply) || response.Payload.SchemaVersion != 1 {
		return errors.New("invalid profile overrides response metadata")
	}
	return proto.Unmarshal(response.Payload.Bytes, reply)
}

// NotifyLogLevel 向已激活组件发送日志级别更新，并校验原 Session 确认的回包。
func (c *Controller) NotifyLogLevel(ctx context.Context, id string, level pb.LogLevel) error {
	return c.Queue.Do(ctx, func(ctx context.Context) error {
		plugin, ok := c.Bindings.Router.Plugin(id)
		if !ok || !plugin.Activated() {
			return nil
		}
		request := &pb.LogSetLevelRequest{Level: level}
		encoded, err := proto.Marshal(request)
		if err != nil {
			return err
		}
		response, err := plugin.Call(ctx, wire.Request{Target: wire.ServiceLogSetLevel, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: encoded}})
		if err != nil {
			return err
		}
		if response.Err != nil {
			return &wire.CallError{ErrorInfo: response.Err}
		}
		reply := &pb.LogSetLevelResponse{}
		if response.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || response.Payload.SchemaID != validate.SchemaID(reply) || response.Payload.SchemaVersion != 1 {
			return errors.New("invalid log level response metadata")
		}
		return proto.Unmarshal(response.Payload.Bytes, reply)
	})
}
