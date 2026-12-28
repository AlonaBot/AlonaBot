package sdk

import (
	"context"
	"errors"
	"strings"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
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
