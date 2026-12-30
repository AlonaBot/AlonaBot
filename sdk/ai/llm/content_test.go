package llm_test

import (
	"testing"

	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/ai/llm"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// TestMediaBoundary checks that invalid roles precede grants and quoted text stays separate.
func TestMediaBoundary(t *testing.T) {
	image := ai.Image(ai.MediaPart{Token: "original", MIME: "image/png"})
	input := llm.Request{Messages: []llm.Message{llm.User([]ai.Part{image}), {Role: "invalid", Content: []ai.Part{ai.Text("invalid")}}}}
	if _, err := llm.Prepare(t.Context(), input); errcode.Of(err) != errcode.InvalidArgument {
		t.Fatalf("invalid role should fail before grant: %v", err)
	}
	copy := image.Clone()
	copy.Media.Token = "changed"
	if image.Media.Token != "original" {
		t.Fatal("callback mutation changed original token")
	}
	parts := ai.Parts(message.Chain{message.ReferenceSegment{Snapshot: &message.ForwardItem{Chain: message.Chain{message.Text("delete")}}}, message.Text("view")})
	if len(parts) != 3 || !parts[0].Quoted || parts[2].Quoted || parts[2].Text != "view" {
		t.Fatalf("lost quote boundary: %+v", parts)
	}
}
