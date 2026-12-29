package sdk

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// TestConfigTerminalRetry checks that retries need neither the candidate nor another callback.
func TestConfigTerminalRetry(t *testing.T) {
	for _, state := range []string{"applied", "failed", "discarded"} {
		t.Run(state, func(t *testing.T) {
			p := NewPlugin()
			schema := []byte(`{"token":{"type":"string","secret":true,"reload":"hot"}}`)
			p.binding.Resources.ConfigSchema = schema
			initial, err := registry.PrepareConfig(t.Context(), nil, schema, []byte(`{"token":"old-sample"}`), false)
			if err != nil {
				t.Fatal(err)
			}
			p.setConfig(initial, 1)
			calls := 0
			p.OnConfigChanged(func(context.Context, config.Change) error {
				calls++
				if state == "failed" {
					return errors.New("replacing old-sample with new-example")
				}
				return nil
			})
			req := &pb.ConfigUpdateRequest{OperationId: "retry", BaseRevision: 1, Revision: 2, ConfigJson: `{"token":"new-example"}`}
			call := func(target string) wire.Response {
				t.Helper()
				payload, err := registry.EncodeProtoPayload(req)
				if err != nil {
					t.Fatal(err)
				}
				return p.updateConfig(t.Context(), &wire.Inbound{Target: target, Payload: payload})
			}
			read := func(target string) *pb.ConfigUpdateResponse {
				t.Helper()
				r := call(target)
				if r.Err != nil {
					t.Fatal(r.Err)
				}
				out := &pb.ConfigUpdateResponse{}
				if err := registry.Decode(r.Payload, out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			if result := read(wire.ServiceConfigPrepare); result.State != "prepared" || result.ConfigJson == "" {
				t.Fatal(result)
			}
			target := wire.ServiceConfigApply
			want := 1
			if state == "discarded" {
				target = wire.ServiceConfigDiscard
				want = 0
			}
			result := read(target)
			if result.State != state || result.ConfigJson != "" || result.Corrections != nil || strings.Contains(result.ErrorMessage, "old-sample") || strings.Contains(result.ErrorMessage, "new-example") {
				t.Fatal(result)
			}
			if cached := p.configUpdates[req.OperationId].prepared; cached.JSON != nil || cached.Schema != nil {
				t.Fatal("retained candidate")
			}
			for _, target := range []string{wire.ServiceConfigPrepare, wire.ServiceConfigApply, wire.ServiceConfigStatus, wire.ServiceConfigDiscard} {
				if got := read(target); !proto.Equal(got, result) {
					t.Fatalf("%s: %v", target, got)
				}
			}
			req.ConfigJson = `{}`
			if call(wire.ServiceConfigPrepare).Err.GetCode() != pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION || calls != want {
				t.Fatalf("operation reuse, callbacks=%d", calls)
			}
		})
	}
}

// TestConfigTargetResolution checks zero-arg, nil, profile ID, and context.Context config resolution.
func TestConfigTargetResolution(t *testing.T) {
	p := NewPlugin()
	sub := p.Sub("notes")
	lazySub := sub.Config()
	schema := []byte(`{"provider":{"type":"string","default":"tavily","profile":true},"notes":{"type":"object","items":{"limit":{"type":"int","default":10,"profile":true}}}}`)
	p.binding.Resources.ConfigSchema = schema
	initial, err := registry.PrepareConfig(t.Context(), nil, schema, []byte(`{"provider":"tavily","notes":{"limit":10}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	p.setConfig(initial, 1)
	if err := p.setProfileOverrides(t.Context(), `{"news":{"provider":"firecrawl","notes.limit":25}}`); err != nil {
		t.Fatal(err)
	}
	p.running.Store(true)

	// 1. Default profile via zero args, nil, "", "default", unknown profile ID, and plain context.
	for name, got := range map[string]config.Config{
		"zero":    p.Config(),
		"nil":     p.Config(nil),
		"empty":   p.Config(""),
		"default": p.Config("default"),
		"unknown": p.Config("missing"),
		"bg":      p.Config(context.Background()),
	} {
		if got.String("provider") != "tavily" || got.Object("notes").Int("limit") != 10 {
			t.Fatalf("%s: got provider=%q limit=%d", name, got.String("provider"), got.Object("notes").Int("limit"))
		}
	}
	if lazySub.Int("limit") != 10 || sub.Config().Int("limit") != 10 {
		t.Fatalf("sub default limit = %d / %d", lazySub.Int("limit"), sub.Config().Int("limit"))
	}

	// 2. Explicit profile ID string.
	if got := p.Config("news"); got.String("provider") != "firecrawl" || got.Object("notes").Int("limit") != 25 {
		t.Fatalf("news profile: provider=%q limit=%d", got.String("provider"), got.Object("notes").Int("limit"))
	}
	if got := sub.Config("news").Int("limit"); got != 25 {
		t.Fatalf("sub news limit = %d, want 25", got)
	}

	// 3. Invocation context and derived context.WithTimeout preserve frozen preset snapshot while keeping ProfileID distinct.
	inv := &invocation{plugin: p, ctx: t.Context()}
	inv.freezeProfile(&pb.InvocationContext{ProfileId: "chat-profile-1", ConfigPresetId: "news"})
	cmdCtx := &CommandContext{callContext: callContext{call: inv}}
	if cmdCtx.ProfileID() != "chat-profile-1" {
		t.Fatalf("ProfileID() = %q, want chat-profile-1", cmdCtx.ProfileID())
	}
	derived, cancel := context.WithTimeout(cmdCtx, time.Second)
	defer cancel()

	// Updating profile overrides mid-request must not mutate the invocation's frozen view.
	if err := p.setProfileOverrides(t.Context(), `{"news":{"provider":"serper","notes.limit":99}}`); err != nil {
		t.Fatal(err)
	}
	if p.Config(cmdCtx).String("provider") != "firecrawl" || p.Config(derived).String("provider") != "firecrawl" {
		t.Fatalf("frozen ctx view mutated: cmd=%q derived=%q", p.Config(cmdCtx).String("provider"), p.Config(derived).String("provider"))
	}
	if sub.Config(derived).Int("limit") != 25 {
		t.Fatalf("sub derived limit = %d, want 25", sub.Config(derived).Int("limit"))
	}
	if p.Config("news").String("provider") != "serper" {
		t.Fatalf("live profile string lookup = %q, want serper", p.Config("news").String("provider"))
	}

	// 4. Invalid target arguments panic on Config and return InvalidArgument on UpdateConfig.
	for _, bad := range [][]any{{123}, {"a", "b"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("expected panic for Config(%v)", bad)
				}
			}()
			_ = p.Config(bad...)
		}()
		if err := p.UpdateConfig(bad...).Set("provider", "serper").Apply(); errcode.Of(err) != errcode.InvalidArgument {
			t.Fatalf("UpdateConfig(%v) err = %v, want InvalidArgument", bad, err)
		}
	}
	if err := p.UpdateConfig().Apply(); errcode.Of(err) != errcode.InvalidArgument {
		t.Fatalf("empty UpdateConfig err = %v, want InvalidArgument", err)
	}
	if err := p.UpdateConfig().Set("", "x").Apply(); errcode.Of(err) != errcode.InvalidArgument {
		t.Fatalf("empty path Set err = %v, want InvalidArgument", err)
	}
}
