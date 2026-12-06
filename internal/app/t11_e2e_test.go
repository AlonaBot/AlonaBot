//go:build unix

package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	sdkadapter "github.com/AlonaBot/AlonaBot/sdk/adapter"
	conversationapi "github.com/AlonaBot/AlonaBot/sdk/conversation"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	toolapi "github.com/AlonaBot/AlonaBot/sdk/tool"
	"google.golang.org/protobuf/proto"
)

const (
	t11Provider       = "tool-provider"
	t11Caller         = "tool-caller"
	t11InputSchema    = `{"type":"object","properties":{"value":{"type":"string"},"key":{"type":"string"}},"required":["value","key"]}`
	t11Description    = "Echo the supplied value"
	t11PartialMessage = "partial tool result"
)

type t11Arguments struct {
	Value string `json:"value"`
	Key   string `json:"key"`
}
type t11Command struct {
	Key, Action, Name, Arguments, Summary, Conversation string
	Entries                                             []string
	From                                                uint64
}
type t11Stored struct {
	Seq  uint64
	JSON string
}
type t11Reply struct {
	Code, Error, Result string
	Tools               []toolapi.Info
	LastSeq, Next       uint64
	More                bool
	Entries             []t11Stored
}

// t11Process 按夹具模式运行真实工具调用方、提供方或平台进程。
func t11Process(mode string) error {
	if mode == "t11-permissions" {
		return t11PermissionProcess()
	}
	if strings.HasPrefix(mode, "t11-adapter") {
		a := &t11Adapter{}
		return inproc.Adapter.RunProcess(sdkadapter.Bind(a), componentresources.Binding{Entry: inproc.AdapterEntry(a)})
	}
	return runPipelinePlugin(t11Plugin(mode), t11Resources())
}

// t11Plugin 构造工具调用测试节点，按模式公开不同访问策略的工具或登记驱动调用的事件和观察 Hook。
func t11Plugin(mode string) *sdk.Plugin {
	p := sdk.NewPlugin()
	id := os.Getenv(pipelineIDEnv)
	rpc.Register(p, rpc.JSON[t11Command, t11Reply](id+"/probe")).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, in t11Command) (t11Reply, error) { return t11Execute(c, in) })

	if mode == "t11-provider" {
		// 1. 保留一个纯 RPC 和一个与工具同短名的 RPC，分别返回可区分的结果。
		for _, name := range []string{"rpc", "direct"} {
			rpc.Register(p, rpc.JSON[t11Arguments, t11Arguments](id+"/"+name)).Access(rpc.AccessPublic).Handle(func(_ *sdk.RPCContext, in t11Arguments) (t11Arguments, error) {
				in.Value = "rpc:" + name
				return in, nil
			})
		}

		// 2. 独立注册工具，回显实参并在指定输入上返回可检查的部分结果。
		for _, entry := range []struct {
			name      string
			access    toolapi.Access
			allowlist []string
			policy    toolapi.Default
		}{
			{"run", toolapi.AccessPublic, nil, toolapi.DefaultConfirm},
			{"direct", toolapi.AccessPublic, nil, toolapi.DefaultAllow},
			{"listed", toolapi.AccessAllowlist, []string{t11Caller}, toolapi.DefaultAllow},
			{"hidden", toolapi.AccessAllowlist, []string{"someone-else"}, toolapi.DefaultAllow},
		} {
			toolapi.Register(p, toolapi.Tool[t11Arguments, t11Arguments]{
				Descriptor: toolapi.Descriptor{Name: entry.name, Description: t11Description, Access: entry.access, Allowlist: entry.allowlist, DefaultPolicy: entry.policy},
				Handler: func(c *sdk.ToolContext, in t11Arguments) (t11Arguments, error) {
					b, err := json.Marshal(in)
					if err != nil {
						return in, err
					}
					if err := pipelineAudit(pipelineRecord{Stage: "execute", Route: entry.name, Text: in.Key, Value: string(b), User: c.User(), Session: c.Session(), Action: c.Caller()}); err != nil {
						return in, err
					}
					if in.Key == "partial" {
						return in, errcode.FailedPrecondition.New(t11PartialMessage)
					}
					if in.Key == "partial-internal" {
						return in, errcode.Internal.New(t11PartialMessage)
					}
					return in, nil
				},
			})
		}
	} else {
		p.On(eventapi.MessageCreated).ID("invoke").Handle(func(c *sdk.EventContext) error {
			var in t11Command
			if err := json.Unmarshal([]byte(c.Text()), &in); err != nil {
				return err
			}
			out, err := t11Execute(c, in)
			if err != nil {
				return err
			}
			b, err := json.Marshal(out)
			if err != nil {
				return err
			}
			return pipelineAudit(pipelineRecord{Stage: "result", Text: in.Key, Value: string(b), Code: out.Code, User: c.User(), Session: c.Session()})
		})
		p.BeforeSend().ID("audit").Handle(func(_ *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
			return chain, pipelineAudit(pipelineRecord{Stage: "before", Text: chain.Text()})
		})
	}
	return p
}

// t11Execute 通过 SDK 执行测试命令，业务错误与可用结果都回显给测试进程。
func t11Execute(c interface{ Context() context.Context }, in t11Command) (t11Reply, error) {
	var out t11Reply
	var err error
	switch in.Action {
	case "list":
		out.Tools, err = toolapi.List(c.Context())
	case "invoke":
		var result json.RawMessage
		result, err = toolapi.Invoke(c.Context(), in.Name, json.RawMessage(in.Arguments))
		out.Result = string(result)
	case "rpc":
		var arguments, result t11Arguments
		if err := json.Unmarshal([]byte(in.Arguments), &arguments); err != nil {
			return out, err
		}
		result, err = rpc.JSON[t11Arguments, t11Arguments](in.Name).Call(c.Context(), arguments)
		out.Result = result.Value
	case "operation":
		err = toolapi.Confirm(c.Context(), in.Name, in.Summary, toolapi.Unspecified)
		if err == nil {
			err = pipelineAudit(pipelineRecord{Stage: "operation", Text: in.Key, Route: in.Name})
		}
	case "append":
		entries := make([]json.RawMessage, len(in.Entries))
		for i, e := range in.Entries {
			entries[i] = json.RawMessage(e)
		}
		out.LastSeq, err = conversationapi.Append(c.Context(), in.Conversation, entries...)
	case "read":
		var entries []conversationapi.Entry
		entries, out.Next, out.More, err = conversationapi.List(c.Context(), in.Conversation, in.From)
		for _, entry := range entries {
			out.Entries = append(out.Entries, t11Stored{Seq: entry.Seq, JSON: string(entry.Entry)})
		}
	case "clear":
		err = conversationapi.Clear(c.Context(), in.Conversation)
	default:
		return out, fmt.Errorf("unknown command %q", in.Action)
	}
	out.Code = chainCode(err).String()
	if err != nil {
		out.Error = err.Error()
	}
	return out, nil
}

