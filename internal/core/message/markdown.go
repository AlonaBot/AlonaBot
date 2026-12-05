package message

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"google.golang.org/protobuf/proto"
)

const markdownCapability = "message.markdown"

// renderMarkdown 按原格式检查通用 Markdown，再渲染为带格式归属的文本；入参保持原值。
func (s *Service) renderMarkdown(ctx context.Context, chain *pb.MessageChain, target *pb.Target) (*pb.MessageChain, *pb.ErrorInfo) {
	// 1. 递归识别通用与原生格式，普通文本沿用原链，混用时拒绝。
	var generic, native bool
	var scan func(*pb.MessageChain)
	scan = func(c *pb.MessageChain) {
		for _, segment := range c.GetSegments() {
			generic = generic || segment.GetMarkdown() != nil || segment.GetText().GetCoreMarkdown()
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

	// 2. 从目标实例核对 Markdown 能力及专属策略。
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

	// 3. Core 实际渲染新增 Markdown 并写入归属，已渲染文本保持原值。
	rendered, err := markdown.RichChain(chain)
	if err != nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: err.Error()}
	}
	return rendered, nil
}

// visitMarkdownTexts 按消息顺序访问 chain 及嵌套转发中的文本。
func visitMarkdownTexts(chain *pb.MessageChain, visit func(*pb.TextSegment)) {
	for _, segment := range chain.GetSegments() {
		if text := segment.GetText(); text != nil {
			visit(text)
		}
		for _, item := range segment.GetForward().GetItems() {
			visitMarkdownTexts(item.GetChain(), visit)
		}
	}
}

// clearMarkdownOrigins 清除 chain 及嵌套文本中调用方提供的 Core 格式归属，其余字段保持原值。
func clearMarkdownOrigins(chain *pb.MessageChain) {
	visitMarkdownTexts(chain, func(text *pb.TextSegment) { text.CoreMarkdown = false })
}

// restoreEquivalentMarkdownOrigins 清除 current 的外部格式归属，再从 previous 恢复可追溯的原文本归属。
// 整链等值时按原位置恢复；改链后只恢复两侧均唯一且内容、格式和实体完全相同的文本，其余字段保持原值。
func restoreEquivalentMarkdownOrigins(previous, current *pb.MessageChain) {
	// 1. 每份 Hook 回包都重新建立归属，先移除外部标记并收集原始文本。
	before := proto.CloneOf(previous)
	var origins []bool
	var sources, texts []*pb.TextSegment
	visitMarkdownTexts(before, func(text *pb.TextSegment) {
		origins = append(origins, text.CoreMarkdown)
		sources = append(sources, text)
	})
	clearMarkdownOrigins(before)
	clearMarkdownOrigins(current)
	visitMarkdownTexts(current, func(text *pb.TextSegment) { texts = append(texts, text) })

	// 2. 内容与层次等值的往返保留原位置，包括同文但归属不同的文本。
	if proto.Equal(before, current) {
		for index, text := range texts {
			text.CoreMarkdown = origins[index]
		}
		return
	}

	// 3. 移动或重建后的文本须能唯一对应原文；新增或改写的 Markdown 由显式片段重新渲染。
	sourceCount, currentCount := make(map[string]int), make(map[string]int)
	sourceIndex := make(map[string]int)
	for index, source := range sources {
		sourceCount[source.Text]++
		sourceIndex[source.Text] = index
	}
	for _, text := range texts {
		currentCount[text.Text]++
	}
	for _, text := range texts {
		if sourceCount[text.Text] != 1 || currentCount[text.Text] != 1 {
			continue
		}

		index := sourceIndex[text.Text]
		if origins[index] && proto.Equal(sources[index], text) {
			text.CoreMarkdown = true
		}
	}
}
