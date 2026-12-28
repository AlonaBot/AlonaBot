package remote

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// DescribeMessage 从当前 Session 的声明和实例能力生成可用于发送的格式列表。
// 只接收的扩展仍可通过 Discover 查看，但不会出现在这里。
// ctx 结束或实例更换时返回错误，不使用上一次运行的数据。
func (i *instance) DescribeMessage(ctx context.Context) (*pb.MessageDescription, *pb.ErrorInfo) {
	// 1. 在锁内确认原实例仍然在线，并从同一次运行取声明和能力。
	// 这样重连前的声明不会和重连后的实例能力混用。
	if err := ctx.Err(); err != nil {
		return nil, messageCheckError(err)
	}
	p := i.process
	p.mu.Lock()
	defer p.mu.Unlock()
	if !i.running || p.session == nil || p.session.Session != i.session || p.instances[i.id] != i {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is unavailable"}
	}

	// 2. 以注册声明为起点，按这个实例的能力生成发送目录。
	// 注册支持不意味着每个实例都支持；明确禁用的格式和仅接收的扩展不能作为可发送格式。
	descriptor := p.session.Adapter
	description := &pb.MessageDescription{}
	for _, f := range descriptor.GetMessageFormats() {
		format := proto.CloneOf(f)
		capabilityName := validate.FormatCapability(format.Name)
		if p.opt.FixtureCapabilities && format.Status == pb.SupportStatus_SUPPORT_STATUS_SUPPORTED {
			// 套件只列出账号启用的能力，和平台共用的格式全集分开。
			if !i.fixtureSupportsFormat(capabilityName) {
				format.Status = pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
			}
		}
		for _, capability := range i.capabilities {
			if capability.Version != 1 {
				continue
			}
			if capability.Name == capabilityName && !capability.Supported {
				format.Status = pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
			}
			if p.opt.FixtureCapabilities && format.TextLimit == nil && capability.Name == adapterops.SendCapability && capability.TextLimit != nil && (format.Name == "text" || format.Name == "markdown") {
				format.TextLimit = proto.CloneOf(capability.TextLimit)
			}
		}
		description.Formats = append(description.Formats, format)
	}
	// 一个扩展可以只用来接收消息。这里只列出声明可以发送的扩展。
	for _, e := range descriptor.GetExtensions() {
		if !e.Outbound {
			continue
		}
		status := pb.SupportStatus_SUPPORT_STATUS_SUPPORTED
		if p.opt.FixtureCapabilities && !i.fixtureSupportsFormat(adapterops.SendCapability) {
			status = pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
		}
		description.Extensions = append(description.Extensions, &pb.MessageFormat{Name: e.Name, Version: e.Version, Status: status, Description: e.Description, SchemaJson: e.SchemaJson, ExampleJson: e.ExampleJson, AdapterId: descriptor.AdapterId})
	}
	for _, r := range descriptor.GetMessageCombinations() {
		description.Combinations = append(description.Combinations, proto.CloneOf(r))
	}

	// 3. 没有单独声明文本或 Markdown 时，仍让调用方拿到已知的长度限制。
	// 只知道限额不等于知道能否发送，支持状态保持 unknown。
	for _, capability := range i.capabilities {
		if capability.Name != adapterops.SendCapability || capability.Version != 1 || capability.TextLimit == nil {
			continue
		}
		for _, name := range []string{"text", "markdown"} {
			found := false
			for _, format := range description.Formats {
				if format.Name == name {
					found = true
					break
				}
			}
			if !found {
				description.Formats = append(description.Formats, &pb.MessageFormat{Name: name, Version: 1, TextLimit: proto.CloneOf(capability.TextLimit)})
			}
		}
	}
	return description, nil
}

// fixtureSupportsFormat 将套件账号的显式能力映射为格式支持，独立媒体与提及复用通用发送能力。
func (i *instance) fixtureSupportsFormat(name string) bool {
	switch name {
	case "message.image", "message.mention", "message.video", "message.file":
		// 这些独立片段使用套件的通用发送能力。
		name = adapterops.SendCapability
	}
	var send, format bool
	for _, capability := range i.capabilities {
		if capability.Version == 1 && capability.Supported {
			send = send || capability.Name == adapterops.SendCapability
			format = format || capability.Name == name
		}
	}
	return send && format
}

// CheckMessage 从真实操作目录确认可选接口，并在原 Session 与代次内调用。
func (i *instance) CheckMessage(ctx context.Context, target *pb.Target, chain *pb.MessageChain) (pb.SupportStatus, *pb.ErrorInfo) {
	// 1. 从运行实例的操作目录确认接口，缺省时返回 unknown。
	operations, err := i.Operations(ctx)
	if err != nil {
		return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED, messageCheckError(err)
	}
	operation, _ := adapterops.Find(adapterops.CheckMessageName)
	supported := false
	for _, declared := range operations.Operations {
		if declared.Name == operation.Name && declared.Version == 1 {
			supported = true
			break
		}
	}
	if !supported {
		return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED, nil
	}

	// 2. 不持进程状态锁发起 RPC，允许 Adapter 回调 Core；有效状态与错误同时保留。
	request, err := payload(&pb.AdapterSendRequest{InstanceId: i.id, InstanceGeneration: i.generation, Target: target, Chain: chain})
	if err != nil {
		return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED, messageCheckError(err)
	}
	response, callError := i.session.Call(ctx, wire.Request{Target: wire.ServiceAdapterCheckMessage, Payload: request})
	result := &pb.CheckMessageResponse{}
	if response.Payload.SchemaID != "" {
		if err := decode(response.Payload, result); err != nil {
			return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED, messageCheckError(err)
		}
	} else if response.Err == nil && callError == nil {
		return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "adapter check response is missing"}
	}
	if response.Err != nil {
		return result.Status, response.Err
	}
	if callError != nil {
		return result.Status, messageCheckError(callError)
	}
	if _, ok := pb.SupportStatus_name[int32(result.Status)]; !ok {
		return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "invalid adapter check status"}
	}

	// 3. 成功响应须来自仍登记的实例，避免采用重启前的结果。
	p := i.process
	p.mu.Lock()
	current := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	p.mu.Unlock()
	if !current {
		return pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance changed during message check"}
	}
	return result.Status, nil
}

// messageCheckError 将格式探测失败转换为调用方可见的安全错误。
func messageCheckError(err error) *pb.ErrorInfo {
	var call *wire.CallError
	if errors.As(err, &call) {
		return call.ErrorInfo
	}
	code := pb.ErrorCode_ERROR_CODE_INTERNAL
	if errors.Is(err, context.Canceled) {
		code = pb.ErrorCode_ERROR_CODE_CANCELLED
	} else if errors.Is(err, context.DeadlineExceeded) {
		code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
	}
	return &pb.ErrorInfo{Code: code, SafeMessage: err.Error()}
}