type t11Adapter struct{}
type t11Loop struct {
	pipelineLoop
}

// Start 绑定实例，平台输入沿用真实 Action 入口。
func (a *t11Adapter) Start(_ context.Context, _ sdkadapter.StartRequest, core sdkadapter.Core) (*t11Loop, error) {
	return &t11Loop{pipelineLoop: pipelineLoop{core: core}}, nil
}

// SendChain 记录 Core 发到平台的完整文本和两枚 token。
func (i *t11Loop) SendChain(_ context.Context, to string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	return i.receipt("send", to, "", chain)
}

// Edit 记录确认完成后的文本与实际剩余按钮。
func (i *t11Loop) Edit(_ context.Context, to string, id string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	return i.receipt("edit", to, id, chain)
}

// receipt 记录平台发送或修改，并返回确认消息使用的回执。
func (i *t11Loop) receipt(stage string, to string, id string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	i.mu.Lock()
	defer i.mu.Unlock() // 平台消息编号和对应审计保持相同次序。
	i.sequence++
	if id == "" {
		id = strconv.Itoa(i.sequence)
	}
	record := pipelineRecord{Stage: stage, Text: chain.Text(), Session: to, MessageID: id}
	for _, segment := range chain {
		if buttons, ok := segment.(message.ButtonsSegment); ok {
			for _, row := range buttons.Rows {
				for _, button := range row {
					record.Tokens = append(record.Tokens, button.CoreToken)
					record.Labels = append(record.Labels, button.Label)
				}
			}
		}
	}
	if err := pipelineAudit(record); err != nil {
		return nil, errcode.Internal.New(err.Error())
	}
	return &message.SendResult{Status: message.SendAccepted, Session: to, AdapterInstanceID: pipelineInstanceID, PrimaryPlatformMessageID: id, PlatformMessageIDs: []string{id}}, nil
}

// t11Harness 装配测试 Core 并启动工具调用方、提供方和平台。
func t11Harness(t *testing.T, stdio bool, values tune.Values, adapterMode string) *pipelineHarness {
	t.Helper()
	h := newPipelineAt(t, t.TempDir(), values, stdio)
	t11Components(h, adapterMode, true)
	return h
}

// t11ArgumentsFor 生成含场景键及固定原文的工具参数。
func t11ArgumentsFor(key string) string {
	return `{"value":"原文 & value","key":` + strconv.Quote(key) + `}`
}

// t11Begin 通过平台启动一次指定权限的调用，并返回结果键和审计起点。
func t11Begin(h *pipelineHarness, in t11Command, permissions ...string) (string, int) {
	h.t.Helper()
	start := len(h.snapshot())
	in.Key = in.Action + "-" + strconv.Itoa(start)
	if in.Arguments == "" {
		in.Arguments = t11ArgumentsFor(in.Key)
	}
	b, err := json.Marshal(in)
	if err != nil {
		h.t.Fatal(err)
	}
	h.inject(pipelineInput{Text: string(b), User: "alice", Permissions: permissions})
	return in.Key, start
}

// t11Result 等待指定调用完成并解析结果记录。
func t11Result(h *pipelineHarness, key string) t11Reply {
	h.t.Helper()
	h.await(func(records []pipelineRecord) bool {
		return slices.ContainsFunc(records, func(r pipelineRecord) bool { return r.Stage == "result" && r.Text == key })
	})
	h.idle()
	for _, r := range h.snapshot() {
		if r.Stage == "result" && r.Text == key {
			var out t11Reply
			if err := json.Unmarshal([]byte(r.Value), &out); err != nil {
				h.t.Fatal(err)
			}
			return out
		}
	}
	h.t.Fatal("missing result")
	return t11Reply{}
}

// t11Code 核对工具结果中的公开错误码。
func t11Code(t *testing.T, out t11Reply, want errcode.Code) {
	t.Helper()
	if out.Code != want.String() {
		t.Fatalf("code=%s want=%s error=%s", out.Code, want, out.Error)
	}
}

// t11Root 以 Core 身份发起无父探针，并解码真实 RPC 结果。
func t11Root(h *pipelineHarness, id string, in t11Command) t11Reply {
	h.t.Helper()
	return t11ProbeReply(h, t11Probe(h, h.t.Context(), id, in, nil))
}

// t11Probe 保留给定的可信父附件，经生产 Broker 调用插件探针。
func t11Probe(h *pipelineHarness, ctx context.Context, id string, in t11Command, parent *router.Invocation) wire.Response {
	h.t.Helper()
	b, err := json.Marshal(in)
	if err != nil {
		h.t.Fatal(err)
	}
	request := &wire.Inbound{Target: id + "/probe", Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: chainSchema[t11Command](), SchemaVersion: 1, Bytes: b}}
	if parent != nil {
		request.ParentAttach = parent
	}
	return h.assembly.mux.For(router.Caller{})(ctx, request)
}

// t11ProbeReply 解码探针回包，外层 Broker 或载荷失败时终止当前测试。
func t11ProbeReply(h *pipelineHarness, response wire.Response) t11Reply {
	h.t.Helper()
	if response.Err != nil {
		h.t.Fatalf("probe: %v", response.Err)
	}
	var out t11Reply
	if err := json.Unmarshal(response.Payload.Bytes, &out); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// t11ToolRequest 构造固定工具服务的请求，并绑定仅由 Core 保留的可信父附件。
func t11ToolRequest(t *testing.T, target string, parent *router.Invocation, message proto.Message) *wire.Inbound {
	t.Helper()
	data, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return &wire.Inbound{Target: target, ParentCallID: 1, ParentAttach: parent,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: 1, Bytes: data}}
}

// t11Count 统计指定阶段已记录的事件。
func t11Count(h *pipelineHarness, stage string) int { return len(pipelineStages(h.snapshot(), stage)) }

// t11Prompt 等待调用产生确认消息，取出按钮回执记录。
func t11Prompt(h *pipelineHarness, start int) pipelineRecord {
	h.t.Helper()
	h.await(func(records []pipelineRecord) bool {
		return slices.ContainsFunc(records[start:], func(r pipelineRecord) bool { return r.Stage == "send" })
	})
	for _, r := range h.snapshot()[start:] {
		if r.Stage == "send" {
			if len(r.Tokens) != 2 || r.Tokens[0] == "" || r.Tokens[1] == "" || r.Tokens[0] == r.Tokens[1] {
				h.t.Fatalf("invalid confirmation tokens: %+v", r)
			}
			return r
		}
	}
	h.t.Fatal("missing prompt")
	return pipelineRecord{}
}

