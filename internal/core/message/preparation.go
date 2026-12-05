package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"google.golang.org/protobuf/proto"
)

// authorizeResources 在副本上核对完整确定性约束，只有该副本接收可信 MIME。
func (s *Service) authorizeResources(ctx context.Context, caller router.Caller, target *pb.Target, instance adapter.Instance, chain *pb.MessageChain) (*pb.MessageChain, bool, *pb.ErrorInfo) {
	if safe := s.checkChain(ctx, chain, target, instance); safe != nil {
		return nil, false, safe
	}
	if describer, ok := instance.(adapter.MessageDescriber); ok {
		description, safe := describer.DescribeMessage(ctx)
		if safe != nil {
			return nil, false, safe
		}
		if safe := s.checkResourceFormats(instance, description, chain, target); safe != nil {
			return nil, false, safe
		}
	}
	prepared := proto.CloneOf(chain)
	needsPreparation := false
	err := s.walkResources(instance, prepared, target, adapter.ResourceVisitor{
		Chain: func(chain *pb.MessageChain, _ *pb.Target) error {
			return resourceError(checkExtensions(instance, chain))
		},
		Media: func(source *pb.MediaSource) error {
			trusted, err := s.checkSource(ctx, caller, target, source)
			if err != nil {
				return err
			}
			source.Mime = trusted.Mime
			switch source.GetSource().(type) {
			case *pb.MediaSource_MediaRef, *pb.MediaSource_IncomingRef:
				needsPreparation = true
				if _, ok := instance.(adapter.MediaSession); !ok {
					return resourceError(&pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter instance does not support media tokens"})
				}
			}
			return nil
		},
		Buttons: func(*pb.ButtonsSegment) error { needsPreparation = true; return nil },
	})
	if err != nil {
		return nil, false, messageQueryError(err)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, messageQueryError(err)
	}
	return prepared, needsPreparation, nil
}

func (s *Service) checkPreparation(ctx context.Context, instance adapter.Instance, target *pb.Target, chain *pb.MessageChain, needed bool) *pb.ErrorInfo {
	if !needed {
		return nil
	}
	if checker, ok := instance.(adapter.MessageChecker); ok {
		status, safe := checker.CheckMessage(ctx, target, chain)
		if safe != nil {
			return safe
		}
		if status == pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED {
			return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter rejected message combination"}
		}
	}
	return nil
}

// leaseResources 与请求预算共用期限；调用者在错误与成功路径都释放已取得的租约。
func (s *Service) leaseResources(ctx context.Context, caller router.Caller, target *pb.Target, instance adapter.Instance, chain *pb.MessageChain) (func(), error) {
	var releases []func()
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	deadline, _ := ctx.Deadline() // Send/Edit 的 requestContext 已固定请求期限。
	err := s.walkResources(instance, chain, target, adapter.ResourceVisitor{Media: func(source *pb.MediaSource) error {
		switch source.GetSource().(type) {
		case *pb.MediaSource_MediaRef, *pb.MediaSource_IncomingRef:
		default:
			return nil
		}
		reader := instance.(adapter.MediaSession) // authorizeResources 已在副作用之前核对接口。
		prepared, done, err := s.lease(ctx, caller, reader.MediaSessionKey(), target, source, deadline)
		if err != nil {
			return err
		}
		releases = append(releases, done)
		source.Source = prepared.Source
		source.Mime = prepared.Mime
		return nil
	}})
	if err == nil {
		err = ctx.Err()
	}
	return release, err
}
