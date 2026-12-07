//go:build unix

package app

import (
	"net/http"
	"slices"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// TestToolOperationsAndWake 验证实际组件同步操作、读取管理策略，并从休眠目录唤醒独立工具路由。
func TestToolOperationsAndWake(t *testing.T) {
	// 1. 通过真实 Session 同步动态操作，再通过管理 API 拒绝该操作。
	const id = "wakeprobe"
	h, core := startIdleProbe(t, operationProbeSource, "")
	t.Cleanup(h.stop)
	h.expect(http.MethodPut, "/api/v1/plugins/"+id+"/sleep-policy", map[string]string{"policy": "never"}, true, http.StatusOK, "")
	h.action("enable", id, http.StatusOK)
	hasOperation := func() bool {
		entries, err := core.assembly.tools.Policies(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(entries, func(entry tool.ToolPolicyEntry) bool {
			return entry.PluginID == id && entry.Service == "agent/probe" && slices.Contains(entry.Identities, tool.OperationIdentity)
		})
	}
	waitTaskState(t, hasOperation)

	h.expect(http.MethodPut, "/api/v1/tools/policies", map[string]string{
		"plugin_id": id, "service": "agent/probe", "policy": "deny",
	}, true, http.StatusOK, "")
	query := &pb.PublishRequest{EventName: "agent/probe"}
	response := core.assembly.broker.Call(t.Context(), router.Caller{}, &wire.Inbound{
		Target: id + "/policies", Payload: operationProbePayload(t, query),
	})
	result := &pb.PublishResponse{}
	if response.Err != nil || proto.Unmarshal(response.Payload.Bytes, result) != nil || result.GetEventId() != "deny" {
		t.Fatalf("operation policy response: %v %v", result, response.Err)
	}

	// 2. 休眠后从仍在线的 Adapter 会话查询并调用工具，确认调用进入同一已提交代次的新 Session。
	previous, ok := core.assembly.router.Caller(id)
	if !ok {
		t.Fatal("missing active provider")
	}
	h.expect(http.MethodPut, "/api/v1/plugins/"+id+"/sleep-policy", map[string]string{"policy": "150ms"}, true, http.StatusOK, "")
	waitIdleRuntime(t, core, id, state.RuntimeSuspended)
	if !hasOperation() {
		t.Fatal("suspended provider lost its operation identity")
	}
	caller, ok := core.assembly.router.Caller("idle-loop")
	if !ok {
		t.Fatal("missing adapter session")
	}
	handle := core.assembly.mux.For(caller)
	response = handle(t.Context(), &wire.Inbound{
		Target: wire.ServiceToolList, Payload: operationProbePayload(t, &pb.ToolListRequest{}),
	})
	listed := &pb.ToolListResponse{}
	if response.Err != nil || proto.Unmarshal(response.Payload.Bytes, listed) != nil ||
		!slices.ContainsFunc(listed.GetTools(), func(entry *pb.ToolInfo) bool { return entry.GetName() == id+"/echo" }) {
		t.Fatalf("suspended tool list: %v %v", listed, response.Err)
	}
	if status, err := core.store.RuntimeStatus(t.Context(), id); err != nil || status.State != state.RuntimeSuspended {
		t.Fatalf("listing changed runtime: %+v %v", status, err)
	}

	parent := &router.Invocation{ProfileID: "default"}
	defer parent.Begin()()
	response = handle(t.Context(), &wire.Inbound{
		Target: wire.ServiceToolInvoke, CallID: 1, ParentCallID: 1, ParentAttach: parent,
		Payload: operationProbePayload(t, &pb.ToolInvokeRequest{Name: id + "/echo", ArgumentsJson: `{"value":"awake"}`}),
	})
	invoked := &pb.ToolInvokeResponse{}
	if response.Err != nil || proto.Unmarshal(response.Payload.Bytes, invoked) != nil || invoked.GetResultJson() != `{"value":"awake"}` {
		t.Fatalf("suspended tool result: %v %v", invoked, response.Err)
	}
	current, ok := core.assembly.router.Caller(id)
	if !ok || current.GenerationID != previous.GenerationID || current.SessionKey == previous.SessionKey {
		t.Fatalf("wake reused the wrong binding: previous=%+v current=%+v", previous, current)
	}
}

// operationProbePayload 编码测试调用使用的固定服务载荷。
func operationProbePayload(t *testing.T, message proto.Message) wire.Payload {
	t.Helper()
	body, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}

	return wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: 1, Bytes: body}
}

const operationProbeSource = `package main

import (
 "context"

 pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
 "github.com/AlonaBot/AlonaBot/sdk"
 "github.com/AlonaBot/AlonaBot/sdk/rpc"
 "github.com/AlonaBot/AlonaBot/sdk/tool"
)

// Value 携带回显工具的具名参数。
type Value struct {
 Value string ` + "`json:\"value\"`" + `
}

// New 注册一个独立工具和一个用于读取操作策略的 RPC。
func New() *sdk.Plugin {
 p := sdk.NewPlugin()
 p.OnActivated(func(ctx context.Context) {
  if err := tool.SyncOperations(ctx, []tool.OperationSpec{{Name: "agent/probe"}}); err != nil && ctx.Err() == nil {
   panic(err)
  }
 })
 tool.Register(p, tool.Tool[Value, Value]{
  Descriptor: tool.Descriptor{Name: "echo", Description: "Echo the value", Access: tool.AccessPublic},
  Handler: func(_ *sdk.ToolContext, in Value) (Value, error) { return in, nil },
 })
 rpc.Register(p, rpc.Proto[*pb.PublishRequest, *pb.PublishResponse]("wakeprobe/policies")).Handle(func(c *sdk.RPCContext, in *pb.PublishRequest) (*pb.PublishResponse, error) {
  policies, err := tool.OperationPolicies(c)
  return &pb.PublishResponse{EventId: string(policies[in.GetEventName()])}, err
 })
 return p
}

// main 启动测试组件。
func main() {
 if err := sdk.Run(New()); err != nil { panic(err) }
}
`
