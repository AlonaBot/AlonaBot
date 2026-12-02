// Package hook 注册 Agent 八阶段的类型化服务；调度、注入和改写由 Agent 实现。
package hook

import (
	"encoding/json"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/agent"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
)

// Meta 关联运行与请求；独立生成的 RunID 为空，Iteration 在 Run 中从 1 开始。
type Meta struct {
	RunID      string `json:"run_id"`
	RequestID  string `json:"request_id"`
	Iteration  int    `json:"iteration"`
	GoalID     string `json:"goal_id"`
	Session    string `json:"session,omitempty"`     // 会话 SID；仅对话轮次与定时任务有值。
	HistoryKey string `json:"history_key,omitempty"` // Agent 历史键；仅对话轮次有值。
	Persona    string `json:"persona,omitempty"`     // 本轮使用的人格名；内置缺省提示时为空。
}

// Scope 限定注入的生命周期。
type Scope string

const (
	// Request 注入仅持续到对应模型请求结束。
	Request Scope = "request"
	// Run 注入持续到本次 Run 结束。
	Run Scope = "run"
)

// Operation 指定注入更新或显式删除。
type Operation string

const (
	// Upsert 设置或更新文本。
	Upsert Operation = "upsert"
	// Delete 删除指定键。
	Delete Operation = "delete"
)

// InjectionChange 的所有者由 Agent 根据可信服务身份设置。
type InjectionChange struct {
	Op    Operation `json:"op"`
	Key   string    `json:"key"`
	Scope Scope     `json:"scope"`
	Text  string    `json:"text"`
}

// Injection 保存当前有效的注入及其可信所有者。
type Injection struct {
	PluginID string `json:"plugin_id"`
	RouteID  string `json:"route_id"`
	Key      string `json:"key"`
	Scope    Scope  `json:"scope"`
	Text     string `json:"text"`
}

// Role 指定钩子消息的角色。
type Role string

const (
	// RoleUser 携带用户输入。
	RoleUser Role = Role(llm.RoleUser)
	// RoleAssistant 携带模型回复或工具调用。
	RoleAssistant Role = Role(llm.RoleAssistant)
	// RoleTool 携带工具结果。
	RoleTool Role = "tool"
)

// Message 表达普通消息、assistant 工具调用或对应的工具结果；Replay 由 Provider 原样保存且只读。
type Message struct {
	Role       Role              `json:"role"`
	Text       string            `json:"text"`
	ToolCalls  []agent.ToolCall  `json:"tool_calls,omitempty"`
	ToolResult *agent.ToolResult `json:"tool_result,omitempty"`
	Replay     json.RawMessage   `json:"replay,omitempty"`
}

// Tool 描述当前可用工具及其 JSON 对象参数 Schema。
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// SystemPrompt 分区保存系统提示词；插件注入单独保存在 RequestInput.Injections。
type SystemPrompt struct {
	Persona  string `json:"persona"`            // 当前人格的原始提示词。
	Skills   string `json:"skills,omitempty"`   // 技能列表说明。
	Memory   string `json:"memory,omitempty"`   // 内置记忆快照。
	Profile  string `json:"profile,omitempty"`  // 用户档案。
	DateTime string `json:"datetime,omitempty"` // 时间与地区；Agent 未开启 datetime_prompt 时为空。
}

// RequestView 分开保存系统提示词区块、消息与本次模型实际可见的工具。
type RequestView struct {
	System          SystemPrompt `json:"system"`
	Messages        []Message    `json:"messages"`
	Model           string       `json:"model"`
	MaxOutputTokens int          `json:"max_output_tokens"`
	Tools           []Tool       `json:"tools"`
}

// TurnInput 保留与历史保存一致的用户输入文本。
type TurnInput struct {
	Text    string `json:"text"`
	Speaker string `json:"speaker,omitempty"` // 发言人用户字符串。
	Message string `json:"message,omitempty"` // 触发消息句柄；按钮等无消息时为空。
}

// Delivery 保留本段实际投递的文本、回执与未完整投递的原因。
type Delivery struct {
	Text     string         `json:"text"`
	Messages []string       `json:"messages,omitempty"` // 平台已接受消息的句柄，按发送顺序。
	Failure  *agent.Failure `json:"failure,omitempty"`  // 本段未完整投递时非 nil。
}

// RunInput 提供初始运行输入与有效注入。
type RunInput struct {
	Meta       Meta             `json:"meta"`
	Request    agent.RunRequest `json:"request"`
	Injections []Injection      `json:"injections"`
	Inputs     []TurnInput      `json:"inputs,omitempty"` // 按到达顺序；没有用户输入的 Run 为空。
}

