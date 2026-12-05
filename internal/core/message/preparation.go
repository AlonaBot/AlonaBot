package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"google.golang.org/protobuf/proto"
)

// validateResources 归一化 chain 的引用与渲染内容，再核对实例冻结的格式策略。
func (s *Service) validateResources(ctx context.Context, target *pb.Target, instance adapter.Instance, chain *pb.MessageChain) *pb.ErrorInfo {
	if safe := s.checkChain(ctx, chain, target, instance); safe != nil {
		return safe
	}
	return s.checkFormatPolicies(ctx, instance, chain, target)
}

// checkFormatPolicies 校验标准及扩展资源的冻结策略；Schema 规范化可能更新扩展的 JSON 字段。
func (s *Service) checkFormatPolicies(ctx context.Context, instance adapter.Instance, chain *pb.MessageChain, target *pb.Target) *pb.ErrorInfo {
	if describer, ok := instance.(adapter.MessageDescriber); ok {
		description, safe := describer.DescribeMessage(ctx)
		if safe != nil {
			return safe
		}
		if err := adapter.InstanceDefinitions(instance).CheckFormats(chain, target, description, false); err != nil {
			return resourceValidationError(err)
		}
	}
	return nil
}

// authorizeResources 复制已校验链，将可信来源和清除 token 后的键盘写入副本。
// 失败时不交付部分副本，也不签发令牌或获取租约。
func (s *Service) authorizeResources(ctx context.Context, caller router.Caller, target *pb.Target, instance adapter.Instance, chain *pb.MessageChain) (*pb.MessageChain, bool, *pb.ErrorInfo) {
	// 1. 在独占副本内投影可信来源及未签发按钮，原链继续供 Hook 归属比较。
	prepared := proto.CloneOf(chain)
	needsPreparation := false
	err := s.walkResources(instance, prepared, target, adapter.ResourceVisitor{
		Media: func(source *pb.MediaSource) error {
			trusted, err := s.checkSource(ctx, caller, target, instance, source)
			if err != nil {
				return err
			}
			source.Source = trusted.Source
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
		Buttons: func(buttons *pb.ButtonsSegment) error {
			needsPreparation = true
			for _, row := range buttons.GetRows() {
				for _, button := range row.GetButtons() {
					button.CoreToken = nil
				}
			}
			return nil
		},
	})
	if err != nil {
		return nil, false, messageQueryError(err)
	}

	// 2. 只在全部资源通过且请求仍有效时交付副本和准备标记。
	if err := ctx.Err(); err != nil {
		return nil, false, messageQueryError(err)
	}
	return prepared, needsPreparation, nil
}

// checkPreparation 只在随后要准备受管媒体或按钮时调用组合预检，保留平台的安全错误。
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
	// 1. 将已取得租约的释放权交给调用者，部分失败也返回同一释放入口。
	var releases []func()
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}

	// 2. 按冻结定义替换受管来源，错误或取消时保留此前取得的租约供统一释放。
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
