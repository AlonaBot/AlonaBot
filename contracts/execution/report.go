// Package execution 定义官方 Agent 经固定 JSON RPC 交给 Core 的执行记录。
package execution

// Service 是官方 Agent 上报单条执行记录的固定目标。
const Service = "core.agent.execution"

// Receipt 表示 Core 已接收记录。
type Receipt struct{}

// Report 表示一次执行中的不可变事件。ID 在重发时保持不变，模型事件使用实际请求 ID。
type Report struct {
	ID          string   `json:"id"`
	RunID       string   `json:"run_id"`
	TurnID      string   `json:"turn_id,omitempty"`
	Stage       string   `json:"stage"`          // 阶段决定 Name 和 Status 的业务含义。
	Name        string   `json:"name,omitempty"` // 工具名、确认 ID、投递分段 ID 或管理操作人。
	Status      string   `json:"status"`
	ErrorCode   string   `json:"error_code,omitempty"` // 机器错误码，错误正文单独采集。
	StartedAtMS int64    `json:"started_at_ms"`        // Unix 毫秒。
	DurationMS  int64    `json:"duration_ms"`
	Attempt     *Attempt `json:"attempt,omitempty"` // 仅实际发出的模型请求填写。
	Body        *Body    `json:"body,omitempty"`
	Preview     string   `json:"preview,omitempty"` // 工具组：Base64 媒体副本，不携带下载地址或访问句柄。
}

// Body 保存按来源分组的正文，混合快照只在全部允许时保留。
type Body struct {
	Context   string `json:"context,omitempty"`   // 上下文组：输入、提示词与历史，含旧回复和旧工具结果。
	Request   string `json:"request,omitempty"`   // 混合组：完整请求快照。
	Response  string `json:"response,omitempty"`  // 响应组：模型回复。
	Reasoning string `json:"reasoning,omitempty"` // 响应组：上游返回的思考内容。
	Candidate string `json:"candidate,omitempty"` // 响应组：完整交付候选。
	Confirmed string `json:"confirmed,omitempty"` // 工具组：平台已确认的正文。
	Arguments string `json:"arguments,omitempty"` // 工具组：工具参数。
	Result    string `json:"result,omitempty"`    // 工具组：工具结果。
	Delivery  string `json:"delivery,omitempty"`  // 工具组：平台投递正文。
	Error     string `json:"error,omitempty"`     // 混合组：可能回显请求的上游错误原文。
}

// Attempt 描述一次上游请求；推理属于输出，缓存读写属于输入，未报告的计数保持 nil。
type Attempt struct {
	TargetProvider   string `json:"target_provider"`
	TargetModel      string `json:"target_model"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	KeyID            string `json:"key_id,omitempty"` // 仅接受 key- 加十进制配置序号。
	CooldownMS       *int64 `json:"cooldown_ms,omitempty"`
	FirstDeltaMS     *int64 `json:"first_delta_ms,omitempty"`
	HTTPStatus       int    `json:"http_status,omitempty"`
	RateLimited      bool   `json:"rate_limited"`
	FallbackReason   string `json:"fallback_reason,omitempty"` // 机器原因码。
	InputTokens      *int   `json:"input_tokens,omitempty"`
	OutputTokens     *int   `json:"output_tokens,omitempty"`
	ReasoningTokens  *int   `json:"reasoning_tokens,omitempty"`
	CacheReadTokens  *int   `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens *int   `json:"cache_write_tokens,omitempty"`
}
