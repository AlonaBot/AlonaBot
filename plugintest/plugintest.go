// Package plugintest 在 go test 中装配真实 Core、被测插件和 loopback 测试 Adapter。
//
// [New] 创建测试套件的建造者。Start 启动套件并使用独立临时数据目录。
// [Harness.Message]、[Harness.Event] 与 [Harness.Click] 注入事件，
// [Harness.Trigger] 与 [Harness.TriggerTask] 经 Scheduler 立即触发任务。
// [Result] 按 trace 汇总 Core 完成或等待通知前的发送与 Handler 结果，后台记录由 [Harness.TakeBackgroundSends] 读取。
// [Connect] 经管理认证连接已有 Core，复用同一消息与结果类型。
package plugintest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	"github.com/AlonaBot/AlonaBot/internal/cli/development"
	"github.com/AlonaBot/AlonaBot/internal/core/app"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	sdkdebug "github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

// AdapterID 指定缺省测试 Adapter 的平台名称。
const AdapterID = "plugintest"

// InstanceID 指定测试实例。
const InstanceID = "test"

// AccountID 指定测试实例的机器人账号。
const AccountID = "bot"

const (
	// adapterComponentID 标识由测试环境管理的内置适配器组件。
	adapterComponentID = "plugintest_adapter"
	// coreConfigFile 指定测试 Core 状态目录下的全局配置文件名。
	coreConfigFile = "core_config.json"
	// pluginConfigFile 指定测试应用读取的插件配置文件名。
	pluginConfigFile = "config.json"
	// loopbackListen 让系统为测试 Core 分配回环端口。
	loopbackListen = "127.0.0.1:0"
)

// Chat 保存测试会话的身份与类别。
type Chat struct {
	instanceID string
	id         string
	chatType   message.ChatType
}

// Private 创建 chat_id 为 private:<userID> 的私聊。
func Private(userID string) Chat { return Chat{id: userID, chatType: message.ChatPrivate} }

// Group 创建 chat_id 为 group:<chatID> 的群聊。
func Group(chatID string) Chat { return Chat{id: chatID, chatType: message.ChatGroup} }

// User 提供会话中的用户与平台权限。
type User struct {
	ID, Name    string
	Permissions []permissionapi.Permission
}

// Sent 记录测试 Adapter 接受的一次发送或编辑。
type Sent struct {
	eventID                                   string
	AdapterID, InstanceID, AccountID, TraceID string
	Err                                       *errcode.Error
	Media                                     []Media
	Op                                        string // "send" 或 "edit"。
	To                                        string
	Chain                                     message.Chain
	Edited                                    string
	Result                                    *message.SendResult
}

// Text 按顺序拼接消息链的文本片段。
func (s Sent) Text() string { return s.Chain.Text() }

// Outcome 保存实际调用的 Handler 结果，包括 Handler 返回的安全错误。
type Outcome struct {
	TraceID           string
	PluginID, RouteID string
	Err               *errcode.Error // nil 表示成功。
	Waiting           bool
}

const (
	// PhaseAdmission 标识 Handler 调用前的权限、生命周期和路由准入检查。
	PhaseAdmission = sdkdebug.PhaseAdmission
	// PhaseArguments 标识 Handler 调用前的命令参数解析。
	PhaseArguments = sdkdebug.PhaseArguments
)

// Diagnostic 保留 Handler 调用前的阶段、路由、trace 与安全错误。
type Diagnostic = sdkdebug.Diagnostic

// Result 汇总一次注入的发送、实际 Handler 结果与调用前诊断。
// Diagnostics 保存解析与准入错误，独立于 RequireReply 检查的 Handler 结果和回复。
type Result struct {
	TraceIDs    []string
	Calls       []Call
	Sends       []Sent
	Outcomes    []Outcome
	Diagnostics []Diagnostic
	Waiting     bool
}

// RequireReply 要求全部 Handler 成功，且恰好发送一条文本为 want 的消息。
func (r Result) RequireReply(t testing.TB, want string) {
	t.Helper()
	for _, outcome := range r.Outcomes {
		if outcome.Err != nil {
			t.Fatalf("handler %s/%s: %v", outcome.PluginID, outcome.RouteID, outcome.Err)
		}
	}
	if len(r.Sends) != 1 || r.Sends[0].Text() != want {
		t.Fatalf("sends = %+v, want one reply %q", r.Sends, want)
	}
}

