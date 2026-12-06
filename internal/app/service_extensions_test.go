//go:build unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"github.com/google/jsonschema-go/jsonschema"
)

// TestServiceExtensions 经真实 Core 和 SDK Session 验证发现、角色授权、回调重入与流式结算。
func TestServiceExtensions(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	const agentID = "alonabot-agent-service-extensions"
	const pluginID = "alonabot-plugin-service-extensions"
	const partialModel, rejectedModel = "partial", "reject-delta"
	const partialMessage = "provider returned a partial result"
	cancelled := make(chan error, 1)
	agent := agentServicePeer(agentID)
	plugin := sdk.NewPlugin()
	deltaSchema, err := jsonschema.For[llm.Delta](nil)
	if err != nil {
		t.Fatal(err)
	}
	deltaJSON, err := json.Marshal(deltaSchema)
	if err != nil {
		t.Fatal(err)
	}
	const deltaID = "github.com/AlonaBot/AlonaBot/sdk/llm.Delta"
	var components []runtime.DevelopmentSource
	for _, entry := range []struct {
		plugin   *sdk.Plugin
		id, role string
	}{{agent, agentID, "agent"}, {plugin, pluginID, "plugin"}} {
		resources := agentServiceResources(t, entry.id, entry.role)
		resources.ServiceSchemas[deltaID] = deltaJSON
		components = append(components, development.PluginComponent(entry.plugin).WithResources(componentresources.Binding{Resources: resources}).Resolve)
	}
	echo := rpc.JSON[llm.Request, llm.Response](pluginID + "/echo")
	stream := rpc.StreamJSON[llm.Request, llm.Delta, llm.Response](pluginID + "/stream")
	relay := rpc.JSON[llm.Request, llm.Response]("@agent/relay")
	rpc.Register(plugin, rpc.JSON[llm.Request, llm.Response]("/echo")).
		Access(rpc.AccessAllowlist, "@agent").Reentrant().Optional().Priority(5).
		Handle(func(c *sdk.RPCContext, request llm.Request) (llm.Response, error) {
			if c.Caller() != agentID {
				return llm.Response{}, fmt.Errorf("echo caller = %q, want %q", c.Caller(), agentID)
			}
			if request.Messages[0].Text == "leaf" {
				if !c.Reentrant() {
					return llm.Response{}, fmt.Errorf("callback invocation did not report reentry")
				}
				return llm.Response{Text: "reentrant", Model: pluginID}, nil
			}
			if c.Reentrant() {
				return llm.Response{}, fmt.Errorf("initial invocation reported reentry")
			}
			return relay.Call(c, llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "leaf"}}})
		})
	rpc.Register(agent, rpc.JSON[llm.Request, llm.Response]("/relay")).
		Access(rpc.AccessPublic).Reentrant().
		Handle(func(c *sdk.RPCContext, request llm.Request) (llm.Response, error) {
			if !c.Reentrant() {
				return llm.Response{}, fmt.Errorf("agent callback did not report reentry")
			}
			return echo.Call(c, request)
		})
	parts := []string{"one", "two", "three"}
	rpc.RegisterStream(plugin, rpc.StreamJSON[llm.Request, llm.Delta, llm.Response]("/stream")).
		Access(rpc.AccessAllowlist, "@agent").
		Handle(func(c *sdk.RPCContext, request llm.Request, emit func(llm.Delta) error) (llm.Response, error) {
			var delivered strings.Builder
			for index, text := range parts {
				if err := emit(llm.Delta{RequestID: "extensions", Sequence: uint64(index), Text: text}); err != nil {
					if request.Model == rejectedModel {
						// 等待 Core 撤销提供方调用，避免先返回终态掩盖缺失的取消。
						<-c.Done()
						cancelled <- c.Err()
					}
					return llm.Response{Text: delivered.String()}, err
				}
				delivered.WriteString(text)
			}

			final := llm.Response{Text: delivered.String(), Model: pluginID}
			if request.Model == partialModel {
				return final, errcode.FailedPrecondition.New(partialMessage)
			}
			return final, nil
		})
	rpc.Register(agent, rpc.JSON[llm.Request, llm.Response]("/exercise")).
		Handle(func(c *sdk.RPCContext, request llm.Request) (llm.Response, error) {
			// 1. 发现保留声明，并按当前 Agent 角色放行 allowlist。
			descriptors, err := rpc.Discover(c, rpc.Filter{InputSchemaID: llm.SchemaIn, InputSchemaVersion: 1, OutputSchemaID: llm.SchemaOut, OutputSchemaVersion: 1})
			if err != nil {
				return llm.Response{}, err
			}
			found := false
			for _, descriptor := range descriptors {
				if descriptor.Target == pluginID+"/echo" {
					found = true
					if descriptor.PluginID != pluginID || descriptor.RouteID != "svc.echo" || descriptor.Priority != 5 || !descriptor.Reentrant || !descriptor.Optional {
						return llm.Response{}, fmt.Errorf("unexpected echo descriptor: %+v", descriptor)
					}
				}
			}
			if !found {
				return llm.Response{}, fmt.Errorf("Agent discovery did not return echo")
			}

			// 2. A 调 Agent 后再次进入 A，双方读取各自真实的重入状态。
			result, err := echo.Call(c, request)
			if err != nil {
				return result, err
			}
			if result.Text != "reentrant" {
				return result, fmt.Errorf("callback result = %q", result.Text)
			}

			// 3. SDK 按序处理全部增量后，返回提供方的完整结果。
			var chunks []string
			final, err := stream.Call(c, request, func(delta llm.Delta) error {
				if delta.Sequence != uint64(len(chunks)) || len(chunks) >= len(parts) || delta.Text != parts[len(chunks)] {
					return fmt.Errorf("unexpected delta: %+v", delta)
				}
				chunks = append(chunks, delta.Text)
				return nil
			})
			if err != nil {
				return final, err
			}
			if len(chunks) != len(parts) || final.Text != strings.Join(chunks, "") || final.Model != pluginID {
				return final, fmt.Errorf("stream final = %+v, chunks = %v", final, chunks)
			}

			// 4. 业务错误随有效终态返回，已确认的增量仍然可用。
			request.Model = partialModel
			var partialChunks []string
			partial, err := stream.Call(c, request, func(delta llm.Delta) error {
				partialChunks = append(partialChunks, delta.Text)
				return nil
			})
			var business *errcode.Error
			if !errors.As(err, &business) || business.Code != errcode.FailedPrecondition || business.Message != partialMessage ||
				partial != final || !slices.Equal(partialChunks, parts) {
				return partial, fmt.Errorf("partial stream final = %+v, chunks = %v, error = %w", partial, partialChunks, err)
			}

			// 5. 拒收第二段，保留原本地错误，并确认取消传播到了提供方。
			request.Model = rejectedModel
			reject := errors.New("consumer refused the second delta")
			var received []string
			_, err = stream.Call(c, request, func(delta llm.Delta) error {
				received = append(received, delta.Text)
				if delta.Sequence == 1 {
					return reject
				}
				return nil
			})
			if !errors.Is(err, reject) || errcode.Of(err) != errcode.Cancelled || !slices.Equal(received, parts[:2]) {
				return llm.Response{}, fmt.Errorf("rejected stream chunks = %v, error = %w", received, err)
			}
			select {
			case err := <-cancelled:
				if !errors.Is(err, context.Canceled) {
					return llm.Response{}, fmt.Errorf("provider context after stream rejection: %w", err)
				}
			case <-c.Done():
				return llm.Response{}, fmt.Errorf("provider did not observe cancellation: %w", c.Err())
			}
			return llm.Response{Text: result.Text + "/" + final.Text}, nil
		})
	listen := "127.0.0.1:0"
	ctx, cancel := context.WithCancel(t.Context())
	core, err := Start(ctx, Options{DataDir: t.TempDir(), Listen: &listen, Components: components})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := core.Wait(); err != nil {
			t.Error(err)
		}
	})
	request := llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "start"}}}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	response := core.assembly.broker.Call(t.Context(), router.Caller{}, &wire.Inbound{Target: agentID + "/exercise", Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: llm.SchemaIn, SchemaVersion: 1, Bytes: encoded}})
	if response.Err != nil {
		t.Fatal(response.Err)
	}
	var result llm.Response
	if err := json.Unmarshal(response.Payload.Bytes, &result); err != nil {
		t.Fatal(err)
	}
	if result.Text != "reentrant/onetwothree" {
		t.Fatalf("result = %+v", result)
	}
}
