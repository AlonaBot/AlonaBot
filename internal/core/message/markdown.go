package message

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
)

const markdownCapability = "message.markdown"

func (s *Service) renderMarkdown(ctx context.Context, chain *pb.MessageChain, target *pb.Target) (*pb.MessageChain, *pb.ErrorInfo) {
	var generic, native bool
	var scan func(*pb.MessageChain)
	scan = func(c *pb.MessageChain) {
		for _, segment := range c.GetSegments() {
			generic = generic || segment.GetMarkdown() != nil
			native = native || segment.GetText().GetFormat() == pb.TextFormat_TEXT_FORMAT_MARKDOWN
			for _, item := range segment.GetForward().GetItems() {
				scan(item.GetChain())
			}
		}
	}
	scan(chain)
	if !generic {
		return chain, nil
	}
	if native {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "generic Markdown and platform-native Markdown cannot be mixed"}
	}
	instance, ok := s.adapters.Get(target.GetAdapterInstanceId())
	if !ok {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is unavailable"}
	}
	supported := false
	for _, capability := range instance.Capabilities() {
		if capability.Name == markdownCapability && capability.Supported {
			supported = true
		}
	}
	if !supported {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter instance does not support message.markdown"}
	}
	// Markdown 会在格式门禁前转为富文本，先按原格式核对其专属策略。
	var policy pb.MessageDescription
	if describer, ok := instance.(adapter.MessageDescriber); ok {
		description, safe := describer.DescribeMessage(ctx)
		if safe != nil {
			return nil, safe
		}
		for _, format := range description.GetFormats() {
			if format.GetName() == "markdown" {
				policy.Formats = append(policy.Formats, format)
			}
		}
	}
	if safe := checkDeclaredFormats(&policy, chain); safe != nil {
		return nil, safe
	}
	rendered, err := markdown.RichChain(chain)
	if err != nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: err.Error()}
	}
	return rendered, nil
}