// Harness 持有一次测试的 Core 与 Adapter；Submit 支持并行事件，结果按 trace 归属。
type Harness struct {
	close       func() error
	debugClient *sdkdebug.Client
	traceOwners map[string]string
	instances   map[string]InstanceConfig
	cores       map[string]adapter.Core
	fixtures    map[string]map[string]Media
	calls       []Call
	changed     chan struct{}
	t           testing.TB
	ctx         context.Context
	busy        atomic.Bool // 串行显式按钮点击与任务触发。
	sequence    uint64      // 注入入口以原子操作分配来源 ID。
	mu          sync.Mutex  // 保护 Adapter 发布、发送记录与通知接收者。
	sends       []Sent
	messageID   uint64
	pending     map[string]chan dispatchResult
	bridge      *inproc.Harness
	plugins     map[*sdk.Plugin]string // 启动前登记，运行期间只读。
}

// Start 在 t.TempDir 装配真实 Core，测试清理时停止全部组件。
// 优先使用套件指定的资源和编译资源。仅未绑定的入口按工程清单扫描资源。
func (o builder) Start() *Harness {
	t := o.t
	t.Helper()
	o.platforms = make(map[string]*testPlatform)
	for _, register := range o.registrations {
		register(&o)
	}
	o.addLLM()

	// 1. 由启动入口解析身份和编译资源，只有扫描所得的绑定才使用工程目录。
	dir := t.TempDir()
	projects := make(map[string]projectBinding)
	ids := make(map[*sdk.Plugin]string)
	listen := loopbackListen
	rootOptions := app.Options{Embedded: true, DataDir: dir, Listen: &listen}
	packageDirs := make(map[string]string)
	for _, p := range o.plugins {
		component := development.PluginComponent(p)
		var project projectBinding
		if binding, found := o.bindings[p]; found {
			project.binding = &binding
		} else if p != nil {
			entry := inproc.PluginEntry(p)
			var cached bool
			project, cached = projects[entry]
			if !cached {
				project = testProject(t, entry)
				projects[entry] = project
			}
		}
		if project.binding != nil {
			component = component.WithResources(*project.binding)
		}
		resolved, err := component.Resolve()
		if err != nil {
			t.Fatalf("resolve plugin resources: %v", err)
		}
		id := resolved.Manifest.ID
		ids[p] = id
		if project.directory != "" {
			packageDirs[id] = project.directory
		}
		rootOptions.Components = append(rootOptions.Components, func() (launch.Development, error) { return resolved, nil })
		rootOptions.Owners = append(rootOptions.Owners, p)
	}
	pluginID := func(p *sdk.Plugin) string {
		id, found := ids[p]
		if !found {
			t.Fatal("plugin has not been added to the test harness")
		}
		return id
	}
	for p, config := range o.configs {
		path := filepath.Join(dir, "plugins", pluginID(p))
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, pluginConfigFile), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	allowed := make(map[string][]string)
	for p, instances := range o.allowed {
		allowed[pluginID(p)] = slices.Clone(instances)
	}

	// 2. 按 Adapter 汇总测试实例并写入 Core 配置。
	instanceMap, descriptors := o.writeCoreConfig(t, dir)

	// 3. 将实例许可和分发通知随启动参数交给本次 Core。
	ctx, cancel := context.WithCancel(context.Background())
	h := &Harness{traceOwners: map[string]string{}, instances: instanceMap, cores: map[string]adapter.Core{}, fixtures: map[string]map[string]Media{}, changed: make(chan struct{}), t: t, ctx: ctx, pending: make(map[string]chan dispatchResult), plugins: make(map[*sdk.Plugin]string)}
	for _, p := range o.plugins {
		h.plugins[p] = pluginID(p)
	}
	h.bridge = &inproc.Harness{AdapterFixtures: make(map[string]*inproc.AdapterFixture), PackageDirs: packageDirs, AllowedInstances: allowed, Dispatched: h.dispatched, Scheduled: func(runID, traceID string, explicit bool) {
		if explicit {
			h.mu.Lock()
			h.traceOwners[traceID] = scheduledSourcePrefix + runID
			h.mu.Unlock()
		}
	}}
	if o.clock != nil {
		h.bridge.Now = o.clock.Now
		h.bridge.AfterFunc = func(d time.Duration, f func()) inproc.Timer { return o.clock.AfterFunc(d, f) }
		h.bridge.NewTimer = func(d time.Duration) inproc.Timer { return o.clock.NewTimer(d) }
	}
	for id, descriptor := range descriptors {
		test := &testAdapter{h: h, descriptor: descriptor, actions: o.platform(id).actions, messages: o.platform(id).messages}
		rootOptions.Components = append(rootOptions.Components, development.AdapterComponent(test).WithResources(test.resources()).Resolve)
		fixture := &inproc.AdapterFixture{Capabilities: make(map[string][]inproc.AdapterCapability), Declarations: descriptor}
		for instanceID, config := range instanceMap {
			if config.AdapterID == id {
				fixture.Capabilities[instanceID] = fixtureCapabilities(config)
			}
		}
		h.bridge.AdapterFixtures[adapterComponentID+"_"+id] = fixture
	}
	rootOptions.Harness = h.bridge

	core, err := app.Start(ctx, rootOptions)
	if err != nil {
		cancel()
		t.Fatalf("start plugin test harness: %v", err)
	}
	h.debugClient = &sdkdebug.Client{URL: h.bridge.DebugURL, Host: h.bridge.DebugHost, Token: h.bridge.DebugToken}

	// 4. 显式关闭和测试清理共用同一次停机结果。
	h.close = sync.OnceValue(func() error { cancel(); return core.Wait() })
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Errorf("stop plugin test harness: %v", err)
		}
	})
	return h
}