// t11Click 以给定用户提交确认按钮事件。
func t11Click(h *pipelineHarness, token, user string) {
	h.t.Helper()
	h.inject(pipelineInput{Token: token, User: user})
}

// t11Policy 通过工具管理服务设置指定工具的策略覆盖。
func t11Policy(h *pipelineHarness, service string, p pb.ToolPolicy) {
	h.t.Helper()
	if err := tool.New(h.store, h.assembly.router, h.assembly.agentID).SetPolicy(h.t.Context(), state.ToolPolicy{PluginID: t11Provider, Service: service, Policy: p}); err != nil {
		h.t.Fatal(err)
	}
}

// t11Directory 核对调用方可见的工具目录及生效策略。
func t11Directory(h *pipelineHarness, want map[string]string) {
	h.t.Helper()
	out := t11Root(h, t11Caller, t11Command{Action: "list"})
	t11Code(h.t, out, 0)
	got := map[string]string{}
	for _, entry := range out.Tools {
		got[entry.Name] = string(entry.Policy)
		if entry.Description != t11Description || entry.InputSchema == nil {
			h.t.Fatalf("tool metadata=%+v", entry)
		}
		var schema, expected any
		if err := json.Unmarshal(entry.InputSchema, &schema); err != nil {
			h.t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(t11InputSchema), &expected); err != nil {
			h.t.Fatal(err)
		}
		if !reflect.DeepEqual(schema, expected) {
			h.t.Fatalf("schema=%s", entry.InputSchema)
		}
	}
	if !reflect.DeepEqual(got, want) {
		h.t.Fatalf("directory=%v want=%v", got, want)
	}
}

// TestToolsAndConversations 验证真实插件、Core 与回环平台间的工具和会话契约。
func TestToolsAndConversations(t *testing.T) { t11Matrix(t, false) }

// TestToolRoutesOverStdio 验证独立工具与 RPC 共用 stdio Session 时的主路径与部分结果。
func TestToolRoutesOverStdio(t *testing.T) { t11RouteIsolation(t, true) }

// t11RouteIsolation 验证工具与 RPC 独立索引，同名声明可区分，并保留有效结果和业务错误。
func t11RouteIsolation(t *testing.T, stdio bool) {
	h := t11Harness(t, stdio, tune.Defaults(), "t11-adapter")
	t11Directory(h, map[string]string{t11Provider + "/run": "confirm", t11Provider + "/direct": "allow", t11Provider + "/listed": "allow"})
	for _, tc := range []struct {
		action, name string
		code         errcode.Code
		result, key  string
	}{
		{"rpc", "listed", errcode.NotFound, "", ""},
		{"invoke", "rpc", errcode.NotFound, "", ""},
		{"rpc", "rpc", 0, "rpc:rpc", ""},
		{"rpc", "direct", 0, "rpc:direct", ""},
		{"invoke", "direct", errcode.FailedPrecondition, "", "partial"},
		{"invoke", "direct", errcode.Internal, "", "partial-internal"},
	} {
		out := t11Root(h, t11Caller, t11Command{Action: tc.action, Name: t11Provider + "/" + tc.name, Arguments: t11ArgumentsFor(tc.key)})
		t11Code(t, out, tc.code)
		if tc.key != "" {
			var got t11Arguments
			if err := json.Unmarshal([]byte(out.Result), &got); err != nil || got != (t11Arguments{Value: "原文 & value", Key: tc.key}) || out.Error != tc.code.New(t11PartialMessage).Error() {
				t.Fatalf("partial tool result: %+v, decode error: %v", out, err)
			}
		} else if out.Result != tc.result {
			t.Fatalf("%s %s: %+v, want result %q", tc.action, tc.name, out, tc.result)
		}
	}
	if records := slices.DeleteFunc(h.snapshot(), func(r pipelineRecord) bool { return r.Stage != "execute" }); len(records) != 2 || slices.ContainsFunc(records, func(r pipelineRecord) bool { return r.Action != t11Caller || r.Route != "direct" }) {
		t.Fatalf("unexpected tool dispatch: %+v", records)
	}
}

