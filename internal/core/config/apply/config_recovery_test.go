package apply

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	records "github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

func serviceResponse(message proto.Message) wire.Response {
	raw, err := proto.Marshal(message)
	if err != nil {
		panic(err)
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: 1, Bytes: raw}}
}

type recoverySession struct {
	router.Plugin
	cancel    context.CancelFunc
	status    string
	revision  uint64
	discarded bool
}

func (*recoverySession) Routes() []*pb.RouteDescriptor { return nil }
func (*recoverySession) Messages() *i18n.Catalog       { return nil }
func (*recoverySession) DefaultLocale() string         { return "" }
func (*recoverySession) PluginID() string              { return "config-test" }
func (*recoverySession) Activated() bool               { return true }
func (p *recoverySession) Call(ctx context.Context, req wire.Request) (wire.Response, error) {
	switch req.Target {
	case wire.ServiceConfigStatus:
		return serviceResponse(&pb.ConfigUpdateResponse{State: p.status, Revision: p.revision, Mode: "hot"}), nil
	case wire.ServiceConfigPrepare:
		p.cancel()
		return serviceResponse(&pb.ConfigUpdateResponse{State: "prepared", Revision: p.revision + 1, Mode: "hot", ConfigJson: `{"version":"next"}`}), nil
	case wire.ServiceConfigDiscard:
		p.discarded = ctx.Err() == nil
		return wire.Response{}, errors.New("discard transport failure")
	default:
		return wire.Response{}, errors.New("unexpected RPC: " + req.Target)
	}
}

// TestConfigRecovery 在 SDK 确认和持久化之间取消请求，再模拟下一次确认丢失。
func TestConfigRecovery(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { must(store.Close()) })
	session := &recoverySession{status: "applying", revision: 3}
	id := session.PluginID()
	generation := "g1"
	db := store.Component
	must(db.AddInstall(ctx, component.Install{Role: component.RolePlugin, PluginID: id, Source: "local", BuildDigest: make([]byte, 32)}))
	must(db.AddGeneration(ctx, id, generation, "{}"))
	must(db.CommitActive(ctx, id, "", generation))
	routes := router.New(router.Options{})
	caller := router.NewCaller(id, generation)
	routes.Attach(session, caller)
	root := filepath.Join(dir, "packages")
	s := &Editor{
		Store: store, PluginSession: routes.PluginSession, CodeConfig: func(string) json.RawMessage { return nil },
		Gate: &lifecycle.Gate{}, Locks: &concurrent.KeyedLock[string]{},
		Catalog: &records.Reader{Records: store.Component, PackageDir: root}, PackageDir: root,
	}
	op := component.ConfigOperation{PluginID: id, OperationID: "first", SessionID: caller.SessionKey, BaseGeneration: generation, BaseRevision: 1, Revision: 2, Mode: "hot", State: "applying", ConfigJSON: `{"version":"second"}`, SecretPaths: "[]", Corrections: "[]", ChangedPaths: "[]"}
	must(db.CreateConfigOperation(ctx, op))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	result, err := s.acceptConfigResult(cancelled, op, &pb.ConfigUpdateResponse{State: "applied", Mode: "hot", Revision: 2})
	must(err)
	raw, err := os.ReadFile(filepath.Join(dir, "plugins", id, config.SnapshotFile))
	must(err)
	current, err := db.CurrentConfig(ctx, id)
	must(err)
	if current.Revision != 2 || result.ErrorMessage != "" || !strings.Contains(string(raw), "second") {
		t.Fatalf("commit after cancellation: %+v %s", result, raw)
	}
	op.OperationID = "second"
	op.BaseRevision = 2
	op.Revision = 3
	op.ConfigJSON = `{"version":"third"}`
	must(db.CreateConfigOperation(ctx, op))
	save := func(rev uint64) error {
		_, err := s.WriteConfig(ctx, id, &generation, []byte(`{"version":"draft"}`), true, &rev)
		return err
	}
	if err := save(2); err == nil || !strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("unresolved write: %v", err)
	}
	session.status = "applied"
	var conflict *Conflict
	if err := save(2); !errors.As(err, &conflict) {
		t.Fatalf("stale draft: %v", err)
	}
	if _, found, err := s.Configurations().Pending(ctx, id); err != nil || found {
		t.Fatalf("stale draft saved: %v %v", found, err)
	}
	// 插件已经发布修订 4，下一次写回必须先补交该修订，再检查调用方的基线。
	published := op
	published.OperationID, published.BaseRevision, published.Revision = "published", 3, 4
	published.ConfigJSON = `{"version":"fourth"}`
	must(db.CreateConfigOperation(ctx, published))
	session.revision = 4
	// 成功准备后取消，清理须使用独立上下文，并同时保留取消和清理错误。
	request, stop := context.WithCancel(ctx)
	defer stop()
	session.cancel = stop
	failed, err := s.applyConfigLocked(request, id, Request{BaseGeneration: generation, BaseRevision: 4, OperationID: "cancel", source: &caller, patch: []byte(`{}`)})
	must(err)
	if !session.discarded || failed.State != "failed" || !strings.Contains(failed.ErrorMessage, "context canceled") || !strings.Contains(failed.ErrorMessage, "discard transport failure") {
		t.Fatalf("discard: %+v", failed)
	}
	must(save(4))
	retry, err := s.applyConfigLocked(ctx, id, Request{OperationID: op.OperationID, BaseGeneration: generation, BaseRevision: 2})
	must(err)
	pending, found, err := s.Configurations().Pending(ctx, id)
	must(err)
	if retry.State != "applied" || !found || !strings.Contains(string(pending.ConfigJSON), "draft") {
		t.Fatalf("retry changed draft: %+v %+v", retry, pending)
	}
	unfinished, err := db.UnfinishedConfigOperations(ctx, id)
	must(err)
	if len(unfinished) != 0 {
		t.Fatalf("returned terminal operations: %+v", unfinished)
	}

	// 在线重启可由相同修订与内容确认。离线启动在启动前已提交，仍须等待启动证据。
	current, err = db.CurrentConfig(ctx, id)
	must(err)
	for _, check := range []struct{ operationID, sessionID, want string }{
		{"online-restart", caller.SessionKey, "applied"}, {"offline-start", "", "unknown"},
	} {
		restart := published
		restart.OperationID, restart.SessionID = check.operationID, check.sessionID
		restart.Mode, restart.State, restart.ConfigJSON = "restart", "restarting", current.ConfigJSON
		must(db.CreateConfigOperation(ctx, restart))
		result, err := s.Reconcile(ctx, restart)
		must(err)
		saved, err := db.ConfigOperation(ctx, id, restart.OperationID)
		must(err)
		draft, ok, err := s.Configurations().Pending(ctx, id)
		must(err)
		if result.State != check.want || saved.State != check.want || !ok || string(draft.ConfigJSON) != string(pending.ConfigJSON) {
			t.Fatalf("%s: result=%s saved=%s draft=%+v", check.operationID, result.State, saved.State, draft)
		}
	}
}