// writeCoreConfig 汇总测试实例及其声明，写入 Core 配置并返回按实例 ID 与 Adapter ID 索引的两张表。
func (o *builder) writeCoreConfig(t testing.TB, dir string) (map[string]InstanceConfig, map[string]adapter.Descriptor) {
	t.Helper()

	// 1. 从测试夹具生成管理员列表、实例表和平台声明。它们需描述同一批实例。
	admins := slices.Clone(o.platformAdmins)
	for _, userID := range o.admins {
		admins = append(admins, o.adapterID+":"+userID)
	}

	instances := o.instances
	if len(instances) == 0 {
		instances = []InstanceConfig{{AdapterID: o.adapterID, InstanceID: InstanceID, AccountID: AccountID, Capabilities: o.capabilities, Behavior: o.behavior}}
	}
	groups := map[string]any{}
	descriptors := map[string]adapter.Descriptor{}
	instanceMap := map[string]InstanceConfig{}
	for _, config := range instances {
		if config.AdapterID == "" || config.InstanceID == "" || config.AccountID == "" {
			t.Fatal("instance requires adapter, instance and account IDs")
		}
		if _, exists := instanceMap[config.InstanceID]; exists {
			t.Fatalf("duplicate test instance %q", config.InstanceID)
		}
		o.configureFixture(&config)
		descriptors[config.AdapterID] = mergeFixture(t, descriptors[config.AdapterID], config.Descriptor)
		instanceMap[config.InstanceID] = config
		group, ok := groups[config.AdapterID].(map[string]any)
		if !ok {
			group = map[string]any{"package": adapterComponentID + "_" + config.AdapterID, "instances": map[string]any{}, "default_instance": o.defaults[config.AdapterID]}
			groups[config.AdapterID] = group
		}
		group["instances"].(map[string]any)[config.InstanceID] = map[string]any{}
	}

	// 2. 在启动 Core 前写入配置，并把同批实例和声明交给进程内桥接。
	configuration, err := json.Marshal(map[string]any{"admins": admins, "adapters": groups})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, coreConfigFile), configuration, 0o600); err != nil {
		t.Fatal(err)
	}
	return instanceMap, descriptors
}

// dispatched 为待完成事件关联 trace，并把非开始通知交给对应等待者。
func (h *Harness) dispatched(d inproc.Dispatch) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending[d.SourceEventID] != nil {
		for _, trace := range d.TraceIDs {
			h.traceOwners[trace] = d.SourceEventID
		}
	}
	if d.Started {
		return
	}
	if receiver := h.pending[d.SourceEventID]; receiver != nil {
		receiver <- dispatchResult{dispatch: d}
	}
}

