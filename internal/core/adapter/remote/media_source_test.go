//go:build unix

package remote_test

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	coremessage "github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/core/webhost"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// loopMediaCheck 核对格式探测保留原始入站媒体及无签名按钮，并记录成功探测次数。
func loopMediaCheck(instance loopPlatformInstance, _ context.Context, _ string, chain message.Chain) (message.SupportStatus, *errcode.Error) {
	if chain.Text() != "media-source" {
		return message.SupportUnknown, nil
	}
	source := chain[1].(message.ImageSegment).Source
	if source.InlineBase64 != "" {
		return message.SupportUnknown, nil
	}
	if source.Incoming == nil || source.Incoming.Token == "" || source.MIME != "application/octet-stream" || chain[2].(message.ButtonsSegment).Rows[0][0].CoreToken != "" {
		return message.SupportUnsupported, errcode.Unsupported.New("expected original incoming source, trusted MIME and unsigned button")
	}
	media := instance.(*mediaLoopInstance)
	media.mu.Lock()
	media.mediaChecks++
	media.mu.Unlock()
	return message.SupportSupported, nil
}

// inspectMediaSource 在真实 Adapter 发送在途时观察 Core 来源，并由平台端拉取临时 URL。
func (i *loopInstance) inspectMediaSource(ctx context.Context, chain message.Chain) (*message.SendResult, *errcode.Error) {
	source := chain[1].(message.ImageSegment).Source
	var observed []string
	switch {
	case source.InlineBase64 != "":
		observed = []string{"inline", source.InlineBase64}
	case source.PlatformFile != "":
		button := chain[2].(message.ButtonsSegment).Rows[0][0]
		observed = []string{"platform", source.PlatformFile, source.MIME, button.CoreToken}
	case source.MediaRef != "":
		address, expires, err := i.core.MediaURL(ctx, source.MediaRef, "")
		if err != nil {
			return nil, errcode.Internal.New(err.Error())
		}
		if !expires.After(time.Now()) {
			return nil, errcode.Internal.New("URL expired before platform read")
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, errcode.Internal.New(err.Error())
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return nil, errcode.Internal.New(err.Error())
		}
		data, readErr := io.ReadAll(response.Body)
		closeErr := response.Body.Close()
		if readErr != nil {
			return nil, errcode.Internal.New(readErr.Error())
		}
		if closeErr != nil {
			return nil, errcode.Internal.New(closeErr.Error())
		}
		if response.StatusCode != http.StatusOK {
			return nil, errcode.Internal.New("platform media GET failed: " + response.Status)
		}
		observed = []string{"url", address, string(data), source.MIME}
	default:
		return nil, errcode.Internal.New("missing prepared media source")
	}
	return &message.SendResult{Status: message.SendAccepted, PlatformMessageIDs: observed}, nil
}

