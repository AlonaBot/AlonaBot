package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk"
	sdkdebug "github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	optionsapi "github.com/AlonaBot/AlonaBot/sdk/options"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"github.com/google/jsonschema-go/jsonschema"
)

// hop 沿 Path 逐个调用服务节点，由最后一个节点执行 Mode。
type hop struct {
	Path []string `json:"path"`
	Mode string   `json:"mode"`
}

// hopResult 由终点向起点累积每个节点看到的可信上下文。
type hopResult struct {
	Seen  []string `json:"seen"`
	Value string   `json:"value"`
}

// chainProbe 让测试控制终点节点的进入、放行和结束；通道留有缓冲，调用提前结束时由结果断言报告。
type chainProbe struct {
	entered, release, cancel, ended chan struct{}
}

// newChainProbe 创建未阻塞调用的探针。
func newChainProbe() *chainProbe {
	return &chainProbe{entered: make(chan struct{}, 4), release: make(chan struct{}, 4), cancel: make(chan struct{}, 4), ended: make(chan struct{}, 4)}
}

// node 登记一个服务节点；中间节点继续调用，终点执行探针动作。
func (p *chainProbe) node(id string) development.Component {
	plugin := sdk.NewPlugin()
	plugin.RPC(rpc.JSON[hop, hopResult](id + "/run")).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, in hop) (hopResult, error) {
		out, err := p.next(c, c, in)
		deadline, _ := c.Deadline()
		out.Seen = append(out.Seen, fmt.Sprintf("%s from %s for %s in %s until %d", id, c.Caller(), c.User(), c.Session(), deadline.UnixMilli()))
		return out, err
	})
	plugin.Command("chain").Args("mode", "route").Handle(func(c *sdk.CommandContext, mode, route string) (message.Content, error) {
		path := strings.Split(route, ">")
		ctx, stop := context.WithCancel(c)
		defer stop()
		if mode == "expire" {
			var expire context.CancelFunc
			ctx, expire = context.WithTimeout(ctx, time.Second) // 留足到达终点的时间。
			defer expire()
		}
		go func() {
			select {
			case <-p.cancel:
				stop()
			case <-ctx.Done():
			}
		}()
		out, err := rpc.JSON[hop, hopResult](path[0]+"/run").Call(ctx, hop{Path: path[1:], Mode: mode})
		if err != nil {
			return message.Text(errcode.Of(err).String()), nil
		}
		deadline, _ := c.Deadline()
		return message.Text(strings.Join(append(out.Seen, strconv.FormatInt(deadline.UnixMilli(), 10), out.Value), "\n")), nil
	})
	resources := componentresources.Resources{ConfigSchema: []byte(`{"marker":{"type":"string","profile":true,"default":"base"}}`), ServiceSchemas: map[string][]byte{
		schemaID[hop]():       []byte(`{"type":"object","properties":{"path":{"type":["array","null"],"items":{"type":"string"}},"mode":{"type":"string"}}}`),
		schemaID[hopResult](): []byte(`{"type":"object","properties":{"seen":{"type":["array","null"],"items":{"type":"string"}},"value":{"type":"string"}}}`),
	}}
	return native(id, plugin, resources)
}

// next 调用下一个节点，或在终点执行请求的动作。
func (p *chainProbe) next(ctx context.Context, c *sdk.RPCContext, in hop) (hopResult, error) {
	if len(in.Path) > 0 {
		return rpc.JSON[hop, hopResult](in.Path[0]+"/run").Call(ctx, hop{Path: in.Path[1:], Mode: in.Mode})
	}
	if in.Mode == "send" {
		_, err := c.Send(message.Text("from the last service"))
		return hopResult{Value: "sent"}, err
	}
	p.entered <- struct{}{}
	select {
	case <-p.release:
		return hopResult{Value: c.Config().String("marker")}, nil
	case <-c.Done():
		p.ended <- struct{}{}
		return hopResult{}, c.Err()
	}
}