// t11ConfirmationBindings 检查确认期间的同代重连、父调用取消，以及下发给原始协作方的可信上下文。
func t11ConfirmationBindings(t *testing.T) {
	h := t11Harness(t, false, tune.Defaults(), "t11-adapter")

	// 1. 等待确认时更换提供方 Session，允许和拒绝都必须复核同代次的原绑定。
	h.stop(h.components[t11Provider])
	current := h.launch(t11Provider, "t11-permissions", 0)
	t11Policy(h, "run", pb.ToolPolicy_TOOL_POLICY_CONFIRM)
	for _, button := range []int{0, 1} {
		key, start := t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/run"}, "loop.owner")
		prompt := t11Prompt(h, start)
		old := current
		h.stop(old)
		current = h.launch(t11Provider, "t11-permissions", 0)
		if current.caller.GenerationID != old.caller.GenerationID || current.caller.SessionKey == old.caller.SessionKey {
			t.Fatalf("expected a new session in the same generation: old=%+v new=%+v", old.caller, current.caller)
		}
		t11Click(h, prompt.Tokens[button], "alice")
		t11Code(t, t11Result(h, key), errcode.Unavailable)
	}
	if t11Count(h, "execute") != 0 {
		t.Fatal("replacement received an invocation confirmed for the previous session")
	}

	// 2. 从真实探针 RPC 继承 Actor、线程、配置文件、权限范围、禁发标志和 trace。
	const profileID = "tools-bound"
	ctx := t.Context()
	if err := h.store.CreateProfile(ctx, state.Profile{ID: profileID, Name: profileID}, "", nil); err != nil {
		t.Fatal(err)
	}
	profileTool := state.ProfileTool{ProfileID: profileID, PluginID: t11Provider, Name: "run", Policy: "allow"}
	if err := h.store.PutProfileTools(ctx, []state.ProfileTool{profileTool}); err != nil {
		t.Fatal(err)
	}
	target := &pb.Target{AdapterId: "loop", AdapterInstanceId: pipelineInstanceID, AccountId: pipelineAccountID, ChatId: "group", ThreadId: proto.String("topic")}
	actor := &pb.Actor{ExternalUserId: "alice", AdapterInstanceId: pipelineInstanceID, Permissions: []string{"chat_admin"}}
	parent := &router.Invocation{ProfileID: profileID, SendForbidden: true, Chain: []string{"ancestor"}, Scopes: []string{"test-scope"}, TraceID: bytes.Repeat([]byte{1}, 16),
		DefaultTarget: target, Event: &pb.Event{Actor: actor, ChatType: pb.ChatType_CHAT_TYPE_GROUP}}
	defer parent.Begin()()
	command := t11Command{Action: "invoke", Name: t11Provider + "/run", Arguments: t11ArgumentsFor("trusted")}
	sent := t11Count(h, "send")
	t11Code(t, t11ProbeReply(h, t11Probe(h, ctx, t11Caller, command, parent)), 0)
	records := slices.DeleteFunc(h.snapshot(), func(r pipelineRecord) bool { return r.Stage != "tool-context" })
	want := &pb.InvocationContext{Actor: actor, DefaultTarget: target, ChatType: parent.Event.GetChatType(), ProfileId: profileID,
		PluginChain: []string{"ancestor", "", t11Caller}, Scopes: parent.Scopes, SendForbidden: true}
	got := &pb.InvocationContext{}
	if len(records) != 1 || records[0].Action != t11Caller || records[0].Token != hex.EncodeToString(parent.TraceID) || json.Unmarshal([]byte(records[0].Value), got) != nil || !proto.Equal(got, want) {
		t.Fatalf("trusted tool context: %+v, want %v", records, want)
	}

	// 3. 恢复全局确认后验证禁发早于签发，取消或父期限到达会撤销两枚 token。
	profileTool.Policy = "inherit"
	if err := h.store.PutProfileTools(ctx, []state.ProfileTool{profileTool}); err != nil {
		t.Fatal(err)
	}
	t11Code(t, t11ProbeReply(h, t11Probe(h, ctx, t11Caller, command, parent)), errcode.FailedPrecondition)
	if t11Count(h, "send") != sent || t11Count(h, "execute") != 1 {
		t.Fatal("outbound hook started confirmation or ran the tool")
	}
	parent.SendForbidden = false
	handle := h.assembly.mux.For(h.components[t11Caller].caller)
	invoke := t11ToolRequest(t, wire.ServiceToolInvoke, parent, &pb.ToolInvokeRequest{Name: command.Name, ArgumentsJson: command.Arguments})
	confirm := t11ToolRequest(t, wire.ServiceToolConfirm, parent, &pb.ToolConfirmRequest{Operation: "write"})
	for _, code := range []pb.ErrorCode{pb.ErrorCode_ERROR_CODE_CANCELLED, pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED} {
		start := len(h.snapshot())
		var callCtx context.Context
		var cancel context.CancelFunc
		if code == pb.ErrorCode_ERROR_CODE_CANCELLED {
			callCtx, cancel = context.WithCancel(ctx)
		} else {
			callCtx, cancel = context.WithTimeout(ctx, 2*time.Second)
		}
		defer cancel()
		result := make(chan wire.Response, 1)
		go func() { result <- handle(callCtx, invoke) }()
		prompt := t11Prompt(h, start)
		if code == pb.ErrorCode_ERROR_CODE_CANCELLED {
			cancel()
		}
		chainAssertCode(t, chainReceive(t, result), code)
		chainAssertCode(t, handle(callCtx, confirm), code)
		for _, token := range prompt.Tokens {
			chainEventually(t, func() bool {
				_, err := h.store.GetButtonToken(ctx, token)
				return errors.Is(err, state.ErrNotFound)
			})
			t11Click(h, token, "alice")
		}
	}
	h.idle()
	if t11Count(h, "execute") != 1 {
		t.Fatal("cancelled confirmation dispatched the tool")
	}
}

