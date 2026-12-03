package manage_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

func TestCRUDMainPaths(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	token, err := adminauth.InitToken(ctx, store, dir)
	if err != nil {
		t.Fatal(err)
	}

	schemaBytes := json.RawMessage(`{
		"default_persona": {"type": "string", "profile": true},
		"history_entries": {"type": "int", "default": 20},
		"api_key": {"type": "string", "secret": true}
	}`)
	digest := bytes.Repeat([]byte{1}, 32)
	if err := store.AddInstall(ctx, state.Install{
		PluginID: "agent", Role: state.RoleAgent, Source: "dev", Entrypoint: "agent",
		BuildDigest: digest,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddGeneration(ctx, "agent", "gen-1", `{"default_persona":"alpha","history_entries":9007199254740993}`); err != nil {
		t.Fatal(err)
	}
	emptyHash, err := hex.DecodeString("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRouteSnapshot(ctx, state.RouteSnapshot{GenerationID: "gen-1", PluginID: "agent", BuildDigest: digest, RouteHash: emptyHash}); err != nil {
		t.Fatal(err)
	}
	j := state.Journal{OpID: "op-1", PluginID: "agent", Kind: "first_install", Phase: "started", NewGeneration: "gen-1"}
	if err := store.CreateJournal(ctx, j); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"stopped_old", "candidate_ready", "prepared"} {
		j.Phase = phase
		if err := store.UpdateJournal(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CommitCandidate(ctx, "op-1", "agent", "", "gen-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateProfile(ctx, state.Profile{ID: "p1", Name: "P1", Color: "teal"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.PatchProfilePlugin(ctx, "p1", "agent", nil, map[string]json.RawMessage{"default_persona": json.RawMessage(`"alpha"`)}); err != nil {
		t.Fatal(err)
	}
	cur, err := store.CurrentConfig(ctx, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutPendingConfigRevision(ctx, state.PendingConfig{
		PluginID:       "agent",
		BaseGeneration: "gen-1",
		BaseRevision:   cur.Revision,
		ConfigJSON:     `{"default_persona":"alpha","history_entries":50}`,
		UpdatedAt:      time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	cfgFile, err := settings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	var notified []string
	grants := &adminauth.PageGrants{}
	var grant string
	reloaded := make(chan struct{})
	releaseReload := make(chan struct{})
	var reloads atomic.Int32
	if err := os.MkdirAll(filepath.Join(dir, "plugins", "agent"), 0700); err != nil {
		t.Fatal(err)
	}
	svc := manage.New(manage.Options{
		AdminGrants: grants,
		Candidates:  crudCandidates{reload: func() { reloads.Add(1); close(reloaded); <-releaseReload }},
		State:       func(string) string { return "Activated" },
		Store:       store,
		Settings:    cfgFile,
		Packages:    filepath.Join(dir, "packages"),
		Development: map[string]*manifest.Manifest{
			"agent": {ID: "agent", Role: "agent"},
		},
		DevelopmentConfig: func(id string) (json.RawMessage, map[string][]byte, error) {
			return schemaBytes, nil, nil
		},
		NotifyProfileOverrides: func(_ context.Context, pluginID string) error {
			notified = append(notified, pluginID)
			return nil
		},
	})
	mux := router.NewMux()
	svc.RegisterProfiles(mux)
	handler := mux.For(router.Caller{PluginID: "agent", GenerationID: "gen-1"})

	callReplace := func(req *pb.ProfileReplaceFieldRequest) (*pb.ProfileReplaceFieldResponse, *pb.ErrorInfo) {
		t.Helper()

		raw, err := proto.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		resp := handler(ctx, &wire.Inbound{
			Target: wire.ServiceProfileReplaceField,
			Payload: wire.Payload{
				Encoding:      pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF,
				SchemaID:      validate.SchemaID(req),
				SchemaVersion: 1,
				Bytes:         raw,
			},
		})
		if resp.Err != nil {
			return nil, resp.Err
		}
		out := &pb.ProfileReplaceFieldResponse{}
		if err := proto.Unmarshal(resp.Payload.Bytes, out); err != nil {
			t.Fatal(err)
		}
		return out, nil
	}

	for _, credential := range []string{"", "wrong"} {
		if _, denied := callReplace(&pb.ProfileReplaceFieldRequest{AdminGrant: credential, Path: "default_persona", OldValueJson: `"alpha"`, NewValueJson: `"gamma"`}); denied == nil || denied.Code != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
			t.Fatalf("invalid grant: %v", denied)
		}
	}
	auth := adminauth.New(store, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		grant = r.Header.Get(wire.HeaderAdminGrant)
		for _, pair := range [][2]string{{`"alpha"`, `"gamma"`}, {`"gamma"`, `"delta"`}} {
			out, failure := callReplace(&pb.ProfileReplaceFieldRequest{AdminGrant: grant, Path: "default_persona", OldValueJson: pair[0], NewValueJson: pair[1]})
			if failure != nil || !out.UpdatedBase || !out.UpdatedPending || len(out.UpdatedProfiles) != 1 {
				t.Errorf("replacement: %v %v", out, failure)
			}
		}
		if reloads.Load() != 0 {
			t.Error("reload started before request ended")
		}
	}))
	defer upstream.Close()
	proxy := httpproxy.New(auth)
	proxy.AdminGrants = grants
	address := upstream.Listener.Addr().(*net.TCPAddr)
	proxy.Bind("agent", "gen-1", &pb.HttpListener{Host: address.IP.String(), Port: uint32(address.Port)}, nil, []*pb.RouteDescriptor{{Kind: pb.RouteKind_ROUTE_KIND_HTTP, Spec: &pb.RouteDescriptor_Http{Http: &pb.HttpRouteSpec{Method: "GET", Path: "/page"}}}}, state.RoleAgent)
	request := httptest.NewRequest("GET", "/plugins/agent/page", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	proxyResponse := httptest.NewRecorder()
	proxy.ServeHTTP(proxyResponse, request)
	if proxyResponse.Code != http.StatusOK {
		t.Fatal(proxyResponse.Code)
	}
	if grants.Check(grant, "agent", "gen-1") {
		t.Fatal("grant still active")
	}
	select {
	case <-reloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("reload not dispatched")
	}
	close(releaseReload)
	// 通过另一个管理写入口取得同一包锁，等待重载和草稿对齐全部完成。
	_ = svc.Reload(ctx, "agent", true)
	if reloads.Load() != 1 {
		t.Fatalf("reload count %d", reloads.Load())
	}
	draft, err := store.GetPendingConfig(ctx, "agent")
	if err != nil || draft.ConfigJSON != `{"default_persona":"delta","history_entries":50}` {
		t.Fatalf("draft: %v %v", draft, err)
	}
	if len(notified) != 2 {
		t.Fatal(notified)
	}

	if err := store.CreateProfile(ctx, state.Profile{ID: "work", Name: "Work", Color: "teal"}, ""); err != nil {
		t.Fatal(err)
	}
	chatID := "room#1%test"
	escapedSession := "telegram:room%231%25test"
	if err := store.ObserveAdapterEvent(ctx, "tg-pkg", "tg1", &state.Chat{AdapterID: "telegram", ChatID: chatID, ChatType: "group", Title: "Room", InstanceID: "tg1"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.AssignProfile(ctx, "tg1", "", "work"); err != nil {
		t.Fatal(err)
	}
	if err := store.AssignProfile(ctx, "tg1", escapedSession, "work"); err != nil {
		t.Fatal(err)
	}

	routes := router.New(router.Options{})

	httpHandler := manage.New(manage.Options{Store: store, Router: routes}).Handler(auth)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/chats?"+url.Values{"session": {escapedSession}, "instance": {"tg1"}}.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	httpHandler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/chats: %d %s", res.Code, res.Body.String())
	}

	if _, found, err := store.Chat(ctx, state.ChatKey{AdapterID: "telegram", ChatID: chatID}); err != nil || found {
		t.Fatalf("chat still exists after delete: found=%v err=%v", found, err)
	}
	snap, err := store.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Assignments) != 1 || snap.Assignments[0].Session != "" || snap.Assignments[0].Instance != "tg1" {
		t.Fatalf("expected instance default assignment preserved and session assignment removed, got %+v", snap.Assignments)
	}

}

type crudCandidates struct {
	manage.Candidates
	reload func()
}

func (c crudCandidates) Reload(context.Context, string, bool, []byte) error { c.reload(); return nil }