// TestServiceChain 验证多级服务调用保持可信上下文，并逐级传递取消、期限、排空和配置快照。
func TestServiceChain(t *testing.T) {
	probe := newChainProbe()
	b := boot(t, setup{args: []string{"STOP_DRAIN=5s"}, components: []development.Component{probe.node("last"), probe.node("middle"), probe.node("first")}})
	begin := func(user string) <-chan sdkdebug.EventResult {
		t.Helper()
		running := b.submit(incoming(user, "/chain hold middle>last"))
		receive(t, "last service", probe.entered)
		return running
	}

	// 1. 每一级看到直接调用方和同一用户、会话、期限，终点发送归入原事件的 trace。
	result := b.say("alice", "/chain send middle>last")
	if len(result.Replies) != 2 || result.Replies[0].Chain.Text() != "from the last service" || result.Replies[0].TraceID != result.Replies[1].TraceID {
		t.Fatalf("nested replies = %+v", result.Replies)
	}
	seen := strings.Split(result.Replies[1].Chain.Text(), "\n")
	until := seen[len(seen)-2] // 起点命令自己的期限。
	want := []string{"last from middle for loop:alice in " + loopSession + " until " + until, "middle from first for loop:alice in " + loopSession + " until " + until, until, "sent"}
	if !slices.Equal(seen, want) {
		t.Fatalf("service contexts = %q, want %q", seen, want)
	}
	alice, bob := begin("alice"), begin("bob")
	for range 2 {
		probe.release <- struct{}{}
	}
	for user, running := range map[string]<-chan sdkdebug.EventResult{"alice": alice, "bob": bob} {
		text := strings.Join(replies(receive(t, user+" chain", running)), "\n")
		if strings.Count(text, "for loop:"+user+" in ") != 2 || strings.Count(text, "for loop:") != 2 {
			t.Fatalf("%s saw %q", user, text)
		}
	}

	// 2. 起点取消或到期后，终点 Handler 也结束。
	done := begin("alice")
	probe.cancel <- struct{}{}
	if got := replies(receive(t, "cancelled chain", done)); !slices.Equal(got, []string{"ERROR_CODE_CANCELLED"}) {
		t.Fatalf("cancelled chain = %q", got)
	}
	receive(t, "cancelled service", probe.ended)
	b.expect("alice", "/chain expire middle>last", "ERROR_CODE_DEADLINE_EXCEEDED")
	receive(t, "expired service", probe.ended)
	receive(t, "expired service entry", probe.entered)

	// 3. 配置在进入 Handler 时固定，修改只影响后续调用。
	profile := createProfile(b, "marker")
	assignSession(b, loopSession, profile)
	override := func(value string) {
		t.Helper()
		b.admin(http.MethodPatch, "/api/v2/profiles/"+profile+"/plugins/last", map[string]any{"overrides": map[string]any{"marker": value}}, http.StatusOK)
	}
	marker := func(done <-chan sdkdebug.EventResult) string {
		t.Helper()
		probe.release <- struct{}{}
		lines := strings.Split(strings.Join(replies(receive(t, "released chain", done)), "\n"), "\n")
		return lines[len(lines)-1]
	}
	override("before")
	done = begin("alice")
	override("after")
	if got := marker(done); got != "before" {
		t.Fatalf("running call read %q", got)
	}
	if got := marker(begin("alice")); got != "after" {
		t.Fatalf("next call read %q", got)
	}

	// 4. 停止中的服务拒绝新调用，已接纳的调用继续完成。
	done = begin("alice")
	restarted := make(chan error, 1)
	go func() { restarted <- b.RestartDevelopment(t.Context(), "middle", nil) }()
	eventually(t, "draining service", func() bool {
		return slices.Equal(replies(b.say("bob", "/chain send middle")), []string{"ERROR_CODE_UNAVAILABLE"})
	})
	if got := marker(done); got != "after" {
		t.Fatalf("drained call = %q", got)
	}
	if err := receive(t, "service restart", restarted); err != nil {
		t.Fatal(err)
	}
	if got := marker(begin("alice")); got != "after" {
		t.Fatalf("restarted chain = %q", got)
	}
}

const remoteID = "remote"

// remotePlugin 是独立进程中的服务；relay 转调 caller 并等待，crash 让进程在处理期间退出。
func remotePlugin() *sdk.Plugin {
	p := sdk.NewPlugin()
	var calls atomic.Int32
	p.RPC(rpc.JSON[note, note](remoteID + "/run")).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, in note) (note, error) {
		call := calls.Add(1)
		switch in.Value {
		case "relay":
			return rpc.JSON[note, note]("caller/hold").Call(c, in)
		case "crash":
			os.Exit(23)
		}
		slog.Info("Remote service prepared a reply")
		log.Print("Remote service handled the request")
		slog.With("service", remoteID+"/run").WithGroup("reply").Info("Remote service counted the call", "count", call)
		return note{Value: fmt.Sprintf("%s for %s call %d", in.Value, c.User(), call)}, nil
	})
	return p
}

