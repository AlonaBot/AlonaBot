//go:build unix

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"google.golang.org/protobuf/proto"
)

const (
	chainMode           = "service-chain"
	chainBackgroundMode = "service-chain-background"
	chainDeadline       = pipelineTimeout
	chainProfileID      = "chain-profile"
	chainProfileMode    = "profile"
	chainProfileMarker  = "marker"
)

type chainInput struct {
	Path []string `json:"path,omitempty"`
	Mode string   `json:"mode,omitempty"`
	Key  string   `json:"key,omitempty"`
}

type chainOutput struct {
	Value string `json:"value"`
}

// chainSchema 返回 JSON RPC 使用的 Go 类型全名。
func chainSchema[T any]() string {
	typ := reflect.TypeFor[T]()
	return typ.PkgPath() + "." + typ.Name()
}

// chainService 声明指定测试节点的 RPC，供登记和链式调用共用。
func chainService(id string) rpc.Method[chainInput, chainOutput] {
	return rpc.JSON[chainInput, chainOutput](id + "/run")
}

// serviceChainBackgroundPlugin 增加脱离当前调用的后台请求及停机检查点。
func serviceChainBackgroundPlugin() *sdk.Plugin {
	p := serviceChainPlugin()
	id := os.Getenv(pipelineIDEnv)
	rpc.Register(p, rpc.JSON[chainInput, chainOutput](id+"/background")).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, in chainInput) (chainOutput, error) {
		// 后台根调用脱离本次 Handler，停止时须由 Core 按 Session 取消。
		go func() {
			_, err := chainService("c").Call(context.Background(), chainInput{Mode: "hang", Key: "background-stop"})
			if err := pipelineAudit(pipelineRecord{Stage: "background-result", Code: chainCode(err).String()}); err != nil {
				panic(err)
			}
		}()
		return chainOutput{Value: id}, nil
	})
	p.OnStop(func(ctx context.Context) error {
		if err := pipelineAudit(pipelineRecord{Stage: "on-stop"}); err != nil {
			return err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, os.Getenv(pipelineAuditEnv)+"/release", nil)
		if err != nil {
			return err
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			return fmt.Errorf("on-stop barrier status %d", response.StatusCode)
		}
		return nil
	})
	return p
}

// serviceChainPlugin 登记服务链节点；节点 a 另外从事件和发送 Hook 发起跨组件调用。
func serviceChainPlugin() *sdk.Plugin {
	p := sdk.NewPlugin()
	id := os.Getenv(pipelineIDEnv)
	rpc.Register(p, chainService(id)).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, in chainInput) (chainOutput, error) { return chainHandle(c, id, in) })

	if id == "a" {
		p.On(eventapi.MessageCreated).ID("root").Handle(func(c *sdk.EventContext) error {
			var in chainInput
			if err := json.Unmarshal([]byte(c.Text()), &in); err != nil {
				return err
			}
			if in.Mode == "hook" {
				_, err := c.Send(message.Text("original"))
				return err
			}
			if err := chainAudit("root", c, in); err != nil {
				return err
			}
			target := in.Path[0]
			in.Path = in.Path[1:]
			out, err := chainService(target).Call(c.Context(), in)
			return pipelineAudit(pipelineRecord{Stage: "root-result", Text: in.Key, Value: out.Value, Code: chainCode(err).String()})
		})
		p.BeforeSend().ID("service").Handle(func(c *sdk.BeforeSendContext, _ string, _ message.Chain) (message.Chain, error) {
			_, err := chainService("b").Call(c.Context(), chainInput{Mode: "send", Key: "hook"})
			return nil, pipelineAudit(pipelineRecord{Stage: "hook-result", Code: chainCode(err).String()})
		})
	}
	return p
}

// chainCode 读取公开错误码；普通错误映射为 Internal。
func chainCode(err error) errcode.Code {
	if err == nil {
		return 0
	}
	var public *errcode.Error
	if errors.As(err, &public) {
		return public.Code
	}
	return errcode.Internal
}

// chainAudit 记录当前调用的用户、会话、期限与场景标识。
func chainAudit(stage string, c interface {
	Context() context.Context
	User() string
	Session() string
}, in chainInput) error {
	deadline, _ := c.Context().Deadline()
	return pipelineAudit(pipelineRecord{Stage: stage, Text: in.Key, Route: in.Mode, User: c.User(), Session: c.Session(), Value: strconv.FormatInt(deadline.UnixMilli(), 10)})
}