// t11Matrix 运行真实工具、策略确认和持久会话的 TCP 集成场景。
func t11Matrix(t *testing.T, stdio bool) {
	t.Run("route_isolation", func(t *testing.T) { t11RouteIsolation(t, stdio) })
	t.Run("confirmation_bindings", func(t *testing.T) { t11ConfirmationBindings(t) })
	t.Run("policies", func(t *testing.T) {
		h := t11Harness(t, stdio, tune.Defaults(), "t11-adapter")
		t11Policy(h, "direct", pb.ToolPolicy_TOOL_POLICY_DENY)
		t11Directory(h, map[string]string{t11Provider + "/run": "confirm", t11Provider + "/listed": "allow"})
		for _, step := range []struct {
			policy     pb.ToolPolicy
			click      int
			code       errcode.Code
			executions int
		}{
			{pb.ToolPolicy_TOOL_POLICY_ALLOW, -1, 0, 1}, {pb.ToolPolicy_TOOL_POLICY_CONFIRM, 0, 0, 2}, {pb.ToolPolicy_TOOL_POLICY_DENY, -1, errcode.PermissionDenied, 2}, {pb.ToolPolicy_TOOL_POLICY_CONFIRM, 1, errcode.PermissionDenied, 2},
		} {
			t11Policy(h, "run", step.policy)
			key, start := t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/run", Arguments: t11ArgumentsFor("policy")})
			if step.click >= 0 {
				prompt := t11Prompt(h, start)
				if t11Count(h, "execute") != step.executions-1 && step.click == 0 {
					t.Fatal("tool ran before confirmation")
				}
				t11Click(h, prompt.Tokens[step.click], "alice")
			}
			out := t11Result(h, key)
			t11Code(t, out, step.code)
			if step.code == 0 {
				var got t11Arguments
				if err := json.Unmarshal([]byte(out.Result), &got); err != nil {
					t.Fatal(err)
				}
				if got.Key != "policy" || got.Value != "原文 & value" {
					t.Fatalf("tool output=%+v", got)
				}
			}
			if n := t11Count(h, "execute"); n != step.executions {
				t.Fatalf("executions=%d want=%d", n, step.executions)
			}
		}
	})
	t.Run("confirmations", func(t *testing.T) {
		for _, scenario := range []string{"allow", "deny", "timeout", "other_actor"} {
			t.Run(scenario, func(t *testing.T) {
				values := tune.Defaults()
				if scenario == "timeout" {
					var err error
					values, _, err = tune.Parse([]string{"TOOL_CONFIRM_TIMEOUT=2s"})
					if err != nil {
						t.Fatal(err)
					}
				}
				h := t11Harness(t, stdio, values, "t11-adapter")
				key, start := t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/run"})
				prompt := t11Prompt(h, start)
				t11AssertPrompt(t, prompt, t11Provider+"/run", t11ArgumentsFor(key), true)
				if t11Count(h, "execute") != 0 || t11Count(h, "result") != 0 {
					t.Fatal("confirmation did not wait")
				}
				if scenario == "other_actor" {
					t11Click(h, prompt.Tokens[0], "bob")
					// 同步服务调用充当进程审计屏障，确认仍须等待原 Actor。
					t11Code(t, t11Root(h, t11Caller, t11Command{Action: "list"}), 0)
					if t11Count(h, "execute") != 0 || t11Count(h, "result") != 0 {
						t.Fatal("another actor completed confirmation")
					}
				}
				want := errcode.Code(0)
				executions := 1
				switch scenario {
				case "deny":
					want = errcode.PermissionDenied
					executions = 0
					t11Click(h, prompt.Tokens[1], "alice")
				case "timeout":
					want = errcode.DeadlineExceeded
					executions = 0
				default:
					t11Click(h, prompt.Tokens[0], "alice")
				}
				t11Code(t, t11Result(h, key), want)
				if scenario != "timeout" {
					t11AssertEdit(h, prompt, t11Provider+"/run", scenario != "deny")
				}
				for _, token := range prompt.Tokens {
					t11Click(h, token, "alice")
				}
				t11Code(t, t11Root(h, t11Caller, t11Command{Action: "list"}), 0)
				h.idle()
				if n := t11Count(h, "execute"); n != executions {
					t.Fatalf("replayed tokens changed executions: %d want %d", n, executions)
				}
				if t11Count(h, "before") != 0 {
					t.Fatal("confirmation reached caller BeforeSend")
				}
			})
		}
	})
	t.Run("operations", func(t *testing.T) {
		h := t11Harness(t, stdio, tune.Defaults(), "t11-adapter")
		const operation = "mcp/x/y"
		const summary = "Write {\"path\":\"示例.txt\",\"value\":7}"
		if err := h.assembly.tools.SetPolicy(t.Context(), state.ToolPolicy{PluginID: t11Caller, Service: operation, Policy: pb.ToolPolicy_TOOL_POLICY_CONFIRM}); err != nil {
			t.Fatal(err)
		}
		key, start := t11Begin(h, t11Command{Action: "operation", Name: operation, Summary: summary})
		prompt := t11Prompt(h, start)
		t11AssertPrompt(t, prompt, operation, summary, false)
		if t11Count(h, "operation") != 0 || t11Count(h, "result") != 0 {
			t.Fatal("operation ran before confirmation")
		}
		for _, token := range prompt.Tokens {
			binding, err := h.store.GetButtonToken(t.Context(), token)
			if err != nil || binding.PluginID != t11Caller || binding.Purpose != "confirm" {
				t.Fatalf("operation token binding=%+v error=%v", binding, err)
			}
		}
		t11Click(h, prompt.Tokens[0], "alice")
		t11Code(t, t11Result(h, key), 0)
		t11AssertEdit(h, prompt, operation, true)
		if t11Count(h, "operation") != 1 || t11Count(h, "execute") != 0 || t11Count(h, "before") != 0 {
			t.Fatal("operation audit mismatch")
		}
	})
	t.Run("runtime_policy", func(t *testing.T) {
		h := t11Harness(t, stdio, tune.Defaults(), "t11-adapter")
		provider, caller := h.components[t11Provider], h.components[t11Caller]
		providerPID, callerPID := provider.process.Pid(), caller.process.Pid()
		providerSession, callerSession := provider.instance.Session, caller.instance.Session
		catalog := tool.New(h.store, h.assembly.router, h.assembly.agentID)
		executions := 0
		for _, policy := range []pb.ToolPolicy{pb.ToolPolicy_TOOL_POLICY_ALLOW, pb.ToolPolicy_TOOL_POLICY_CONFIRM, pb.ToolPolicy_TOOL_POLICY_DENY, pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED} {
			t11Policy(h, "run", policy)
			effective := policy
			if effective == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
				effective = pb.ToolPolicy_TOOL_POLICY_CONFIRM
			}
			actual, err := catalog.Effective(t.Context(), t11Provider, "run")
			if err != nil || actual != effective {
				t.Fatalf("effective=%v want=%v error=%v", actual, effective, err)
			}
			entries, err := catalog.Policies(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(entries, func(e tool.ToolPolicyEntry) bool {
				return e.PluginID == t11Provider && e.Service == "run" && e.Default == pb.ToolPolicy_TOOL_POLICY_CONFIRM && e.Override == policy
			}) {
				t.Fatalf("saved policies=%+v", entries)
			}
			want := map[string]string{t11Provider + "/direct": "allow", t11Provider + "/listed": "allow"}
			if effective != pb.ToolPolicy_TOOL_POLICY_DENY {
				want[t11Provider+"/run"] = strings.ToLower(strings.TrimPrefix(effective.String(), "TOOL_POLICY_"))
			}
			t11Directory(h, want)
			key, start := t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/run"})
			if effective == pb.ToolPolicy_TOOL_POLICY_CONFIRM {
				prompt := t11Prompt(h, start)
				t11Click(h, prompt.Tokens[0], "alice")
			}
			code := errcode.Code(0)
			if effective == pb.ToolPolicy_TOOL_POLICY_DENY {
				code = errcode.PermissionDenied
			} else {
				executions++
			}
			t11Code(t, t11Result(h, key), code)
			if t11Count(h, "execute") != executions {
				t.Fatal("policy execution count mismatch")
			}
			if providerPID != provider.process.Pid() || callerPID != caller.process.Pid() || providerSession != provider.instance.Session || callerSession != caller.instance.Session || provider != h.components[t11Provider] || caller != h.components[t11Caller] {
				t.Fatal("policy update replaced a process or session")
			}
		}
	})

	t.Run("service_access", func(t *testing.T) {
		h := t11Harness(t, stdio, tune.Defaults(), "t11-adapter")
		t11Directory(h, map[string]string{t11Provider + "/run": "confirm", t11Provider + "/direct": "allow", t11Provider + "/listed": "allow"})
		key, _ := t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/hidden"})
		t11Code(t, t11Result(h, key), errcode.NotFound)
		if t11Count(h, "execute") != 0 {
			t.Fatal("inaccessible service executed")
		}
		key, _ = t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/listed"}, "loop.owner")
		t11Code(t, t11Result(h, key), 0)
		records := h.snapshot()
		if !slices.ContainsFunc(records, func(r pipelineRecord) bool {
			return r.Stage == "execute" && r.Route == "listed" && r.Text == key && r.User == "loop:alice" && r.Session == "loop:group#topic"
		}) {
			t.Fatal("service lost actor or default target")
		}

		// 权限入口尚由协议声明；换成原始 wire provider，调用方与平台仍是 SDK 进程。
		h.stop(h.components[t11Provider])
		h.launch(t11Provider, "t11-permissions", 0)
		executions := t11Count(h, "execute")
		for _, policy := range []pb.ToolPolicy{pb.ToolPolicy_TOOL_POLICY_ALLOW, pb.ToolPolicy_TOOL_POLICY_CONFIRM} {
			t11Policy(h, "run", policy)
			key, start := t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/run"})
			t11Code(t, t11Result(h, key), errcode.PermissionDenied)
			if t11Count(h, "execute") != executions || slices.ContainsFunc(h.snapshot()[start:], func(r pipelineRecord) bool { return r.Stage == "send" }) {
				t.Fatal("required permissions were bypassed")
			}
			key, start = t11Begin(h, t11Command{Action: "invoke", Name: t11Provider + "/run"}, "loop.owner")
			if policy == pb.ToolPolicy_TOOL_POLICY_CONFIRM {
				prompt := t11Prompt(h, start)
				if t11Count(h, "execute") != executions {
					t.Fatal("permissioned tool ran before confirmation")
				}
				t11Click(h, prompt.Tokens[0], "alice")
			}
			t11Code(t, t11Result(h, key), 0)
			executions++
			if t11Count(h, "execute") != executions {
				t.Fatal("permissioned execution count mismatch")
			}
			if !slices.ContainsFunc(h.snapshot(), func(r pipelineRecord) bool {
				return r.Stage == "execute" && r.Text == key && r.User == "alice" && r.Session == "group" && r.Instance == pipelineInstanceID && r.Account == pipelineAccountID && r.Value == "topic" && slices.Contains(r.Permissions, "user") && slices.Contains(r.Permissions, "loop.owner") && slices.Contains(r.Permissions, "chat_admin") && !slices.Contains(r.Permissions, "admin")
			}) {
				t.Fatal("wire service lost inherited actor, permissions or default target")
			}
		}
	})

	t.Run("conversations", func(t *testing.T) {
		dir := t.TempDir()
		const key = "shared"
		var providerWant, callerWant []t11Stored
		t.Run("write_and_close", func(t *testing.T) {
			h := newPipelineAt(t, dir, tune.Defaults(), stdio)
			t11Components(h, "t11-adapter", true)
			first := []string{`{ "index": 1 }`, `{"index":2}`}
			out := t11Root(h, t11Provider, t11Command{Action: "append", Conversation: key, Entries: first})
			t11Code(t, out, 0)
			if out.LastSeq != 2 {
				t.Fatalf("batch last sequence=%d", out.LastSeq)
			}
			third := `{ "index" : 3 }`
			out = t11Root(h, t11Provider, t11Command{Action: "append", Conversation: key, Entries: []string{third}})
			t11Code(t, out, 0)
			if out.LastSeq != 3 {
				t.Fatalf("next sequence=%d", out.LastSeq)
			}
			providerWant = []t11Stored{{1, first[0]}, {2, first[1]}, {3, third}}
			out = t11Root(h, t11Provider, t11Command{Action: "append", Conversation: key, Entries: []string{`{"rollback":true}`, `{"broken":`}})
			t11Code(t, out, errcode.InvalidArgument)
			actual, _ := t11ReadAll(h, t11Provider, key)
			if !reflect.DeepEqual(actual, providerWant) {
				t.Fatal("failed batch changed stored entries")
			}
			fourth := `{"index":4,"after":"failed batch"}`
			out = t11Root(h, t11Provider, t11Command{Action: "append", Conversation: key, Entries: []string{fourth}})
			t11Code(t, out, 0)
			if out.LastSeq != 4 {
				t.Fatalf("failed batch consumed a sequence: %d", out.LastSeq)
			}
			providerWant = append(providerWant, t11Stored{4, fourth})
			total := 0
			for i := 0; i < 6; i++ {
				entry := fmt.Sprintf(`{ "index": %d, "text": "%s" }`, i, strings.Repeat(string(rune('a'+i)), 1<<20))
				total += len(entry)
				out = t11Root(h, t11Provider, t11Command{Action: "append", Conversation: key, Entries: []string{entry}})
				t11Code(t, out, 0)
				wantSeq := uint64(len(providerWant) + 1)
				if out.LastSeq != wantSeq {
					t.Fatalf("large append sequence=%d want=%d", out.LastSeq, wantSeq)
				}
				providerWant = append(providerWant, t11Stored{wantSeq, entry})
			}
			actual, pages := t11ReadAll(h, t11Provider, key)
			if total <= wire.MaxFrame || pages < 2 || !reflect.DeepEqual(actual, providerWant) {
				t.Fatalf("paged contents changed: bytes=%d pages=%d entries=%d", total, pages, len(actual))
			}
			callerEntry := `{ "owner": "caller" }`
			out = t11Root(h, t11Caller, t11Command{Action: "append", Conversation: key, Entries: []string{callerEntry}})
			t11Code(t, out, 0)
			callerWant = []t11Stored{{1, callerEntry}}
			actual, _ = t11ReadAll(h, t11Caller, key)
			if !reflect.DeepEqual(actual, callerWant) {
				t.Fatal("same-key conversation crossed plugin identity")
			}
			out = t11Root(h, t11Caller, t11Command{Action: "clear", Conversation: key})
			t11Code(t, out, 0)
			actual, _ = t11ReadAll(h, t11Caller, key)
			if len(actual) != 0 {
				t.Fatal("SDK clear retained caller entries")
			}
			actual, _ = t11ReadAll(h, t11Provider, key)
			if !reflect.DeepEqual(actual, providerWant) {
				t.Fatal("caller clear changed provider conversation")
			}
			out = t11Root(h, t11Caller, t11Command{Action: "append", Conversation: key, Entries: []string{callerEntry}})
			t11Code(t, out, 0)
			callerWant = []t11Stored{{out.LastSeq, callerEntry}}
			service := conversation.New(h.store)
			t11Summary(h, service, t11Provider, key, len(providerWant), providerWant[len(providerWant)-1].Seq)
			t11Summary(h, service, t11Caller, key, len(callerWant), callerWant[0].Seq)
			for _, name := range []string{"managed", "extra"} {
				t11Code(t, t11Root(h, t11Provider, t11Command{Action: "append", Conversation: name, Entries: []string{`{"saved":true}`}}), 0)
			}
			if err := service.Clear(t.Context(), t11Provider, "managed"); err != nil {
				t.Fatal(err)
			}
			actual, _ = t11ReadAll(h, t11Provider, "managed")
			if len(actual) != 0 {
				t.Fatal("management clear retained selected conversation")
			}
			actual, _ = t11ReadAll(h, t11Provider, key)
			if !reflect.DeepEqual(actual, providerWant) {
				t.Fatal("management clear changed another conversation")
			}
			summaries, err := service.List(t.Context(), t11Provider)
			if err != nil {
				t.Fatal(err)
			}
			if len(summaries) != 2 {
				t.Fatalf("remaining summaries=%+v", summaries)
			}
			// 子测试结束时沿公共清理顺序停止所有进程、Scheduler、Router，再关闭 Store。
		})
		t.Run("reopen_and_purge", func(t *testing.T) {
			h := newPipelineAt(t, dir, tune.Defaults(), stdio)
			t11Components(h, "t11-adapter", false)
			for _, entry := range []struct {
				id   string
				want []t11Stored
			}{{t11Provider, providerWant}, {t11Caller, callerWant}} {
				actual, _ := t11ReadAll(h, entry.id, key)
				if !reflect.DeepEqual(actual, entry.want) {
					t.Fatalf("conversation changed after Core restart: plugin=%s entries=%d want=%d", entry.id, len(actual), len(entry.want))
				}
			}
			service := conversation.New(h.store)
			if err := service.Purge(t.Context(), t11Provider); err != nil {
				t.Fatal(err)
			}
			summaries, err := service.List(t.Context(), t11Provider)
			if err != nil || len(summaries) != 0 {
				t.Fatalf("purged summaries=%+v error=%v", summaries, err)
			}
			for _, name := range []string{key, "extra", "managed"} {
				actual, _ := t11ReadAll(h, t11Provider, name)
				if len(actual) != 0 {
					t.Fatalf("purge retained conversation %s", name)
				}
			}
			actual, _ := t11ReadAll(h, t11Caller, key)
			if !reflect.DeepEqual(actual, callerWant) {
				t.Fatal("provider purge changed caller conversation")
			}
			t11Summary(h, service, t11Caller, key, len(callerWant), callerWant[0].Seq)
		})
	})
}