// TestServiceProcess 验证两种传输下的独立进程服务：进程崩溃取消它发起的下游调用，请求在替换进程中不重放。
func TestServiceProcess(t *testing.T) {
	for _, stdio := range []bool{false, true} {
		t.Run(fmt.Sprintf("stdio=%v", stdio), func(t *testing.T) {
			entered, ended := make(chan struct{}, 1), make(chan struct{}, 1)
			caller := sdk.NewPlugin()
			caller.RPC(rpc.JSON[note, note]("caller/hold")).Access(rpc.AccessPublic).Reentrant().Handle(func(c *sdk.RPCContext, _ note) (note, error) {
				entered <- struct{}{}
				<-c.Done()
				ended <- struct{}{}
				return note{}, c.Err()
			})
			caller.Command("remote").Args("value").Handle(func(c *sdk.CommandContext, value string) (message.Content, error) {
				out, err := rpc.JSON[note, note](remoteID+"/run").Call(c, note{Value: value})
				if err != nil {
					return message.Text(errcode.Of(err).String()), nil
				}
				return message.Text(out.Value), nil
			})
			b := boot(t, setup{stdio: stdio, components: []development.Component{native("caller", caller, noteResources())}})
			b.install(remoteID, nativePackage(t, remoteID, "1.0.0"))
			result := b.say("alice", "/remote one")
			if got := replies(result); !slices.Equal(got, []string{"one for loop:alice call 1"}) || len(result.TraceIDs) != 1 {
				t.Fatalf("remote reply = %q, traces = %v", got, result.TraceIDs)
			}
			assertRemoteLogs(b, result.TraceIDs[0])
			running := b.submit(incoming("alice", "/remote relay"))
			receive(t, "downstream service", entered)
			b.expect("bob", "/remote crash", "ERROR_CODE_UNAVAILABLE")
			receive(t, "downstream cancellation", ended)
			if got := replies(receive(t, "relayed command", running)); !slices.Equal(got, []string{"ERROR_CODE_UNAVAILABLE"}) {
				t.Fatalf("relayed command replies = %q", got)
			}
			b.packageAction("restart", remoteID, nil)
			b.expect("alice", "/remote two", "two for loop:alice call 1")
		})
	}
}

// assertRemoteLogs 从真实 Core 的追踪索引读取独立进程产出的三类日志。
func assertRemoteLogs(b *bot, traceID string) {
	b.t.Helper()
	eventually(b.t, "remote service logs indexed under its call", func() bool {
		// 日志索引落后于请求时返回 503，等它追上再读。
		response, raw := b.request(http.MethodGet, "/api/v2/traces/"+traceID+"/logs", nil)
		if response.StatusCode == http.StatusServiceUnavailable {
			return false
		}
		var page struct {
			Logs []struct {
				Message  string         `json:"message"`
				Source   string         `json:"source"`
				SpanID   string         `json:"span_id"`
				RecordID string         `json:"record_id"`
				Attrs    map[string]any `json:"attrs"`
			} `json:"logs"`
		}
		if err := json.Unmarshal(raw, &page); err != nil || response.StatusCode != http.StatusOK {
			b.t.Fatalf("read remote service logs: status %d, err=%v: %s", response.StatusCode, err, raw)
		}
		want := map[string]bool{
			"Remote service prepared a reply":    true,
			"Remote service handled the request": true,
			"Remote service counted the call":    true,
		}
		var span string
		for _, record := range page.Logs {
			if !want[record.Message] {
				continue
			}
			if record.Source != remoteID || record.SpanID == "" || record.RecordID == "" || (span != "" && span != record.SpanID) {
				b.t.Fatalf("remote log is attributed to the wrong service call: %+v", record)
			}
			if record.Message == "Remote service counted the call" {
				reply, _ := record.Attrs["reply"].(map[string]any)
				if reply["count"] != float64(1) || record.Attrs["service"] != remoteID+"/run" {
					b.t.Fatalf("grouped remote log lost its attributes: %+v", record)
				}
			}
			span = record.SpanID
			delete(want, record.Message)
		}
		return len(want) == 0
	})
}

