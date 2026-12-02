package manage_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

func TestDeleteChatAndSessionProfileAssignment(t *testing.T) {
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
	auth := adminauth.New(store, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	handler := manage.New(manage.Options{Store: store, Router: routes}).Handler(auth)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/chats?"+url.Values{"session": {escapedSession}, "instance": {"tg1"}}.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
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

	// 再次删除应幂等成功；非法 session 返回 400。
	res2 := httptest.NewRecorder()
	handler.ServeHTTP(res2, req)
	if res2.Code != http.StatusOK {
		t.Fatalf("idempotent DELETE /api/v1/chats: %d %s", res2.Code, res2.Body.String())
	}
	badReq := httptest.NewRequest(http.MethodDelete, "/api/v1/chats?session=invalid", nil)
	badReq.Header.Set("Authorization", "Bearer "+token)
	badRes := httptest.NewRecorder()
	handler.ServeHTTP(badRes, badReq)
	if badRes.Code != http.StatusBadRequest {
		t.Fatalf("invalid session status = %d, want 400", badRes.Code)
	}
}

func TestProfileReplaceFieldService(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	schemaBytes := json.RawMessage(`{
		"default_persona": {"type": "string", "profile": true},
		"history_entries": {"type": "int", "default": 20},
		"api_key": {"type": "string", "secret": true}
	}`)
	digest := sha256.Sum256([]byte("agent"))
	if err := store.AddInstall(ctx, state.Install{
		PluginID: "agent", Role: state.RoleAgent, Source: "dev", Entrypoint: "agent",
		BuildDigest: digest[:],
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddGeneration(ctx, "agent", "gen-1", `{"default_persona":"alpha","history_entries":20}`); err != nil {
		t.Fatal(err)
	}
	emptyHash := sha256.Sum256(nil)
	if err := store.SaveRouteSnapshot(ctx, state.RouteSnapshot{GenerationID: "gen-1", PluginID: "agent", BuildDigest: digest[:], RouteHash: emptyHash[:]}); err != nil {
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
	if err := store.CreateProfile(ctx, state.Profile{ID: "p2", Name: "P2", Color: "blue"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.PatchProfilePlugin(ctx, "p1", "agent", nil, map[string]json.RawMessage{"default_persona": json.RawMessage(`"alpha"`)}); err != nil {
		t.Fatal(err)
	}
	if err := store.PatchProfilePlugin(ctx, "p2", "agent", nil, map[string]json.RawMessage{"default_persona": json.RawMessage(`"beta"`)}); err != nil {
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
	svc := manage.New(manage.Options{
		Store:    store,
		Settings: cfgFile,
		Packages: filepath.Join(dir, "packages"),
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
	handler := mux.For(router.Caller{PluginID: "agent"})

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

	// 1. 重命名替换：alpha -> gamma，同步更新 p1、active_config、pending_config 且保留 history_entries=50。
	out, errInfo := callReplace(&pb.ProfileReplaceFieldRequest{
		Path:         "default_persona",
		OldValueJson: `"alpha"`,
		NewValueJson: `"gamma"`,
	})
	if errInfo != nil {
		t.Fatalf("rename replace failed: %v", errInfo)
	}
	if !out.UpdatedBase || !out.UpdatedPending || len(out.UpdatedProfiles) != 1 || out.UpdatedProfiles[0].Id != "p1" {
		t.Fatalf("unexpected rename result: %+v", out)
	}
	if len(notified) != 1 || notified[0] != "agent" {
		t.Fatalf("expected NotifyProfileOverrides called, got %v", notified)
	}
	curAfterRename, err := store.CurrentConfig(ctx, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if curAfterRename.Revision != cur.Revision+1 {
		t.Fatalf("expected revision %d, got %d", cur.Revision+1, curAfterRename.Revision)
	}
	var activeObj map[string]any
	_ = json.Unmarshal([]byte(curAfterRename.ConfigJSON), &activeObj)
	if activeObj["default_persona"] != "gamma" {
		t.Fatalf("expected active default_persona=gamma, got %v", activeObj)
	}
	pendingAfterRename, err := store.GetPendingConfig(ctx, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if pendingAfterRename.BaseRevision != curAfterRename.Revision {
		t.Fatalf("expected pending base_revision %d, got %d", curAfterRename.Revision, pendingAfterRename.BaseRevision)
	}
	var pendingObj map[string]any
	_ = json.Unmarshal([]byte(pendingAfterRename.ConfigJSON), &pendingObj)
	if pendingObj["default_persona"] != "gamma" || pendingObj["history_entries"] != float64(50) {
		t.Fatalf("unexpected pending json after rename: %v", pendingObj)
	}

	// 2. 清空引用：gamma -> ""（删除人格），清理 p1 覆盖、active 与 pending 的 default_persona，且不影响 p2=beta。
	out2, errInfo := callReplace(&pb.ProfileReplaceFieldRequest{
		Path:         "default_persona",
		OldValueJson: `"gamma"`,
		NewValueJson: "",
	})
	if errInfo != nil {
		t.Fatalf("clear replace failed: %v", errInfo)
	}
	if !out2.UpdatedBase || !out2.UpdatedPending || len(out2.UpdatedProfiles) != 1 || out2.UpdatedProfiles[0].Id != "p1" {
		t.Fatalf("unexpected clear result: %+v", out2)
	}
	curAfterClear, err := store.CurrentConfig(ctx, "agent")
	if err != nil {
		t.Fatal(err)
	}
	activeObj = nil
	_ = json.Unmarshal([]byte(curAfterClear.ConfigJSON), &activeObj)
	if _, exists := activeObj["default_persona"]; exists {
		t.Fatalf("expected default_persona cleared from active config, got %v", activeObj)
	}
	snap, err := store.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Overrides) != 1 || snap.Overrides[0].ProfileID != "p2" {
		t.Fatalf("expected only p2 override kept, got %+v", snap.Overrides)
	}

	// 3. 拒绝非 profile 字段和 secret 字段。
	if _, errInfo := callReplace(&pb.ProfileReplaceFieldRequest{Path: "history_entries", OldValueJson: `20`, NewValueJson: `30`}); errInfo == nil {
		t.Fatalf("expected non-profile field rejected")
	}
	if _, errInfo := callReplace(&pb.ProfileReplaceFieldRequest{Path: "api_key", OldValueJson: `"x"`, NewValueJson: `""`}); errInfo == nil {
		t.Fatalf("expected secret field rejected")
	}
}