// t11AssertPrompt 核对确认消息中的工具名称、提示内容和按钮。
func t11AssertPrompt(t *testing.T, prompt pipelineRecord, name, detail string, arguments bool) {
	t.Helper()
	prefix := "Allow " + name + "?\n"
	if !strings.HasPrefix(prompt.Text, prefix) || prompt.Session != "loop:group#topic" || !reflect.DeepEqual(prompt.Labels, []string{"Allow", "Deny"}) {
		t.Fatalf("confirmation=%+v", prompt)
	}
	got := strings.TrimPrefix(prompt.Text, prefix)
	if arguments {
		var actual, expected any
		if err := json.Unmarshal([]byte(got), &actual); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(detail), &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("displayed arguments=%s want=%s", got, detail)
		}
	} else if got != detail {
		t.Fatalf("summary=%q want=%q", got, detail)
	}
}

// t11AssertEdit 核对平台使用原确认消息回执显示允许或拒绝结果。
func t11AssertEdit(h *pipelineHarness, prompt pipelineRecord, name string, allowed bool) {
	h.t.Helper()
	prefix := "Denied: "
	if allowed {
		prefix = "Allowed: "
	}
	var edits []pipelineRecord
	for _, r := range h.snapshot() {
		if r.Stage == "edit" && r.MessageID == prompt.MessageID {
			edits = append(edits, r)
		}
	}
	if len(edits) != 1 || edits[0].Text != prefix+name || len(edits[0].Tokens) != 0 || edits[0].Session != prompt.Session {
		h.t.Fatalf("confirmation edits=%+v", edits)
	}
}