// serviceSchemas 汇总模型服务、配置选项和流式增量的 Schema；安装包夹具在子进程中同样使用。
func serviceSchemas() map[string][]byte {
	schemas := make(map[string][]byte)
	for id, create := range map[string]func(*jsonschema.ForOptions) (*jsonschema.Schema, error){
		schemaID[llm.Request](): jsonschema.For[llm.Request], schemaID[llm.Response](): jsonschema.For[llm.Response], schemaID[llm.Delta](): jsonschema.For[llm.Delta],
		schemaID[optionsapi.Query](): jsonschema.For[optionsapi.Query], schemaID[optionsapi.Page](): jsonschema.For[optionsapi.Page],
	} {
		schema, err := create(nil)
		if err != nil {
			panic(err)
		}
		if schemas[id], err = json.Marshal(schema); err != nil {
			panic(err)
		}
	}
	return schemas
}

// question 构造只含一条用户消息的模型请求。
func question(text string) llm.Request {
	return llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: text}}}
}

const (
	originalAgentID    = "original_agent"
	replacementAgentID = "replacement_agent"
)

// agentPlugin 回显可信调用方，并提供只开放给 Core 的模型选项。
func agentPlugin(id string) *sdk.Plugin {
	p := sdk.NewPlugin()
	p.RPC(llm.GenerateService).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, request llm.Request) (llm.Response, error) {
		msg := request.Messages[0]
		for _, part := range msg.Media {
			r, err := media.Open(c, message.MediaSource{MediaRef: part.Token})
			if err != nil {
				return llm.Response{}, err
			}
			data, err := io.ReadAll(r)
			if err = errors.Join(err, r.Close()); err != nil {
				return llm.Response{}, err
			}
			msg.Text += ":" + part.Modality() + ":" + string(data)
		}
		return llm.Response{Text: id + " answers " + c.Caller() + ": " + msg.Text}, nil
	})
	p.ConfigOptions("models", func(context.Context, optionsapi.Query) (optionsapi.Page, error) {
		return optionsapi.Page{Options: []optionsapi.Option{{Value: id, Label: id}}}, nil
	})
	return p
}

// TestAgentServiceRouting 验证 @agent 别名始终指向当前安装的 Agent，私有选项只开放给 Core。
func TestAgentServiceRouting(t *testing.T) {
	caller := sdk.NewPlugin()
	caller.Command("generate").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		response, err := llm.Generate(c, question("hello"))
		return message.Text(response.Text), err
	})
	caller.Command("options").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		_, err := rpc.JSON[optionsapi.Query, optionsapi.Page]("@agent/models").Call(c, optionsapi.Query{Limit: 10})
		return message.Text(errcode.Of(err).String()), nil
	})
	caller.Command("attachment").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		ref, err := media.Upload(c, strings.NewReader("report"), "text/plain")
		if err != nil {
			return nil, err
		}
		req := question("read")
		req.Messages[0].Media = []llm.MediaPart{{Token: ref.Token, MIME: ref.MIME, Size: ref.Size}}
		response, err := llm.Generate(c, req)
		if req.Messages[0].Media[0].Token != ref.Token {
			return nil, errors.New("generation replaced the caller token")
		}
		return message.Text(response.Text), err
	})
	b := boot(t, setup{components: []development.Component{native("caller", caller, componentresources.Resources{
		ServiceSchemas: serviceSchemas(), ConfigSchema: []byte(`{"model":{"type":"string","options_from":{"source":"@agent/models"}}}`),
	})}})
	for _, id := range []string{originalAgentID, replacementAgentID} {
		b.admin(http.MethodPost, "/api/v2/packages/install", map[string]any{"Archive": nativePackage(t, id, "1.0.0", "role: agent"), "Confirm": true, "Replace": id == replacementAgentID}, http.StatusOK)
		b.packageAction("enable", id, nil)
		b.expect("alice", "/generate", id+" answers caller: hello")
		b.expect("alice", "/attachment", id+" answers caller: read:file:report")
		b.expect("alice", "/options", "ERROR_CODE_PERMISSION_DENIED")
		page := read[struct {
			Options []struct {
				Value string `json:"value"`
			} `json:"options"`
		}](b, "/api/v2/plugins/caller/config/options?path=model")
		if len(page.Options) != 1 || page.Options[0].Value != id {
			t.Fatalf("model options = %+v, want %s", page, id)
		}
	}
}

