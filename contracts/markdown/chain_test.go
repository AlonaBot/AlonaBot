package markdown_test

import (
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

func TestPlainChainDegradesMarkdownWithoutMutatingInput(t *testing.T) {
	original := &pb.MessageChain{
		Segments: []*pb.Segment{
			{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "prefix "}}},
			{Data: &pb.Segment_Markdown{Markdown: &pb.MarkdownSegment{Content: "**bold** and `code`"}}},
			{Data: &pb.Segment_Forward{Forward: &pb.ForwardSegment{
				Items: []*pb.ForwardItem{{
					Chain: &pb.MessageChain{
						Segments: []*pb.Segment{
							{Data: &pb.Segment_Markdown{Markdown: &pb.MarkdownSegment{Content: "- **nested**"}}},
						},
					},
				}},
			}}},
		},
	}

	got := markdown.PlainChain(original)
	if got == original {
		t.Fatal("expected PlainChain to return a cloned chain when degrading markdown")
	}
	if original.Segments[1].GetMarkdown() == nil {
		t.Fatal("expected original input segment to remain Markdown")
	}
	if gotText := got.Segments[1].GetText(); gotText == nil || gotText.GetText() != "bold and code" || len(gotText.GetEntities()) != 0 || gotText.GetCoreMarkdown() {
		t.Fatalf("unexpected degraded top-level segment: %#v", got.Segments[1])
	}
	nested := got.Segments[2].GetForward().GetItems()[0].GetChain().GetSegments()[0].GetText()
	if nested == nil || nested.GetText() != "- nested" || len(nested.GetEntities()) != 0 || nested.GetCoreMarkdown() {
		t.Fatalf("unexpected degraded nested forward segment: %#v", nested)
	}
}

func TestPlainChainReturnsInputWhenNoMarkdownPresent(t *testing.T) {
	original := &pb.MessageChain{
		Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "plain"}}}},
	}
	if got := markdown.PlainChain(original); got != original {
		t.Fatal("expected PlainChain to return original pointer when no markdown segments exist")
	}
}

func TestPlainTextStripsHeadingHashes(t *testing.T) {
	got := markdown.PlainText("### Available Chat Models\n\n- **gpt-5**\n- `claude`")
	want := "Available Chat Models\n\n- gpt-5\n- claude"
	if got != want {
		t.Fatalf("PlainText =\n%q\nwant:\n%q", got, want)
	}
}