// t11PermissionProcess 以独立工具路由声明权限，并记录真实 Session 收到的可信上下文。
func t11PermissionProcess() error {
	// 1. 使用与 SDK 相同的 TCP/stdio 和认证握手。
	var conn *wire.Conn
	if os.Getenv(wire.EnvTransport) == wire.TransportStdio {
		conn = wire.NewConn(os.Stdin, os.Stdout, os.Stdin)
	} else {
		socket, err := net.Dial("tcp", os.Getenv(wire.EnvCoreAddr))
		if err != nil {
			return err
		}
		conn = wire.NewStreamConn(socket)
	}
	defer conn.Close()
	id := os.Getenv(wire.EnvPluginID)
	secret, err := hex.DecodeString(os.Getenv(wire.EnvSecret))
	if err != nil {
		return err
	}
	digest, err := hex.DecodeString(os.Getenv(wire.EnvBuildDigest))
	if err != nil {
		return err
	}
	send := func(sid []byte, kind pb.FrameKind, value proto.Message) error {
		env, err := wire.ControlEnvelope(sid, 0, id, kind, value)
		if err != nil {
			return err
		}
		return conn.WriteFrame(env)
	}
	if err := send(nil, pb.FrameKind_FRAME_KIND_HELLO, &pb.Hello{PluginId: id, Secret: secret, BuildDigest: digest, SupportedMajor: validate.ProtocolMajor}); err != nil {
		return err
	}
	env, err := conn.ReadFrame()
	if err != nil {
		return err
	}
	if env.Kind != pb.FrameKind_FRAME_KIND_HELLO_ACK {
		return fmt.Errorf("expected HELLO_ACK: %s", env.Kind)
	}
	ack := &pb.HelloAck{}
	if err := proto.Unmarshal(env.Payload, ack); err != nil {
		return err
	}

	// 2. 权限要求是任一满足；平台 owner 通过 Core 展开的 chat_admin 取得准入。
	registration := &pb.Register{CandidateConfigJson: "{}", ConfigSchemaHash: ack.GetBootstrap().GetConfigSchemaHash(), Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}, Routes: []*pb.RouteDescriptor{{
		RouteId: "tool.run", Kind: pb.RouteKind_ROUTE_KIND_TOOL, DefaultEnabled: true, RequiredPermissions: []string{"admin", "chat_admin"},
		InputSchemaId: chainSchema[t11Arguments](), InputSchemaVersion: 1, OutputSchemaId: chainSchema[t11Arguments](), OutputSchemaVersion: 1,
		Spec: &pb.RouteDescriptor_Tool{Tool: &pb.ToolSpec{Name: "run", Access: pb.ToolAccess_TOOL_ACCESS_PUBLIC, Description: t11Description, DefaultPolicy: pb.ToolPolicy_TOOL_POLICY_ALLOW, InputSchemaJson: t11InputSchema}},
	}}}
	if err := send(ack.SessionId, pb.FrameKind_FRAME_KIND_REGISTER, registration); err != nil {
		return err
	}
	env, err = conn.ReadFrame()
	if err != nil {
		return err
	}
	if env.Kind != pb.FrameKind_FRAME_KIND_PREPARED {
		return fmt.Errorf("expected PREPARED: %s", env.Kind)
	}
	env, err = conn.ReadFrame()
	if err != nil {
		return err
	}
	if env.Kind != pb.FrameKind_FRAME_KIND_ACTIVATE {
		return fmt.Errorf("expected ACTIVATE: %s", env.Kind)
	}
	activate := &pb.Activate{}
	if err := proto.Unmarshal(env.Payload, activate); err != nil {
		return err
	}
	if err := send(ack.SessionId, pb.FrameKind_FRAME_KIND_ACTIVATED, &pb.Activated{GenerationId: activate.GenerationId, Ready: true}); err != nil {
		return err
	}

	// 3. 独立读循环维持取消与停止控制，处理函数只审计和回显实际请求。
	stopping := make(chan *pb.Stopping, 1)
	session := wire.New(conn, wire.Options{Local: pb.InitiatorSide_INITIATOR_SIDE_PLUGIN, SessionID: ack.SessionId, SourcePluginID: id,
		Control: func(env *pb.Envelope) error {
			if env.Kind != pb.FrameKind_FRAME_KIND_STOPPING {
				return fmt.Errorf("unexpected control %s", env.Kind)
			}
			stop := &pb.Stopping{}
			if err := proto.Unmarshal(env.Payload, stop); err != nil {
				return err
			}
			stopping <- stop
			return nil
		},
		Handler: func(_ context.Context, in *wire.Inbound) wire.Response {
			invocation := &pb.ToolInvocation{}
			if in.Target != "tool.run" || in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != "alonabot.tool_invocation.v1" || in.Payload.SchemaVersion != 1 {
				return taskProcessError(fmt.Errorf("unexpected tool envelope: target=%s schema=%s", in.Target, in.Payload.SchemaID))
			}
			if err := proto.Unmarshal(in.Payload.Bytes, invocation); err != nil {
				return taskProcessError(err)
			}
			if invocation.GetRouteId() != in.Target || invocation.GetSchemaId() != chainSchema[t11Arguments]() || invocation.GetSchemaVersion() != 1 || invocation.GetCallerPluginId() != t11Caller {
				return taskProcessError(fmt.Errorf("unexpected tool invocation: %v", invocation))
			}
			var args t11Arguments
			if err := json.Unmarshal(invocation.GetArgumentsJson(), &args); err != nil {
				return taskProcessError(err)
			}
			trusted, err := json.Marshal(invocation.GetContext())
			if err != nil {
				return taskProcessError(err)
			}
			if err := pipelineAudit(pipelineRecord{Stage: "tool-context", Text: args.Key, Value: string(trusted), Action: invocation.GetCallerPluginId(), Token: hex.EncodeToString(in.TraceID)}); err != nil {
				return taskProcessError(err)
			}
			actor, target := invocation.Context.GetActor(), invocation.Context.GetDefaultTarget()
			if err := pipelineAudit(pipelineRecord{Stage: "execute", Route: invocation.RouteId, Text: args.Key, User: actor.GetExternalUserId(), Permissions: actor.GetPermissions(), Session: target.GetChatId(), Value: target.GetThreadId(), Instance: target.GetAdapterInstanceId(), Account: target.GetAccountId()}); err != nil {
				return taskProcessError(err)
			}
			return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: chainSchema[t11Arguments](), SchemaVersion: 1, Bytes: invocation.GetArgumentsJson()}}
		},
	})
	session.Start()
	select { // STOPPING 先等已接纳请求结束，断链则保留协议错误。
	case stop := <-stopping:
		ctx, cancel := context.WithDeadline(context.Background(), time.UnixMilli(stop.DeadlineUnixMs))
		defer cancel()
		if err := session.WaitIdle(ctx); err != nil {
			return err
		}
		return session.Close()
	case <-session.Done():
		return session.Err()
	}
}