// chainHandle 记录可信调用上下文，并转发下一跳或执行终点探针。
func chainHandle(c *sdk.RPCContext, id string, in chainInput) (chainOutput, error) {
	// 1. 记录当前节点已进入 Handler，再继续向子调用传递上下文。
	if err := chainAudit("service", c, in); err != nil {
		return chainOutput{}, err
	}

	if len(in.Path) > 0 {
		next := in.Path[0]
		in.Path = in.Path[1:]
		out, err := chainService(next).Call(c.Context(), in)
		if err != nil {
			return chainOutput{}, err
		}
		return chainOutput{Value: id + ">" + out.Value}, nil
	}

	// 2. 终点按用例阻塞、读配置或触发指定的失败路径。
	switch in.Mode {
	case "hang":
		<-c.Context().Done()
		if err := chainAudit("cancelled", c, in); err != nil {
			return chainOutput{}, err
		}
		return chainOutput{}, errcode.Cancelled.New("service cancelled")
	case "crash":
		os.Exit(23)
	case "send":
		_, err := c.Send(message.Text("forbidden"))
		return chainOutput{}, err
	case "barrier", chainProfileMode:
		request, err := http.NewRequestWithContext(c.Context(), http.MethodGet, os.Getenv(pipelineAuditEnv)+"/release", nil)
		if err != nil {
			return chainOutput{}, err
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return chainOutput{}, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			return chainOutput{}, fmt.Errorf("barrier status %d", response.StatusCode)
		}

		if in.Mode == chainProfileMode {
			return chainOutput{Value: c.Config().String(chainProfileMarker)}, nil
		}
	case "error":
		return chainOutput{}, errors.New("/private/plugin.go:42 stack: synthetic diagnostic")
	}
	return chainOutput{Value: id}, nil
}

type chainHop struct {
	Plugin   string
	Request  *pb.ServiceInvocation
	Trace    []byte
	Deadline time.Time
}

type chainObserver struct {
	router.Plugin
	mu   sync.Mutex
	hops []chainHop
}

// Call 记录每一跳后仍调用原生产 Session。
func (p *chainObserver) Call(ctx context.Context, req wire.Request) (wire.Response, error) {
	if req.Payload.SchemaID == validate.SchemaID(&pb.ServiceInvocation{}) {
		in := &pb.ServiceInvocation{}
		if err := proto.Unmarshal(req.Payload.Bytes, in); err != nil {
			return wire.Response{}, err
		}
		p.mu.Lock()
		p.hops = append(p.hops, chainHop{Plugin: p.PluginID(), Request: in, Trace: bytes.Clone(req.TraceID), Deadline: req.Deadline})
		p.mu.Unlock()
	}
	return p.Plugin.Call(ctx, req)
}

// snapshot 在锁内复制服务调用观测记录。
func (p *chainObserver) snapshot() []chainHop {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.hops)
}

// newServiceChain 启动三段测试服务，并接入各自 Session 的调用观测。
func newServiceChain(t *testing.T, stdio bool) (*pipelineHarness, map[string]*chainObserver) {
	t.Helper()
	h := newPipeline(t, stdio)
	observers := make(map[string]*chainObserver)
	for _, id := range []string{"a", "b", "c"} {
		h.install(id, chainMode)
		c := h.launch(id, chainMode, 0)
		observer := &chainObserver{Plugin: router.FromInstance(c.instance)}
		h.assembly.router.Attach(observer, c.caller)
		observers[id] = observer
	}
	t.Logf("command: %s %q; transport=%s", os.Args[0], os.Args[1:], chainTransport(stdio))
	return h, observers
}

// chainTransport 返回夹具使用的传输名称。
func chainTransport(stdio bool) string {
	if stdio {
		return "stdio"
	}
	return "tcp"
}

// chainRequest 编码调用参数并附加服务链使用的 trace 和期限。
func chainRequest(t *testing.T, target string, in chainInput) *wire.Inbound {
	t.Helper()
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return &wire.Inbound{Target: target, TraceID: bytes.Repeat([]byte{7}, 16), Deadline: time.Now().Add(chainDeadline), Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: chainSchema[chainInput](), SchemaVersion: 1, Bytes: data}}
}

// chainCall 从根调用入口提交编码后的服务请求。
func chainCall(h *pipelineHarness, ctx context.Context, target string, in chainInput) wire.Response {
	req := chainRequest(h.t, target, in)
	return h.assembly.mux.For(router.Caller{})(ctx, req)
}