// TestServiceExtensions 验证服务发现、按 Agent 角色授权、回调重入与流式结算。
func TestServiceExtensions(t *testing.T) {
	cancelled := make(chan error, 1)
	schemas := serviceSchemas()
	plugin, agent := sdk.NewPlugin(), sdk.NewPlugin()
	echo := rpc.JSON[llm.Request, llm.Response]("extension/echo")
	stream := rpc.StreamJSON[llm.Request, llm.Delta, llm.Response]("extension/stream")
	relay := rpc.JSON[llm.Request, llm.Response]("@agent/relay")

	// 1. 插件回调 Agent，Agent 再次进入同一插件；两侧都标记重入。
	plugin.RPC(rpc.JSON[llm.Request, llm.Response]("/echo")).Access(rpc.AccessAllowlist, "@agent").Reentrant().Optional().Priority(5).
		Handle(func(c *sdk.RPCContext, request llm.Request) (llm.Response, error) {
			if c.Reentrant() {
				return llm.Response{Text: "reentered by " + c.Caller()}, nil
			}
			return relay.Call(c, request)
		})
	agent.RPC(rpc.JSON[llm.Request, llm.Response]("/relay")).Access(rpc.AccessPublic).Reentrant().
		Handle(func(c *sdk.RPCContext, request llm.Request) (llm.Response, error) {
			if !c.Reentrant() {
				return llm.Response{}, errors.New("agent callback did not report reentry")
			}
			return echo.Call(c, request)
		})

	// 2. 流式服务可返回完整结果、带业务错误的结果，或在接收方拒收后取消。
	parts := []string{"one", "two", "three"}
	plugin.RPCStream(rpc.StreamJSON[llm.Request, llm.Delta, llm.Response]("/stream")).Access(rpc.AccessAllowlist, "@agent").
		Handle(func(c *sdk.RPCContext, request llm.Request, emit func(llm.Delta) error) (llm.Response, error) {
			for index, text := range parts {
				if err := emit(llm.Delta{RequestID: "extensions", Sequence: uint64(index), Text: text}); err != nil {
					<-c.Done() // 等待 Core 撤销提供方调用，避免先返回终态掩盖缺失的取消。
					cancelled <- c.Err()
					return llm.Response{}, err
				}
			}
			final := llm.Response{Text: strings.Join(parts, "")}
			if request.Model == "partial" {
				return final, errcode.FailedPrecondition.New("partial result")
			}
			return final, nil
		})

	agent.Command("discover").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		descriptors, err := rpc.Discover(c, rpc.Filter{InputSchemaID: llm.SchemaIn, InputSchemaVersion: 1, OutputSchemaID: llm.SchemaOut, OutputSchemaVersion: 1})
		if err != nil {
			return nil, err
		}
		index := slices.IndexFunc(descriptors, func(d rpc.Descriptor) bool { return d.Target == "extension/echo" })
		if index < 0 {
			return nil, errors.New("echo was not discovered")
		}
		d := descriptors[index]
		return message.Text(fmt.Sprintf("%s %s priority=%d reentrant=%v optional=%v", d.PluginID, d.RouteID, d.Priority, d.Reentrant, d.Optional)), nil
	})
	agent.Command("reenter").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		response, err := echo.Call(c, question("start"))
		return message.Text(response.Text), err
	})
	refused := errors.New("consumer refused the second delta")
	agent.Command("stream").Args("mode").Handle(func(c *sdk.CommandContext, mode string) (message.Content, error) {
		var received []string
		request := question("start")
		request.Model = mode
		final, err := stream.Call(c, request, func(delta llm.Delta) error {
			received = append(received, delta.Text)
			if mode == "refuse" && delta.Sequence == 1 {
				return refused
			}
			return nil
		})
		if mode == "refuse" && !errors.Is(err, refused) {
			return nil, fmt.Errorf("local error was replaced: %w", err)
		}
		code := "ok"
		if err != nil {
			code = errcode.Of(err).String()
		}
		return message.Text(strings.Join(received, ",") + " final=" + final.Text + " " + code), nil
	})
	b := boot(t, setup{components: []development.Component{
		native("extension", plugin, componentresources.Resources{ServiceSchemas: schemas}),
		native("brain", agent, componentresources.Resources{Manifest: projectManifest("brain", "1.0.0", "role: agent"), ServiceSchemas: schemas}),
	}})
	b.expect("alice", "/discover", "extension svc.echo priority=5 reentrant=true optional=true")
	b.expect("alice", "/reenter", "reentered by brain")
	b.expect("alice", "/stream full", "one,two,three final=onetwothree ok")
	b.expect("alice", "/stream partial", "one,two,three final=onetwothree ERROR_CODE_FAILED_PRECONDITION")
	b.expect("alice", "/stream refuse", "one,two final= ERROR_CODE_CANCELLED")
	if err := receive(t, "provider cancellation", cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("provider context = %v", err)
	}
}
