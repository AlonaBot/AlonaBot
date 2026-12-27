package manage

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
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

type recoveryComponents struct{ Components }

func (recoveryComponents) CodeConfig(string) json.RawMessage { return nil }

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
	s := New(Options{Store: store, Router: routes, Components: recoveryComponents{}, Packages: filepath.Join(dir, "packages")})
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
		_, err := s.writeConfig(ctx, id, &generation, []byte(`{"version":"draft"}`), true, &rev)
		return err
	}
	if err := save(2); err == nil || !strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("unresolved write: %v", err)
	}
	session.status = "applied"
	var conflict *configConflict
	if err := save(2); !errors.As(err, &conflict) {
		t.Fatalf("stale draft: %v", err)
	}
	if _, found, err := s.configurations().Pending(ctx, id); err != nil || found {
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
	failed, err := s.applyConfigLocked(request, id, configApplyRequest{BaseGeneration: generation, BaseRevision: 4, OperationID: "cancel", source: &caller, patch: []byte(`{}`)})
	must(err)
	if !session.discarded || failed.State != "failed" || !strings.Contains(failed.ErrorMessage, "context canceled") || !strings.Contains(failed.ErrorMessage, "discard transport failure") {
		t.Fatalf("discard: %+v", failed)
	}
	must(save(4))
	retry, err := s.applyConfigLocked(ctx, id, configApplyRequest{OperationID: op.OperationID, BaseGeneration: generation, BaseRevision: 2})
	must(err)
	pending, found, err := s.configurations().Pending(ctx, id)
	must(err)
	if retry.State != "applied" || !found || !strings.Contains(string(pending.ConfigJSON), "draft") {
		t.Fatalf("retry changed draft: %+v %+v", retry, pending)
	}
	unfinished, err := db.UnfinishedConfigOperations(ctx, id)
	must(err)
	if len(unfinished) != 0 {
		t.Fatalf("returned terminal operations: %+v", unfinished)
	}
}