// Message 经测试实例注入一条消息，并等待 Core 的分发或等待通知。
func (h *Harness) Message(chat Chat, from User, content message.Content) Result {
	h.t.Helper()

	result, err := h.Submit(chat, from, content).Wait(h.ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	return result
}

// Text 注入一个纯文本消息。
func (h *Harness) Text(chat Chat, from User, text string) Result {
	h.t.Helper()
	return h.Message(chat, from, message.Text(text))
}

// Event 经测试实例注入扩展事件。definition 决定 payload 的类型，Core 按 Adapter Schema 检查编码后的载荷。
// 标准消息和按钮点击分别使用 [Harness.Message] 与 [Harness.Click]。
func (h *Harness) Event[T any](chat Chat, from User, definition eventapi.Definition[T], payload T) Result {
	h.t.Helper()

	config := h.selectInstance(chat)
	event, err := definition.New(message.Event{AdapterID: config.AdapterID, AdapterInstanceID: config.InstanceID, AccountID: config.AccountID,
		Session: message.SID(config.InstanceID, chat.chatType, chat.id, ""), ChatType: chat.chatType}, payload)
	if err != nil {
		h.t.Fatal(err)
	}

	return h.deliverEvent(from, event)
}

// deliverEvent 提交指定事件并等待分发通知，Harness 关闭或投递失败时终止测试。
func (h *Harness) deliverEvent(from User, ev *message.Event) Result {
	result, err := h.submitEvent(from, ev).Wait(h.ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	return result
}

// submitEvent 为事件写入来源、时间、发送者和相应载荷 ID，并返回等待结果的 Pending。
// ev 须非 nil，且属于 Harness 中的实例。拒绝或投递失败会终止测试。
func (h *Harness) submitEvent(from User, ev *message.Event) *Pending {
	h.t.Helper()

	// 1. 为测试事件和相关载荷补入统一来源身份，供分发通知关联。
	id := strconv.FormatUint(atomic.AddUint64(&h.sequence, 1), 10)
	if created, ok := ev.Payload.(*message.CreatedPayload); ok {
		created.PlatformMessageID = id
	}
	if clicked, ok := ev.Payload.(*message.ButtonClickedPayload); ok {
		clicked.CallbackID = id
	}
	var permissions []string
	for _, p := range from.Permissions {
		if p.Name() == "" {
			h.t.Fatal("expected a single named user permission")
		}
		permissions = append(permissions, p.Name())
	}
	ev.Source, ev.OccurredAt, ev.SourceEventID = message.SourceAdapter, time.Now(), id
	ev.Actor = &message.Actor{ExternalUserID: from.ID, AdapterInstanceID: ev.AdapterInstanceID, DisplayName: from.Name, Permissions: permissions}

	// 2. 先登记等待通道再提交，避免快速分发时丢失通知。
	receiver := make(chan dispatchResult, 1)
	h.mu.Lock()
	h.pending[id] = receiver
	core := h.cores[ev.AdapterInstanceID]
	h.mu.Unlock()
	accepted, err := core.Emit(h.ctx, ev)
	if err != nil || !accepted {
		h.t.Fatalf("deliver event: accepted=%v error=%v", accepted, err)
	}

	// 3. 将分发结果或 Harness 关闭写入 Pending，随后撤掉登记。
	pending := &Pending{done: make(chan struct{})}
	go func() {
		defer close(pending.done)
		select {
		case notification := <-receiver:
			pending.result = h.result(notification)
		case <-h.ctx.Done():
			pending.err = h.ctx.Err()
		}
		h.mu.Lock()
		delete(h.pending, id)
		h.mu.Unlock()
	}()
	return pending
}

// result 组装通知对应的结果，消费该归属的发送和 trace 关联，并保留平台调用历史。
func (h *Harness) result(notification dispatchResult) Result {
	d := notification.dispatch
	result := Result{Waiting: d.Waiting}
	h.mu.Lock()
	result.TraceIDs = slices.Clone(d.TraceIDs)
	eventID := d.SourceEventID
	if d.RunID != "" {
		eventID = scheduledSourcePrefix + d.RunID
		for trace, owner := range h.traceOwners {
			if owner == eventID {
				result.TraceIDs = append(result.TraceIDs, trace)
			}
		}
	}
	remaining := h.sends[:0]
	for _, sent := range h.sends {
		if sent.eventID == eventID {
			result.Sends = append(result.Sends, sent)
		} else {
			remaining = append(remaining, sent)
		}
	}
	h.sends = remaining

	for _, call := range h.calls {
		if call.eventID == eventID {
			result.Calls = append(result.Calls, call)
		}
	}
	for _, trace := range result.TraceIDs {
		owner := h.traceOwners[trace]
		if owner == eventID {
			delete(h.traceOwners, trace)
		}
	}
	h.mu.Unlock()
	for _, o := range d.Outcomes {
		outcome := Outcome{TraceID: o.TraceID, PluginID: o.PluginID, RouteID: o.RouteID, Waiting: o.Waiting}
		if d.RunID != "" && len(result.TraceIDs) == 1 {
			outcome.TraceID = result.TraceIDs[0]
		}
		if o.ErrorCode != 0 {
			outcome.Err = errcode.Code(o.ErrorCode).New(o.SafeMessage)
		}
		result.Outcomes = append(result.Outcomes, outcome)
	}
	for _, diagnostic := range d.Diagnostics {
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Phase: debugapi.Phase(diagnostic.Phase), TraceID: diagnostic.TraceID, PluginID: diagnostic.PluginID, RouteID: diagnostic.RouteID, Err: errcode.Code(diagnostic.ErrorCode).New(diagnostic.SafeMessage)})
	}
	return result
}