// chainAssertCode 核对服务响应携带的错误码。
func chainAssertCode(t *testing.T, response wire.Response, want pb.ErrorCode) {
	t.Helper()
	if response.Err.GetCode() != want {
		t.Fatalf("response code=%s want=%s payload=%s error=%v", response.Err.GetCode(), want, response.Payload.Bytes, response.Err)
	}
}

// chainAssertValue 解码成功响应并核对结果值。
func chainAssertValue(t *testing.T, response wire.Response, want string) {
	t.Helper()
	chainAssertCode(t, response, 0)
	var out chainOutput
	if err := json.Unmarshal(response.Payload.Bytes, &out); err != nil {
		t.Fatal(err)
	}
	if out.Value != want {
		t.Fatalf("value=%s want=%s", out.Value, want)
	}
}

// chainCount 统计匹配阶段、组件和场景标识的审计记录。
func chainCount(h *pipelineHarness, stage, plugin, key string) int {
	n := 0
	for _, r := range h.snapshot() {
		if r.Stage == stage && r.Plugin == plugin && (key == "" || r.Text == key) {
			n++
		}
	}
	return n
}

// chainAwait 等待匹配的审计记录达到指定数量。
func chainAwait(h *pipelineHarness, stage, plugin, key string, n int) {
	h.t.Helper()
	h.await(func(records []pipelineRecord) bool {
		count := 0
		for _, r := range records {
			if r.Stage == stage && r.Plugin == plugin && (key == "" || r.Text == key) {
				count++
			}
		}
		return count >= n
	})
}

// chainEventually 在测试期限内等待条件成立。
func chainEventually(t *testing.T, predicate func() bool) {
	t.Helper()
	timer := time.NewTimer(pipelineTimeout)
	defer timer.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for !predicate() {
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatal("condition timed out")
		}
	}
}

// chainReceive 从服务调用结果通道取值，等待超时时终止测试。
func chainReceive(t *testing.T, results <-chan wire.Response) wire.Response {
	t.Helper()
	timer := time.NewTimer(pipelineTimeout)
	defer timer.Stop()
	select {
	case response := <-results:
		return response
	case <-timer.C:
		t.Fatal("service call did not finish")
		return wire.Response{}
	}
}