// TestRestartEvidence 核对重启恢复所需的持久化证据，并保留读写失败。
func TestRestartEvidence(t *testing.T) {
	op := component.ConfigOperation{State: "restarting", BaseRevision: 3, Revision: 4, ConfigJSON: `{"value":4}`}
	failure := errors.New("storage unavailable")
	for _, check := range []struct {
		name             string
		revision         uint64
		content, want    string
		readErr, saveErr error
	}{
		{"different_content", 4, `{}`, "restarting", nil, nil}, {"other_revision", 5, op.ConfigJSON, "restarting", nil, nil},
		{"base", 3, `{}`, "failed", nil, nil}, {"target", 4, op.ConfigJSON, "applied", nil, nil},
		{"read_error", 0, "", "restarting", failure, nil}, {"save_error", 4, op.ConfigJSON, "applied", nil, failure},
	} {
		t.Run(check.name, func(t *testing.T) {
			saved := ""
			result, err := recoverRestart(t.Context(), op, func(context.Context, string) (component.ConfigRevision, error) {
				return component.ConfigRevision{Revision: check.revision, ConfigJSON: check.content}, check.readErr
			}, func(_ context.Context, v component.ConfigOperation) error { saved = v.State; return check.saveErr })
			wantSaved := check.want
			if check.readErr != nil {
				wantSaved = ""
			}
			wantErr := check.readErr
			if wantErr == nil {
				wantErr = check.saveErr
			}
			if result.State != check.want || saved != wantSaved || !errors.Is(err, wantErr) {
				t.Fatalf("state=%s saved=%s err=%v", result.State, saved, err)
			}
		})
	}
}
