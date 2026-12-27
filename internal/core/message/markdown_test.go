package message_test

import (
	"context"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/memory"
	"github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

type markdownCapableAdapter struct {
	*memory.Adapter
}

func (a *markdownCapableAdapter) Capabilities() []*pb.Capability {
	return append(a.Adapter.Capabilities(), &pb.Capability{Name: "message.markdown", Version: 1, Supported: true})
}

func TestMarkdownAutoFallbackAndRichRendering(t *testing.T) {
	ctx := context.Background()
	store, err := state.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	const pluginID = "markdown-tester"
	if err := store.Component.AddInstall(ctx, component.Install{
		Role:        component.RolePlugin,
		PluginID:    pluginID,
		Source:      "dev-local",
		Entrypoint:  "unused",
		BuildDigest: []byte{1},
	}); err != nil {
		t.Fatal(err)
	}

	plainPlatform := memory.New("memory", "plain", "account-plain")
	richBase := memory.New("memory", "rich", "account-rich")
	richPlatform := &markdownCapableAdapter{Adapter: richBase}

	registry := adapter.NewRegistry()
	if err := registry.Add(plainPlatform); err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(richPlatform); err != nil {
		t.Fatal(err)
	}

	service := message.New(registry, router.New(router.Options{}), policy.New(store), nil, nil, tune.Defaults().RequestTimeout, nil)
	caller := router.Caller{PluginID: pluginID}

	sendMarkdown := func(target *pb.Target, md string) wire.Response {
		req := &pb.SendRequest{
			To: target,
			Chain: &pb.MessageChain{
				Segments: []*pb.Segment{{Data: &pb.Segment_Markdown{Markdown: &pb.MarkdownSegment{Content: md}}}},
			},
		}
		raw, err := proto.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return service.Send(ctx, caller, &wire.Inbound{
			Target: wire.ServiceSend,
			Payload: wire.Payload{
				Encoding:      pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF,
				SchemaID:      validate.SchemaID(req),
				SchemaVersion: 1,
				Bytes:         raw,
			},
		}).Response
	}

	plainTarget := &pb.Target{AdapterId: "memory", AdapterInstanceId: "plain", AccountId: "account-plain", ChatId: "group:1"}
	richTarget := &pb.Target{AdapterId: "memory", AdapterInstanceId: "rich", AccountId: "account-rich", ChatId: "group:2"}

	// 1. 不支持 message.markdown 的平台自动降级为纯文本。
	resp := sendMarkdown(plainTarget, "**Hello** `world`")
	if resp.Err != nil {
		t.Fatalf("expected auto-fallback to succeed, got error: %v", resp.Err)
	}
	sentPlain := plainPlatform.Sent()
	if len(sentPlain) != 1 {
		t.Fatalf("expected 1 sent message on plain adapter, got %d", len(sentPlain))
	}
	plainSeg := sentPlain[0].Chain.GetSegments()[0].GetText()
	if plainSeg == nil || plainSeg.GetText() != "Hello world" || len(plainSeg.GetEntities()) != 0 || plainSeg.GetCoreMarkdown() {
		t.Fatalf("unexpected degraded segment: %#v", plainSeg)
	}

	// 2. 不支持 message.markdown 的平台编辑消息时同样自动降级为纯文本。
	editReq := &pb.EditRequest{
		To:                plainTarget,
		PlatformMessageId: "1",
		Chain: &pb.MessageChain{
			Segments: []*pb.Segment{{Data: &pb.Segment_Markdown{Markdown: &pb.MarkdownSegment{Content: "**Updated** `v2`"}}}},
		},
	}
	editRaw, err := proto.Marshal(editReq)
	if err != nil {
		t.Fatal(err)
	}
	editResp := service.Edit(ctx, caller, &wire.Inbound{
		Target: wire.ServiceEdit,
		Payload: wire.Payload{
			Encoding:      pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF,
			SchemaID:      validate.SchemaID(editReq),
			SchemaVersion: 1,
			Bytes:         editRaw,
		},
	}).Response
	if editResp.Err != nil {
		t.Fatalf("expected edit auto-fallback to succeed, got error: %v", editResp.Err)
	}
	sentPlain = plainPlatform.Sent()
	editSeg := sentPlain[len(sentPlain)-1].Chain.GetSegments()[0].GetText()
	if editSeg == nil || editSeg.GetText() != "Updated v2" || len(editSeg.GetEntities()) != 0 || editSeg.GetCoreMarkdown() {
		t.Fatalf("unexpected degraded edit segment: %#v", editSeg)
	}

	// 3. 支持 message.markdown 的平台正常渲染富文本实体并保留 CoreMarkdown 归属。
	resp = sendMarkdown(richTarget, "**Hello** `world`")
	if resp.Err != nil {
		t.Fatalf("expected rich markdown send to succeed, got error: %v", resp.Err)
	}
	sentRich := richBase.Sent()
	if len(sentRich) != 1 {
		t.Fatalf("expected 1 sent message on rich adapter, got %d", len(sentRich))
	}
	richSeg := sentRich[0].Chain.GetSegments()[0].GetText()
	if richSeg == nil || richSeg.GetText() != "Hello world" || len(richSeg.GetEntities()) != 2 || !richSeg.GetCoreMarkdown() {
		t.Fatalf("unexpected rich segment: %#v", richSeg)
	}

	// 4. 支持 message.markdown 的平台遇到图片或原始 HTML 时仍返回 UNSUPPORTED。
	for _, unsupported := range []string{"![img](https://example.com/a.png)", "<b>raw html</b>"} {
		resp = sendMarkdown(richTarget, unsupported)
		if resp.Err == nil || resp.Err.GetCode() != pb.ErrorCode_ERROR_CODE_UNSUPPORTED {
			t.Fatalf("expected UNSUPPORTED for %q on markdown-capable adapter, got %v", unsupported, resp.Err)
		}
	}
}