// RunPatch 的 nil 指针保持原值，非 nil 指针允许改为空值。
type RunPatch struct {
	Request    *agent.RunRequest `json:"request,omitempty"`
	Injections []InjectionChange `json:"injections"`
}

// RequestInput 提供当前基础模型请求和有效注入。
type RequestInput struct {
	Meta       Meta        `json:"meta"`
	Request    RequestView `json:"request"`
	Injections []Injection `json:"injections"`
}

// SystemText 按模型接收顺序拼接非空区块与注入，以空行分隔并保留各部分原文。
func (in RequestInput) SystemText() string {
	system := in.Request.System
	parts := []string{system.Persona, system.Skills, system.Memory, system.Profile}
	for _, injection := range in.Injections {
		parts = append(parts, injection.Text)
	}
	parts = append(parts, system.DateTime)
	nonempty := parts[:0]
	for _, part := range parts {
		if part != "" {
			nonempty = append(nonempty, part)
		}
	}
	return strings.Join(nonempty, "\n\n")
}

// RequestPatch 仅调整可写请求字段；Provider replay 保持原样。
type RequestPatch struct {
	Persona         *string           `json:"persona,omitempty"` // 非 nil 时只替换本次请求的人格区块。
	Messages        *[]Message        `json:"messages,omitempty"`
	Model           *string           `json:"model,omitempty"`
	MaxOutputTokens *int              `json:"max_output_tokens,omitempty"`
	Tools           *[]Tool           `json:"tools,omitempty"`
	Injections      []InjectionChange `json:"injections"`
}

// ResponseInput 提供完整模式的实际响应。
type ResponseInput struct {
	Meta     Meta         `json:"meta"`
	Response llm.Response `json:"response"`
}

// ResponsePatch 只改写文本，实际模型与用量保持记录。
type ResponsePatch struct {
	Text *string `json:"text,omitempty"`
}

// StreamPhase 指定改写状态机事件。
type StreamPhase string

const (
	// Start 初始化单路由、单请求的私有状态。
	Start StreamPhase = "start"
	// Delta 处理交付前的文本块。
	Delta StreamPhase = "delta"
	// End 刷出剩余缓冲。
	End StreamPhase = "end"
	// Abort 清理失败请求的私有状态。
	Abort StreamPhase = "abort"
)

// StreamInput 的 State 仅属于当前钩子服务和 RequestID；Failure 在 Abort 时提供。
type StreamInput struct {
	Meta    Meta            `json:"meta"`
	Phase   StreamPhase     `json:"phase"`
	Text    string          `json:"text"`
	State   json.RawMessage `json:"state"`
	Failure *agent.Failure  `json:"failure,omitempty"`
}

// StreamPatch 返回零到多段输出；nil State 清空私有状态。
type StreamPatch struct {
	Texts []string        `json:"texts"`
	State json.RawMessage `json:"state"`
}

// ToolCallInput 提供即将执行的完整工具调用。
type ToolCallInput struct {
	Meta Meta           `json:"meta"`
	Call agent.ToolCall `json:"call"`
}

// ToolCallPatch 只修改参数；Agent 按最终参数重做 Schema 与工具策略检查。
type ToolCallPatch struct {
	Arguments *json.RawMessage `json:"arguments,omitempty"`
}

// ToolResultInput 保留真实执行结果及模型可见文本。
type ToolResultInput struct {
	Meta   Meta             `json:"meta"`
	Result agent.ToolResult `json:"result"`
}

// ToolResultPatch 只修改提供给模型的文本。
type ToolResultPatch struct {
	Text *string `json:"text,omitempty"`
}

// ResponseOutcome 观察改写后的完整响应或部分响应及错误。
type ResponseOutcome struct {
	Meta     Meta           `json:"meta"`
	Response llm.Response   `json:"response"`
	Failure  *agent.Failure `json:"failure,omitempty"`
}

// RunOutcome 观察已确认运行步骤及错误。
type RunOutcome struct {
	Meta           Meta            `json:"meta"`
	Result         agent.RunResult `json:"result"`
	Failure        *agent.Failure  `json:"failure,omitempty"`
	Inputs         []TurnInput     `json:"inputs,omitempty"`     // 与 RunInput.Inputs 相同。
	Deliveries     []Delivery      `json:"deliveries,omitempty"` // 按投递顺序；未投递任何内容时为空。
	HistoryWritten bool            `json:"history_written"`      // 本轮输入与回复已写入 Agent 历史时为 true。
}

// Observed 确认观察者已完成处理。
type Observed struct{}
