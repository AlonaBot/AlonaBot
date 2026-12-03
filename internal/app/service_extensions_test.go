//go:build unix

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	genresources "github.com/AlonaBot/AlonaBot/internal/generated"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
	"github.com/AlonaBot/AlonaBot/sdk/service"
	"github.com/google/jsonschema-go/jsonschema"
)

// TestServiceExtensions 经真实 Core 和 SDK Session 验证发现、角色授权、回调重入与流式交付。
func TestServiceExtensions(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	const agentID = "alonabot-agent-service-extensions"
	const pluginID = "alonabot-plugin-service-extensions"
	agent := agentServicePeer(t, agentID)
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
	for _, entry := range []struct {
		plugin   *sdk.Plugin
		id, role string
	}{{agent, agentID, "agent"}, {plugin, pluginID, "plugin"}} {
		resources := agentServiceResources(t, entry.id, entry.role)
		resources.ServiceSchemas[deltaID] = deltaJSON
		genresources.Bind(entry.plugin, resources)
	}
	echo := service.JSON[llm.Request, llm.Response](pluginID + "/echo")
	stream := service.StreamJSON[llm.Request, llm.Delta, llm.Response](pluginID + "/stream")
	relay := service.JSON[llm.Request, llm.Response]("@agent/relay")
	service.Serve(plugin, service.JSON[llm.Request, llm.Response]("/echo")).
		Access(service.AccessAllowlist, "@agent").Reentrant().Optional().Priority(5).
		Handle(func(c *sdk.ServiceContext, request llm.Request) (llm.Response, error) {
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
	service.Serve(agent, service.JSON[llm.Request, llm.Response]("/relay")).
		Access(service.AccessPublic).Reentrant().
		Handle(func(c *sdk.ServiceContext, request llm.Request) (llm.Response, error) {
			if !c.Reentrant() {
				return llm.Response{}, fmt.Errorf("agent callback did not report reentry")
			}
			return echo.Call(c, request)
		})
	parts := []string{"one", "two", "three"}
	service.ServeStream(plugin, service.StreamJSON[llm.Request, llm.Delta, llm.Response]("/stream")).
		Access(service.AccessAllowlist, "@agent").
		Handle(func(_ *sdk.ServiceContext, _ llm.Request, emit func(llm.Delta) error) (llm.Response, error) {
			var delivered strings.Builder
			for index, text := range parts {
				if err := emit(llm.Delta{RequestID: "extensions", Sequence: uint64(index), Text: text}); err != nil {
					return llm.Response{Text: delivered.String()}, err
				}
				delivered.WriteString(text)
			}
			return llm.Response{Text: delivered.String(), Model: pluginID}, nil
		})
	service.Serve(agent, service.JSON[llm.Request, llm.Response]("/exercise")).
		Handle(func(c *sdk.ServiceContext, request llm.Request) (llm.Response, error) {
			// 1. 发现保留声明，并按当前 Agent 角色放行 allowlist。
			descriptors, err := service.Discover(c, service.Filter{InputSchemaID: llm.SchemaIn, InputSchemaVersion: 1, OutputSchemaID: llm.SchemaOut, OutputSchemaVersion: 1})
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
			return llm.Response{Text: result.Text + "/" + final.Text}, nil
		})
	listen := "127.0.0.1:0"
	ctx, cancel := context.WithCancel(t.Context())
	core, err := Start(ctx, Options{DataDir: t.TempDir(), Listen: &listen, Components: []Component{PluginComponent(agent), PluginComponent(plugin)}})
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