// TestMediaSources 通过真实回环 Adapter 验证直通、同实例复用和发送租约内的 URL。
func TestMediaSources(t *testing.T) {
	ctx := t.Context()
	store, spec, _ := setup(t)
	spec.ExtraEnv[helperEnv] = "media-adapter"
	registry := adapter.NewRegistry()
	mediaStore := openMediaStore(t)
	mux := router.NewMux()
	dispatch := router.New(router.Options{Concurrency: 1, QueueBytes: tune.Defaults().DispatchQueueBytes, QueueEvents: 1, Adapters: registry})
	t.Cleanup(func() {
		if err := dispatch.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	mediaStore.AddReadServices(mux, registry, dispatch, store.Component.AdapterInstanceAllowed)
	server := httptest.NewUnstartedServer(nil)
	baseURL, err := url.Parse("http://" + server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	mediaStore.AddURLService(mux, baseURL)
	server.Config.Handler = webhost.New(webhost.Options{BaseURL: baseURL, Media: mediaStore})
	server.Start()
	t.Cleanup(server.Close)
	process := remote.New(remote.Options{AdapterID: "loop", PluginID: spec.PluginID, Store: store.Chat, Registry: registry, Sink: &eventSink{}, Menus: &eventSink{}, RegisterIncoming: mediaStore.RegisterIncoming})
	bindAdapterServices(mux, process)
	adapterCaller := router.NewCaller(spec.PluginID, spec.GenerationID)
	spec.Handler = mux.For(adapterCaller)
	running, err := supervisor.Launch(ctx, store.Component, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if result := running.Stop(time.Now(), pb.StopReason_STOP_REASON_DISABLE); result.Err != nil {
			t.Error(result.Err)
		}
		mediaStore.ReleaseSession(adapterCaller.SessionKey)
	})
	if err := process.Bind(ctx, running.Instance, adapterCaller); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"source", "other"} {
		if err := process.StartInstance(ctx, id, []byte(`{"account":"`+id+`","media":true}`)); err != nil {
			t.Fatal(err)
		}
	}
	consumer := router.NewCaller("sender", "generation")
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: consumer.PluginID, Role: component.RolePlugin, BuildDigest: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Component.AddGeneration(ctx, consumer.PluginID, consumer.GenerationID, "{}"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mediaStore.ReleaseSession(consumer.SessionKey) })
	sourceTarget := &pb.Target{AdapterId: "loop", AdapterInstanceId: "source", AccountId: "source", ChatId: "other:chat"}
	otherTarget := &pb.Target{AdapterId: "loop", AdapterInstanceId: "other", AccountId: "other", ChatId: "other:chat"}
	const actionID = "media.confirm"
	tokenService := buttons.New(store.Button, time.Now, tune.Defaults().ButtonTokenTTL, func(pluginID string) (string, []*pb.RouteDescriptor, bool) {
		route := &pb.RouteDescriptor{RouteId: actionID, Kind: pb.RouteKind_ROUTE_KIND_EVENT, Spec: &pb.RouteDescriptor_Event{Event: &pb.EventSpec{
			EventTypeFilter: []string{"button.clicked"}, ActionId: actionID, ActionSchemaVersion: 1,
		}}}
		return consumer.GenerationID, []*pb.RouteDescriptor{route}, pluginID == consumer.PluginID
	})
	service := coremessage.New(registry, dispatch, policy.New(store), mediaStore.LeaseForSend, tokenService.Issue, tune.Defaults().RequestTimeout, nil)
	service.SetCheckSource(mediaStore.PrepareSendSource)
	mux.HandleResult(wire.ServiceSend, service.Send)
	send := func(target *pb.Target, source *pb.MediaSource, wantError pb.ErrorCode) *pb.SendResult {
		t.Helper()
		request := &pb.SendRequest{Chain: &pb.MessageChain{Segments: []*pb.Segment{
			{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "media-source"}}},
			{Data: &pb.Segment_Image{Image: &pb.ImageSegment{Source: source}}},
		}}}
		if source.GetIncomingRef() != nil {
			request.Chain.Segments = append(request.Chain.Segments, &pb.Segment{Data: &pb.Segment_Buttons{Buttons: &pb.ButtonsSegment{
				Rows: []*pb.ButtonRow{{Buttons: []*pb.Button{{ActionId: actionID, Label: "Confirm"}}}},
			}}})
		}
		encoded, err := proto.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		out := mux.For(consumer)(ctx, &wire.Inbound{Target: wire.ServiceSend, Deadline: time.Now().Add(tune.Defaults().RequestTimeout), ParentAttach: &router.Invocation{Depth: 1, PluginID: consumer.PluginID, DefaultTarget: target}, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: encoded}})
		if out.Err.GetCode() != wantError {
			t.Fatalf("send error = %v, want %v", out.Err, wantError)
		}
		if wantError != pb.ErrorCode_ERROR_CODE_UNSPECIFIED {
			return nil
		}
		result := &pb.SendResult{}
		if err := proto.Unmarshal(out.Payload.Bytes, result); err != nil {
			t.Fatal(err)
		}
		if result.Status != pb.SendStatus_SEND_STATUS_ACCEPTED {
			t.Fatalf("send result: %v", result)
		}
		return result
	}
	inline := base64.StdEncoding.EncodeToString([]byte("inline bytes"))
	if result := send(sourceTarget, &pb.MediaSource{Source: &pb.MediaSource_InlineBase64{InlineBase64: inline}}, 0); !reflect.DeepEqual(result.PlatformMessageIds, []string{"inline", inline}) {
		t.Fatalf("inline changed: %v", result)
	}
	instance, _ := registry.Get("source")
	id := mediaStore.RegisterIncoming(instance, &pb.IncomingMedia{Token: "platform-file", Size: proto.Uint64(11), Mime: proto.String("application/octet-stream")})
	incoming := mediaStore.IssueIncoming(id, consumer, []*pb.Target{sourceTarget, otherTarget})
	incoming.Mime = proto.String("image/jpeg") // 预检必须采用媒体 Store 的顶层 MIME。
	forged := &pb.MediaSource{Source: &pb.MediaSource_PlatformFile{PlatformFile: "platform-file"}}
	send(sourceTarget, forged, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT)
	resolved := send(sourceTarget, &pb.MediaSource{Source: &pb.MediaSource_IncomingRef{IncomingRef: incoming}}, 0)
	if len(resolved.PlatformMessageIds) != 4 || !reflect.DeepEqual(resolved.PlatformMessageIds[:3], []string{"platform", "platform-file", "application/octet-stream"}) {
		t.Fatalf("platform source changed: %v", resolved)
	}
	token, err := store.Button.Get(ctx, resolved.PlatformMessageIds[3])
	if err != nil || token.ActionID != actionID {
		t.Fatalf("platform button token = %+v, error = %v", token, err)
	}
	sourceInstance, _ := registry.Get("source")
	for command, want := range map[string]string{"media-read-count": "0", "media-check-count": "1"} {
		count, safe := sourceInstance.Send(ctx, sourceTarget, &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: command}}}}})
		if safe != nil || !reflect.DeepEqual(count.PlatformMessageIds, []string{want}) {
			t.Fatalf("%s: %v %v", command, count, safe)
		}
	}
	result := send(otherTarget, &pb.MediaSource{Source: &pb.MediaSource_IncomingRef{IncomingRef: incoming}}, 0)
	if len(result.PlatformMessageIds) != 4 || result.PlatformMessageIds[0] != "url" || result.PlatformMessageIds[2] != "image bytes" || result.PlatformMessageIds[3] != "application/octet-stream" {
		t.Fatalf("platform URL read: %v", result)
	}
	response, err := server.Client().Get(result.PlatformMessageIds[1])
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("URL after send: %s", response.Status)
	}
}
