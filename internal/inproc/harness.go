package inproc

import (
	"context"
	"sync"
	"time"
)

// Outcome 保留一次 Handler 调用的插件、路由与安全错误。
type Outcome struct {
	TraceID           string
	PluginID, RouteID string
	ErrorCode         int32 // 0 表示 Handler 成功。
	SafeMessage       string
	Waiting           bool
}

// Diagnostic 保留 Handler 调用前的阶段、路由、trace 与安全错误。
type Diagnostic struct {
	Phase, TraceID, PluginID, RouteID string
	ErrorCode                         int32
	SafeMessage                       string
}

// Dispatch 汇总一个来源事件的分发结果。
type Dispatch struct {
	Started                   bool
	TraceIDs                  []string
	InstanceID, SourceEventID string
	RunID                     string // 显式调度触发的运行 ID；事件注入时为空。
	Waiting                   bool   // 某个 Handler 已进入多轮等待。
	Outcomes                  []Outcome
	Diagnostics               []Diagnostic
}

// AdapterCapability 保存套件一个账号的配置能力，不依赖协议类型。
type AdapterCapability struct {
	Name      string
	Version   uint32
	Supported bool
	TextLimit uint64
	TextUnit  int32
}

// AdapterFixture 保存测试 Adapter 的账号能力和静态格式、扩展声明。
type AdapterFixture struct {
	Capabilities map[string][]AdapterCapability
	Declarations any // plugintest 的 adapter.Descriptor，由 SDK 冻结测试格式和扩展。
}

// Harness 连接同一数据目录的 Core 与测试套件；字段在组件启动前装配，运行期间只读。
type Harness struct {
	DebugURL, DebugHost, DebugToken string // Core 激活完成前发布实际管理监听地址和 Host。
	Scheduled                       func(runID, traceID string, explicit bool)
	Now                             func() time.Time
	AfterFunc                       func(time.Duration, func()) Timer
	NewTimer                        func(time.Duration) Timer
	AdapterFixtures                 map[string]*AdapterFixture // 仅按同进程测试组件 ID 注入。
	AllowedInstances                map[string][]string        // 未列出的插件保持全部实例许可；空列表收紧为全部拒绝。
	PackageDirs                     map[string]string          // 被测插件 ID → 工程目录，仅测试套件填充。
	Dispatched                      func(Dispatch)             // 整条链及自动回复结束，或 Handler 进入等待后调用。
	Trigger                         func(ctx context.Context, pluginID, jobID string, completed func(Dispatch)) error
	TriggerTask                     func(ctx context.Context, pluginID, taskName, key string, completed func(Dispatch)) error
}

var harnesses sync.Map // 以绝对数据目录隔离并行运行的 Core。

// RegisterHarness 登记绝对数据目录对应的套件；同目录重复登记时 panic。
// 返回的注销函数可重复调用，注销后该目录可再次登记。
func RegisterHarness(dataDir string, h *Harness) (unregister func()) {
	if _, loaded := harnesses.LoadOrStore(dataDir, h); loaded {
		panic("harness already registered for data directory: " + dataDir)
	}
	// 旧注销函数只执行一次，避免误删同目录随后登记的套件。
	return sync.OnceFunc(func() { harnesses.Delete(dataDir) })
}

// HarnessFor 读取绝对数据目录对应的套件；未登记时返回 nil。
func HarnessFor(dataDir string) *Harness {
	h, ok := harnesses.Load(dataDir)
	if !ok {
		return nil
	}
	return h.(*Harness)
}

// Timer 将套件时钟的停止与通知传给 Core，不依赖 Core 的实现类型。
type Timer interface {
	Stop() bool
	C() <-chan time.Time
}
