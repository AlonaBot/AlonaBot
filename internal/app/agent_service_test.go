//go:build unix

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	coreoptions "github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
	optionsapi "github.com/AlonaBot/AlonaBot/sdk/options"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"github.com/google/jsonschema-go/jsonschema"
)

const (
	serviceCallerID = "service_caller"
	serviceGenerate = "generate"
	servicePrivate  = "private"
	serviceSource   = "@agent/models"
)

// TestAgentServiceRouting 经真实 Core 与 SDK Session 验证 Agent 定位、可信身份和私有选项来源。
func TestAgentServiceRouting(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	caller := sdk.NewPlugin()
	rpc.Register(caller, rpc.JSON[llm.Request, llm.Response](serviceCallerID+"/"+serviceGenerate)).Handle(func(c *sdk.RPCContext, req llm.Request) (llm.Response, error) {
		return llm.Generate(c.Context(), req)
	})
	rpc.Register(caller, rpc.JSON[llm.Request, llm.Response](serviceCallerID+"/"+servicePrivate)).Handle(func(c *sdk.RPCContext, _ llm.Request) (llm.Response, error) {
		_, err := rpc.JSON[optionsapi.Query, optionsapi.Page](serviceSource).Call(c.Context(), optionsapi.Query{Limit: 10})
		return llm.Response{}, err
	})
	const firstID = "first_agent"
	listen := "127.0.0.1:0"
	ctx, cancel := context.WithCancel(t.Context())
	core, err := Start(ctx, Options{DataDir: t.TempDir(), Listen: &listen, Components: []runtime.DevelopmentSource{
		development.PluginComponent(agentServicePeer(firstID)).WithResources(componentresources.Binding{Resources: agentServiceResources(t, firstID, "agent")}).Resolve,
		development.PluginComponent(caller).WithResources(componentresources.Binding{Resources: agentServiceResources(t, serviceCallerID, "plugin")}).Resolve,
	}})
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

	// 1. 别名经 Core 解析，插件调用保留真实身份；私有选项仅由 Core 查询。
	request := llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "  question\n"}}}
	check := func(id string) {
		t.Helper()
		response, failure := callAgentService(t, core, serviceGenerate, request)
		if failure != nil || response.Text != serviceCallerID+":"+request.Messages[0].Text || response.Model != id {
			t.Fatalf("agent response = %+v, %v; want %s", response, failure, id)
		}
		page, err := core.assembly.options.Query(t.Context(), serviceCallerID, coreoptions.ConfigSchema, "model", coreoptions.Query{})
		if err != nil || page.More || len(page.Options) != 1 || page.Options[0].Value != id {
			t.Fatalf("agent options = %+v, %v; want %s", page, err, id)
		}
	}
	check(firstID)
	_, failure := callAgentService(t, core, servicePrivate, request)
	if failure.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("external options call = %v", failure)
	}

	// 2. 替换 Agent 后，同一调用方和配置声明立即定位新角色所有者。
	const replacementID = "replacement_agent"
	replacement := agentServicePeer(replacementID)
	if err := core.assembly.runtime.Do(t.Context(), func(ctx context.Context) error {
		if err := core.assembly.runtime.Stop(firstID, pb.StopReason_STOP_REASON_DISABLE); err != nil {
			return err
		}
		if err := core.store.Uninstall(ctx, firstID, false, false); err != nil {
			return err
		}
		installed, err := core.store.Installs(ctx)
		if err != nil {
			return err
		}
		component := development.PluginComponent(replacement).WithResources(componentresources.Binding{Resources: agentServiceResources(t, replacementID, "agent")})
		entry, err := component.Resolve()
		if err != nil {
			return err
		}
		if err := validateComponents([]runtime.Development{entry}, installed); err != nil {
			return err
		}
		return core.assembly.runtime.StartDevelopment(ctx, entry)
	}); err != nil {
		t.Fatal(err)
	}
	check(replacementID)
}

// agentServicePeer 登记回显可信调用方的模型 RPC，并提供私有配置选项。
func agentServicePeer(id string) *sdk.Plugin {
	p := sdk.NewPlugin()
	rpc.Register(p, llm.GenerateService).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, req llm.Request) (llm.Response, error) {
		return llm.Response{Text: c.Caller() + ":" + req.Messages[0].Text, Model: id}, nil
	})
	optionsapi.Serve(p, "models", func(context.Context, optionsapi.Query) (optionsapi.Page, error) {
		return optionsapi.Page{Options: []optionsapi.Option{{Value: id, Label: id}}}, nil
	})
	return p
}

// agentServiceResources 返回 Agent 和调用方进程使用的显式 Schema。
func agentServiceResources(t *testing.T, id, role string) componentresources.Resources {
	t.Helper()
	input, err := jsonschema.For[llm.Request](nil)
	if err != nil {
		t.Fatal(err)
	}
	output, err := jsonschema.For[llm.Response](nil)
	if err != nil {
		t.Fatal(err)
	}
	optionsInput, err := jsonschema.For[optionsapi.Query](nil)
	if err != nil {
		t.Fatal(err)
	}
	optionsOutput, err := jsonschema.For[optionsapi.Page](nil)
	if err != nil {
		t.Fatal(err)
	}
	schemas := make(map[string][]byte)
	for name, schema := range map[string]*jsonschema.Schema{
		llm.SchemaIn: input, llm.SchemaOut: output,
		validate.OptionsQuerySchemaID: optionsInput, validate.OptionsPageSchemaID: optionsOutput,
	} {
		raw, err := json.Marshal(schema)
		if err != nil {
			t.Fatal(err)
		}
		schemas[name] = raw
	}
	return componentresources.Resources{
		Manifest:       []byte(fmt.Sprintf("id: %s\nname: Service test\nversion: 1.0.0\nsource: test/services\nrole: %s\n", id, role)),
		ServiceSchemas: schemas,
		ConfigSchema:   []byte(fmt.Sprintf(`{"model":{"type":"string","options_from":{"source":%q}}}`, serviceSource)),
	}
}

// callAgentService 通过 Core 路由发起 Agent 相关的服务请求。
func callAgentService(t *testing.T, core *Core, service string, req llm.Request) (llm.Response, *pb.ErrorInfo) {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	response := core.assembly.broker.Call(t.Context(), router.Caller{}, &wire.Inbound{
		Target: serviceCallerID + "/" + service,
		Payload: wire.Payload{
			Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: llm.SchemaIn, SchemaVersion: llm.SchemaVersion, Bytes: data,
		},
	})
	if response.Err != nil {
		return llm.Response{}, response.Err
	}
	if response.Payload.SchemaID != llm.SchemaOut || response.Payload.SchemaVersion != llm.SchemaVersion {
		t.Fatalf("response schema = %+v", response.Payload)
	}
	var result llm.Response
	if err := json.Unmarshal(response.Payload.Bytes, &result); err != nil {
		t.Fatal(err)
	}
	return result, nil
}