// t11Components 启动三类夹具组件，fresh 时先登记安装。
func t11Components(h *pipelineHarness, adapterMode string, fresh bool) {
	h.t.Helper()
	for _, entry := range []struct{ id, mode string }{{"platform", adapterMode}, {t11Provider, "t11-provider"}, {t11Caller, "t11-caller"}} {
		if fresh {
			h.install(entry.id, entry.mode)
		}
		h.launch(entry.id, entry.mode, 0)
	}
}

// t11ReadAll 逐页获取工具会话内容并返回页数。
func t11ReadAll(h *pipelineHarness, id, key string) ([]t11Stored, int) {
	h.t.Helper()
	var all []t11Stored
	var from uint64
	pages := 0
	for {
		out := t11Root(h, id, t11Command{Action: "read", Conversation: key, From: from})
		t11Code(h.t, out, 0)
		pages++
		for _, entry := range out.Entries {
			if len(all) > 0 && entry.Seq != all[len(all)-1].Seq+1 {
				h.t.Fatalf("noncontiguous page sequence=%d", entry.Seq)
			}
			all = append(all, entry)
		}
		if !out.More {
			if out.Next != 0 {
				h.t.Fatalf("terminal next sequence=%d", out.Next)
			}
			return all, pages
		}
		if len(out.Entries) == 0 || out.Next != out.Entries[len(out.Entries)-1].Seq+1 || out.Next <= from {
			h.t.Fatalf("invalid next sequence=%d from=%d", out.Next, from)
		}
		from = out.Next
	}
}

// t11Summary 核对管理会话摘要的计数与最后序号。
func t11Summary(h *pipelineHarness, service *conversation.Service, id, key string, count int, last uint64) {
	h.t.Helper()
	summaries, err := service.List(h.t.Context(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	if !slices.ContainsFunc(summaries, func(summary state.ConversationSummary) bool {
		return summary.Key == key && summary.Entries == count && summary.LastSeq == last && !summary.UpdatedAt.IsZero()
	}) {
		h.t.Fatalf("conversation summaries=%+v", summaries)
	}
}

// Registry 为确认流程登记实际实例方法集。
func (*t11Adapter) Registry() *sdkadapter.Registry[*t11Loop] {
	return sdkadapter.NewRegistry[*t11Loop]("loop").
		Actions(sdkadapter.HandleAction(pipelineInject, (*t11Loop).Inject)).
		Permissions(permissionapi.Define("loop.owner").Implies(permissionapi.ChatAdmin).LabelKey("permissions.owner")).
		Support(message.StandardButtons.Key(), sdkadapter.FormatPolicy{}).
		Support(message.StandardQuote.Key(), sdkadapter.FormatPolicy{})
}

// SendText 提供独立文本格式。
func (i *t11Loop) SendText(ctx context.Context, to string, s message.TextSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// t11Resources 返回该进程夹具的显式构建资源。
func t11Resources() componentresources.Resources {
	return componentresources.Resources{ServiceSchemas: map[string][]byte{
		chainSchema[t11Arguments](): []byte(t11InputSchema),
		chainSchema[t11Command]():   []byte(`{"type":"object"}`),
		chainSchema[t11Reply]():     []byte(`{"type":"object"}`),
	}}
}