// dispatchResult 保存事件结束或首次等待时的分发快照。
type dispatchResult struct {
	dispatch inproc.Dispatch
}

// projectBinding 只缓存同包实例共用的资源，空值交给 SDK 逐实例解析。
type projectBinding struct {
	directory string
	binding   *componentresources.Binding
}

// testProject 仅在入口既没有编译声明也没有生成绑定时查询 Go 工程。
func testProject(t testing.TB, entry string) projectBinding {
	t.Helper()

	// 1. 同包插件可分别提供 Metadata。保留 SDK 的优先级，已有生成绑定只查找一次。
	if componentresources.HasEmbeddedPlugin(entry) {
		return projectBinding{}
	}
	if binding, found := componentresources.Lookup(entry); found {
		return projectBinding{binding: &binding}
	}

	// 2. 仅有清单的工程使用扫描结果，随包文件直接从工程目录读取。
	directory := locateProject(t, entry)
	_, err := os.Stat(filepath.Join(directory, componentresources.ManifestFile))
	if errors.Is(err, os.ErrNotExist) {
		return projectBinding{}
	}
	if err != nil {
		t.Fatalf("locate project manifest for %q: %v", entry, err)
	}
	binding := scanResources(t, entry)
	return projectBinding{directory: directory, binding: &binding}
}

// locateProject 查找测试组件所属的 Go 包目录。
func locateProject(t testing.TB, pkgPath string) string {
	t.Helper()
	var stderr bytes.Buffer
	options := scanOptions("", pkgPath)
	args := []string{"list", "-f", "{{.Dir}}"}
	if len(options.Tags) != 0 {
		args = append(args, "-tags", strings.Join(options.Tags, ","))
	}
	args = append(args, pkgPath)
	command := options.Toolchain.Command(context.Background(), options.Dir, &stderr, args...)
	project, err := command.Output()
	if err != nil {
		t.Fatalf("locate plugin project %q: %v: %s", pkgPath, err, stderr.String())
	}
	return strings.TrimSpace(string(project))
}

// scanResources 扫描 Harness 中一个组件入口的构建资源。
func scanResources(t testing.TB, pkgPath string) componentresources.Binding {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	options := scanOptions(dir, pkgPath)
	result, err := generate.Scan(context.Background(), options)
	if err != nil {
		t.Fatalf("scan entry package %q: %v", pkgPath, err)
	}
	if len(result.Diagnostics) != 0 {
		var diagnostics []string
		for _, d := range result.Diagnostics {
			diagnostics = append(diagnostics, fmt.Sprintf("%s: %s", d.Pos, d.Message))
		}
		t.Fatalf("scan entry package %q:\n%s", pkgPath, strings.Join(diagnostics, "\n"))
	}
	if result.Binding == nil {
		t.Fatalf("entry package %q has no component constructor", pkgPath)
	}
	// go test 中 main 包的类型使用实际导入路径，SDK 据此匹配生成的 main Schema 键。
	return componentresources.Binding{Entry: pkgPath, Resources: result.Binding.Resources}
}

// scanOptions 从测试二进制的构建信息继承平台与构建标签。
func scanOptions(dir, pkgPath string) generate.Options {
	options := generate.Options{Dir: dir, Package: pkgPath}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "GOOS":
				options.GOOS = setting.Value
			case "GOARCH":
				options.GOARCH = setting.Value
			case "-tags":
				options.Tags = strings.FieldsFunc(setting.Value, func(c rune) bool { return c == ',' || c == ' ' })
			}
		}
	}
	return options
}

// selectInstance 选择会话指定的测试实例，未指定时使用默认 ID；未知 ID 终止测试。
func (h *Harness) selectInstance(chat Chat) InstanceConfig {
	id := chat.instanceID
	if id == "" {
		id = InstanceID
	}
	config, ok := h.instances[id]
	if !ok {
		h.t.Fatalf("unknown inbound instance %q; select one with Chat.OnInstance", id)
	}
	return config
}

// DebugClient 返回已认证的本地管理客户端，供同一 Core 的 Connect 联调。
func (h *Harness) DebugClient() *sdkdebug.Client { return h.debugClient }

// Close 停止本地测试 Core 并等待组件退出，可与测试清理重复调用。
func (h *Harness) Close() error { return h.close() }