// TestServiceChain 覆盖 RPC 和 Hook 在真实进程与双传输下的调用链。
func TestServiceChain(t *testing.T) {
	for _, stdio := range []bool{false, true} {
		t.Run(chainTransport(stdio), func(t *testing.T) {
			t.Run("nested-context-and-hook", func(t *testing.T) {
				h, observers := newServiceChain(t, stdio)
				h.install("platform", "adapter")
				h.launch("platform", "adapter", 0)
				data, _ := json.Marshal(chainInput{Path: []string{"b", "c"}, Key: "trusted"})
				if failure := h.deliver(pipelineInput{Text: string(data), User: "alice", Permissions: []string{"loop.owner"}}); failure != nil {
					t.Fatal(failure)
				}
				chainAwait(h, "root-result", "a", "trusted", 1)
				h.idle()
				var root pipelineRecord
				for _, r := range h.snapshot() {
					if r.Stage == "root" {
						root = r
					}
					if r.Stage == "root-result" && r.Value != "b>c" {
						t.Fatal(r)
					}
				}
				var trace []byte
				var target *pb.Target
				for _, id := range []string{"b", "c"} {
					hops := observers[id].snapshot()
					if len(hops) != 1 {
						t.Fatalf("%s hops=%d", id, len(hops))
					}
					hop := hops[0]
					if hop.Request.Context.GetActor().GetExternalUserId() != "alice" || !slices.Contains(hop.Request.Context.Actor.Permissions, "chat_admin") || hop.Request.Context.GetDefaultTarget().GetThreadId() != "topic" {
						t.Fatalf("untrusted context: %v", hop.Request.Context)
					}
					if trace == nil {
						trace = hop.Trace
					} else if !bytes.Equal(trace, hop.Trace) {
						t.Fatal("trace changed across hops")
					}
					if len(trace) != 16 {
						t.Fatalf("trace length %d", len(trace))
					}
					if target == nil {
						target = hop.Request.Context.DefaultTarget
					} else if !proto.Equal(target, hop.Request.Context.DefaultTarget) {
						t.Fatal("target changed across hops")
					}
					wantChain := []string{"a"}
					if id == "c" {
						wantChain = append(wantChain, "b")
					}
					if !slices.Equal(hop.Request.Context.PluginChain, wantChain) {
						t.Fatalf("plugin chain=%v want=%v", hop.Request.Context.PluginChain, wantChain)
					}
					if strconv.FormatInt(hop.Deadline.UnixMilli(), 10) != root.Value {
						t.Fatalf("deadline %s root=%s", hop.Deadline, root.Value)
					}
					chainAwait(h, "service", id, "trusted", 1)
					for _, r := range h.snapshot() {
						if r.Stage == "service" && r.Plugin == id && (r.User != root.User || r.Session != root.Session || r.Value != root.Value) {
							t.Fatalf("hop binding changed: root=%+v hop=%+v", root, r)
						}
					}
				}
				data, _ = json.Marshal(chainInput{Mode: "hook"})
				if failure := h.deliver(pipelineInput{Text: string(data), User: "alice"}); failure != nil {
					t.Fatal(failure)
				}
				chainAwait(h, "hook-result", "a", "", 1)
				h.idle()
				for _, r := range h.snapshot() {
					if r.Stage == "hook-result" && r.Code != errcode.FailedPrecondition.String() {
						t.Fatal(r)
					}
				}
				if chainCount(h, "send", "platform", "") != 1 {
					t.Fatalf("original Send count: %+v", h.snapshot())
				}
				for _, r := range h.snapshot() {
					if r.Stage == "send" && r.Text != "original" {
						t.Fatal(r)
					}
				}
			})
			t.Run("background-root-stopping", func(t *testing.T) {
				h := newPipeline(t, stdio)
				h.install("c", chainMode)
				h.launch("c", chainMode, 0)
				h.install("b", chainBackgroundMode)
				b := h.launch("b", chainBackgroundMode, 0)
				initial := h.assembly.global.Used()
				chainAssertValue(t, chainCall(h, t.Context(), "b/background", chainInput{}), "b")
				chainAwait(h, "service", "c", "background-stop", 1)
				stopped := make(chan error, 1)
				go func() { stopped <- h.assembly.runtime.Stop(b.id, pb.StopReason_STOP_REASON_DISABLE) }()
				chainAwait(h, "on-stop", "b", "", 1)
				chainAwait(h, "cancelled", "c", "background-stop", 1)
				chainAwait(h, "background-result", "b", "", 1)
				chainEventually(t, func() bool { return h.assembly.global.Used() == initial })
				if b.instance.State() != host.StateStopping {
					t.Fatalf("background cancellation state=%s", b.instance.State())
				}
				select {
				case <-b.instance.Session.Done():
					t.Fatal("background root waited for session close")
				default:
				} // OnStop 保持连接开放，确认取消发生在 STOPPING。
				for _, record := range h.snapshot() {
					if record.Stage == "background-result" && record.Code != errcode.Cancelled.String() && record.Code != errcode.Unavailable.String() {
						t.Fatalf("background result=%+v", record)
					}
				}
				if chainCount(h, "service", "c", "background-stop") != 1 || h.assembly.metrics.Snapshot()["c"]["service"]["cancelled"] != 1 {
					t.Fatal("background root repeated or cancellation count missing")
				}
				t.Logf("caller=b pid=%d state=%s transport=%s; background target=c cancelled; budget=%d", b.process.Pid(), b.instance.State(), chainTransport(stdio), h.assembly.global.Used())
				h.release <- struct{}{}
				if err := <-stopped; err != nil {
					t.Fatal(err)
				}
				delete(h.components, "b")
			})
			t.Run("profile-snapshot", func(t *testing.T) {
				h, observers := newServiceChain(t, stdio)
				setOverride := func(value string) {
					t.Helper()
					request := &pb.ProfileSetOverridesRequest{
						ProfileOverridesJson: fmt.Sprintf(`{%q:{%q:%q}}`, chainProfileID, chainProfileMarker, value),
					}
					payload, err := proto.Marshal(request)
					if err != nil {
						t.Fatal(err)
					}
					response, err := observers["c"].Call(t.Context(), wire.Request{
						Target: wire.ServiceProfileSetOverrides,
						Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF,
							SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: payload},
					})
					if err != nil {
						t.Fatal(err)
					}
					chainAssertCode(t, response, 0)
				}
				begin := func(key string) <-chan wire.Response {
					request := chainRequest(t, "a/run", chainInput{Path: []string{"b", "c"}, Mode: chainProfileMode, Key: key})
					request.ParentAttach = &router.Invocation{Depth: 1, ProfileID: chainProfileID}
					done := make(chan wire.Response, 1)
					go func() { done <- h.assembly.mux.For(router.Caller{})(t.Context(), request) }()
					chainAwait(h, "service", "c", key, 1)
					return done
				}

				// 1. 等到嵌套 Handler 建立配置快照，再向同一个 Session 刷新覆盖。
				const before, after = "before", "after"
				setOverride(before)
				current := begin(before)
				setOverride(after)

				// 2. 当前调用仍读旧值，下一次走同一条链读到刷新后的值。
				h.release <- struct{}{}
				chainAssertValue(t, chainReceive(t, current), "a>b>"+before)
				next := begin(after)
				h.release <- struct{}{}
				chainAssertValue(t, chainReceive(t, next), "a>b>"+after)
			})
			t.Run("concurrent-context", func(t *testing.T) {
				h, observers := newServiceChain(t, stdio)
				var wg sync.WaitGroup
				results := make(chan wire.Response, 2)
				for _, key := range []string{"one", "two"} {
					wg.Go(func() {
						request := chainRequest(t, "a/run", chainInput{Path: []string{"b", "c"}, Mode: "barrier", Key: key})
						request.ParentAttach = &router.Invocation{Depth: 1, Event: &pb.Event{Actor: &pb.Actor{ExternalUserId: key}}, DefaultTarget: &pb.Target{AdapterId: "loop", ChatId: key}, Scopes: []string{key}, TraceID: bytes.Repeat([]byte{key[0]}, 16)}
						results <- h.assembly.mux.For(router.Caller{})(t.Context(), request)
					})
				}
				for _, key := range []string{"one", "two"} {
					chainAwait(h, "service", "c", key, 1)
				}
				// 两条链同时停在 c，放行后分别取得自己的结果。
				h.release <- struct{}{}
				h.release <- struct{}{}
				wg.Wait()
				close(results)
				for response := range results {
					chainAssertValue(t, response, "a>b>c")
				}
				for _, key := range []string{"one", "two"} {
					for _, id := range []string{"a", "b", "c"} {
						if chainCount(h, "service", id, key) != 1 {
							t.Fatalf("duplicate/missing %s %s", id, key)
						}
					}
				}
				for _, observer := range observers {
					for _, hop := range observer.snapshot() {
						var input chainInput
						if err := json.Unmarshal(hop.Request.Payload, &input); err != nil {
							t.Fatal(err)
						}
						if input.Key != "one" && input.Key != "two" {
							continue
						}
						trusted := hop.Request.Context
						if trusted.Actor.GetExternalUserId() != input.Key || trusted.DefaultTarget.GetChatId() != input.Key || !slices.Equal(trusted.Scopes, []string{input.Key}) || !bytes.Equal(hop.Trace, bytes.Repeat([]byte{input.Key[0]}, 16)) {
							t.Fatalf("concurrent chain context changed: %+v", hop)
						}
					}
				}
				if len(observers["c"].snapshot()) != 2 {
					t.Fatal("concurrent calls executed target more than once")
				}
			})
			t.Run("cancellation-exit-replacement", func(t *testing.T) {
				h, _ := newServiceChain(t, stdio)
				for _, leaf := range []string{"b", "c"} {
					ctx, cancel := context.WithCancel(t.Context())
					done := make(chan wire.Response, 1)
					path := []string{"b"}
					if leaf == "c" {
						path = append(path, "c")
					}
					go func() { done <- chainCall(h, ctx, "a/run", chainInput{Path: path, Mode: "hang", Key: leaf}) }()
					chainAwait(h, "service", leaf, leaf, 1)
					cancel()
					response := chainReceive(t, done)
					if code := response.Err.GetCode(); code != pb.ErrorCode_ERROR_CODE_CANCELLED && code != pb.ErrorCode_ERROR_CODE_UNAVAILABLE {
						t.Fatal(response.Err)
					}
					chainAwait(h, "cancelled", leaf, leaf, 1)
				}
				done := make(chan wire.Response, 1)
				go func() {
					done <- chainCall(h, t.Context(), "a/run", chainInput{Path: []string{"b", "c"}, Mode: "hang", Key: "exit"})
				}()
				chainAwait(h, "service", "c", "exit", 1)
				old := h.components["b"]
				if err := old.process.KillTree(); err != nil {
					t.Fatal(err)
				}
				<-old.instance.Session.Done()
				if err := h.assembly.runtime.Stop(old.id, pb.StopReason_STOP_REASON_DISABLE); err != nil {
					t.Fatal(err)
				}
				delete(h.components, "b")
				response := chainReceive(t, done)
				if code := response.Err.GetCode(); code != pb.ErrorCode_ERROR_CODE_CANCELLED && code != pb.ErrorCode_ERROR_CODE_UNAVAILABLE {
					t.Fatal(response.Err)
				}
				chainAwait(h, "cancelled", "c", "exit", 1)
				h.launch("b", chainMode, 0)
				chainAssertValue(t, chainCall(h, t.Context(), "a/run", chainInput{Path: []string{"b", "c"}, Key: "new"}), "a>b>c")
				if chainCount(h, "service", "b", "exit") != 1 || chainCount(h, "service", "b", "new") != 1 {
					t.Fatal("replacement replayed old request")
				}
				if h.assembly.metrics.Snapshot()["b"]["service"]["cancelled"] == 0 {
					t.Fatal("missing cancellation count")
				}
			})

			t.Run("deadline-draining-and-target-exit", func(t *testing.T) {
				h, observers := newServiceChain(t, stdio)
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				done := make(chan wire.Response, 1)
				go func() {
					done <- chainCall(h, ctx, "a/run", chainInput{Path: []string{"b", "c"}, Mode: "hang", Key: "deadline"})
				}()
				chainAwait(h, "service", "c", "deadline", 1)
				deadline, _ := ctx.Deadline()
				for _, id := range []string{"a", "b", "c"} {
					hops := observers[id].snapshot()
					if len(hops) != 1 || hops[0].Deadline.UnixMilli() != deadline.UnixMilli() {
						t.Fatalf("deadline changed at %s: %+v", id, hops)
					}
				}
				chainAssertCode(t, chainReceive(t, done), pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED)
				chainAwait(h, "cancelled", "c", "deadline", 1)
				go func() {
					done <- chainCall(h, t.Context(), "a/run", chainInput{Path: []string{"b", "c"}, Mode: "barrier", Key: "drain"})
				}()
				chainAwait(h, "service", "c", "drain", 1)
				stopped := make(chan error, 1)
				b := h.components["b"]
				go func() { stopped <- h.assembly.runtime.Stop(b.id, pb.StopReason_STOP_REASON_DISABLE) }()
				chainEventually(t, func() bool { return b.instance.State() == host.StateDraining })
				chainAssertCode(t, chainCall(h, t.Context(), "b/run", chainInput{Key: "frozen"}), pb.ErrorCode_ERROR_CODE_UNAVAILABLE)
				if chainCount(h, "service", "b", "frozen") != 0 || h.assembly.metrics.Snapshot()["b"]["service"]["offline"] != 1 {
					t.Fatal("draining admitted a new call")
				}
				h.release <- struct{}{}
				chainAssertValue(t, chainReceive(t, done), "a>b>c")
				if err := <-stopped; err != nil {
					t.Fatal(err)
				}
				delete(h.components, "b")
				h.launch("b", chainMode, 0)
				chainAssertCode(t, chainCall(h, t.Context(), "a/run", chainInput{Path: []string{"b", "c"}, Mode: "crash", Key: "crash-c"}), pb.ErrorCode_ERROR_CODE_UNAVAILABLE)
				c := h.components["c"]
				<-c.instance.Session.Done()
				if err := h.assembly.runtime.Stop(c.id, pb.StopReason_STOP_REASON_DISABLE); err != nil {
					t.Fatal(err)
				}
				delete(h.components, "c")
				h.launch("c", chainMode, 0)
				chainAssertValue(t, chainCall(h, t.Context(), "a/run", chainInput{Path: []string{"b", "c"}, Key: "after-c"}), "a>b>c")
				if chainCount(h, "service", "c", "crash-c") != 1 {
					t.Fatal("crashed request replayed")
				}
			})
		})
	}
}

// serviceChainResources 返回该进程夹具的显式构建资源。
func serviceChainResources() componentresources.Resources {
	return componentresources.Resources{
		ConfigSchema: []byte(`{"marker":{"type":"string","profile":true,"default":"base"}}`),
		ServiceSchemas: map[string][]byte{
			chainSchema[chainInput]():  []byte(`{"type":"object","properties":{"path":{"type":"array","items":{"type":"string"}},"mode":{"type":"string"},"key":{"type":"string"}}}`),
			chainSchema[chainOutput](): []byte(`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`),
		},
	}
}
