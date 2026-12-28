// Package session 在组件装配完成后开放固定服务和本 Session 的 Adapter 私有服务。
package session

import (
	"context"
	"errors"
	"slices"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// AdapterServices 列出仅在所属 Adapter 连接上分流的私有服务，注册与请求分流共用此清单。
func AdapterServices() [3]string {
	return [...]string{wire.ServiceCoreAdapterDeliver, wire.ServiceCoreAdapterCursor, wire.ServiceCoreAdapterStatus}
}

// Attachment 对一个代次发布一次装配结果，清理与正常启动共享同一个完成信号。
type Attachment struct {
	once  sync.Once
	ready chan struct{}
	err   error
}

// Complete 发布首个装配结果，握手前退出时没有等待者。
func (a *Attachment) Complete(err error) {
	if a.ready != nil {
		a.once.Do(func() { a.err = err; close(a.ready) })
	}
}

// Bind 在启动读循环前绑定共享入口及可选的 Adapter 私有入口。
func (a *Attachment) Bind(activity bool, bound, private wire.Handler, observeRejected func(context.Context, *wire.Inbound, string, pb.ErrorCode)) wire.Handler {
	a.ready = make(chan struct{})
	shared := func(ctx context.Context, in *wire.Inbound) wire.Response {
		reject := func(code pb.ErrorCode, message string) wire.Response {
			observeRejected(ctx, in, "session_attachment", code)
			return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
		}
		if activity || in.Target == wire.ServiceToolSyncOperations || in.Target == wire.ServiceToolOperationPolicies {
			select { // 发布装配结果后再读取本次 Instance，覆盖插件主动发起的所有业务。
			case <-a.ready:
			case <-ctx.Done():
				return reject(pb.ErrorCode_ERROR_CODE_CANCELLED, ctx.Err().Error())
			}
			if a.err != nil {
				return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "plugin Session could not attach")
			}
		}

		switch in.Target {
		case wire.ServiceTaskSet, wire.ServiceTaskCancel, wire.ServiceTaskList, wire.ServiceJobPause, wire.ServiceJobResume, wire.ServiceJobStatus:
			// ACTIVATED 后读循环立即接纳请求；等待本 Session 装配，避免首请求越过发布。
			select {
			case <-a.ready:
				if a.err != nil {
					return reject(pb.ErrorCode_ERROR_CODE_INTERNAL, "task services could not attach this Session")
				}
			case <-ctx.Done():
				code := pb.ErrorCode_ERROR_CODE_CANCELLED
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
				}
				return reject(code, "task service ended while waiting for Session attachment")
			}
		}
		return bound(ctx, in)
	}

	if private == nil {
		return shared
	}
	names := AdapterServices()
	return func(ctx context.Context, in *wire.Inbound) wire.Response {
		if slices.Contains(names[:], in.Target) {
			return private(ctx, in)
		}
		return shared(ctx, in)
	}
}
