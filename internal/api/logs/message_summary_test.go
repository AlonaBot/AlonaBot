package logs_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/logs"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/memory"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	logadmin "github.com/AlonaBot/AlonaBot/internal/core/logging/admin"
	"github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// TestMessageSummarySettings 经认证 API、真实设置文件和发送服务验证消息内容开关立即生效。
func TestMessageSummarySettings(t *testing.T) {
	// 1. 捕获默认 Logger，再装配真实状态库、会话目录与内存平台。
	var console bytes.Buffer
	output, err := logging.Open(logging.Options{Format: logging.FormatText, Level: slog.LevelInfo, Stderr: io.Discard, ConsoleOutput: &console, BufferRecords: 32})
	if err != nil {
		t.Fatal(err)
	}
	before := slog.Default()
	slog.SetDefault(output.Logger())
	t.Cleanup(func() { slog.SetDefault(before) })
	dir := t.TempDir()
	store, err := state.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	file, err := settings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 按真实入站记录路径预置群名，使摘要检查覆盖会话目录查找，而不是测试固定文案。
	const adapterID, instanceID, accountID = "test", "test-instance", "bot"
	if err := store.Chat.RecordAdapterUpdate(t.Context(), "platform", instanceID, nil, []chat.AdapterObservation{{Chat: &chat.Chat{AdapterID: adapterID, ChatID: "group:7890", InstanceID: instanceID, ChatType: contractmessage.ChatNameGroup, Title: "Test group"}}}); err != nil {
		t.Fatal(err)
	}
	registry := adapter.NewRegistry()
	platform := memory.New(adapterID, instanceID, accountID)
	if err := registry.Add(platform); err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{Profiles: profile.Reader{Store: store, Settings: file}, MessageContent: file.LogMessageContent, MenuStore: store, Concurrency: 1, QueueEvents: 1, QueueBytes: 1 << 20})
	sender := message.New(registry, routes, policy.New(store), nil, nil, time.Minute, nil)
	token, err := auth.InitToken(t.Context(), store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	endpoints := http.NewServeMux()
	(&logs.Handler{
		Admin:   &logadmin.Service{Store: store.Component, Settings: file, Levels: output.Levels()},
		Records: output,
	}).Register(endpoints)
	handler := authentication.Require(endpoints)
	request := func(method, body string) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/logs/message-content", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
		return strings.TrimSpace(w.Body.String())
	}
	if got := request(http.MethodGet, ""); got != `{"message_content":true}` {
		t.Fatalf("default content setting: %s", got)
	}

	// 2. 同一发送入口跨开关更新输出，平台收到的文字保持完整。
	target := &pb.Target{AdapterId: adapterID, AdapterInstanceId: instanceID, AccountId: accountID, ChatId: "group:7890"}
	chain := &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "Hello"}}}}}
	routes.Start()
	if err := routes.Deliver(t.Context(), &pb.Event{
		EventType: "message.created", AdapterId: proto.String(adapterID), AdapterInstanceId: proto.String(instanceID), Target: target,
		Actor:        &pb.Actor{ExternalUserId: "111", DisplayName: proto.String("Alice")},
		EventPayload: &pb.EventPayload{Kind: &pb.EventPayload_MessageCreated{MessageCreated: &pb.MessageCreatedPayload{Chain: chain}}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := routes.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if line := console.String(); !strings.Contains(line, "group Test group(7890) · Alice(111) → Hello") {
		t.Fatalf("received message summary: %q", line)
	}
	encoded, err := proto.Marshal(&pb.SendRequest{To: target, Chain: chain})
	if err != nil {
		t.Fatal(err)
	}
	send := func(want, messageID string) {
		t.Helper()
		console.Reset()
		result := sender.Send(t.Context(), router.Caller{PluginID: "demo"}, &wire.Inbound{
			ParentAttach: &router.Invocation{PluginID: "demo", DefaultTarget: target},
			Payload:      wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(&pb.SendRequest{}), SchemaVersion: 1, Bytes: encoded},
		})
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		if line := console.String(); !strings.Contains(line, "[Adpt:test/test-instance] [INFO]: [demo] group Test group(7890) ← "+want+" (message "+messageID+")") || strings.Count(line, "\n") != 1 {
			t.Fatalf("console summary: %q", line)
		}
		records := output.Recent("")
		if records[len(records)-1].Attrs["source"] == nil {
			t.Fatal("structured source was lost")
		}
	}
	send("Hello", "m1")
	request(http.MethodPut, `{"message_content":false}`)
	send("[text 5 chars]", "m2")
	reloaded, err := settings.Load(dir)
	if err != nil || reloaded.Settings().LogMessageContent {
		t.Fatalf("persisted content setting: %v", err)
	}
	request(http.MethodPut, `{"message_content":true}`)
	send("Hello", "m3")
	if sent := platform.Sent(); len(sent) != 3 || sent[1].Chain.GetSegments()[0].GetText().GetText() != "Hello" {
		t.Fatalf("platform messages changed: %v", sent)
	}
}
