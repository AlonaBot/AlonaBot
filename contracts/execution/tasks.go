package execution

const (
	// OfficialAgentID 标识由 Core 管理执行记录和实时任务的官方 Agent。
	OfficialAgentID = "alonabot-agent-official"
	// LiveTasksService 查询官方 Agent 当前的实时和排队任务。
	LiveTasksService = "agent.tasks.list"
	// CancelTaskService 请求官方 Agent 取消指定任务。
	CancelTaskService = "agent.tasks.cancel"
	// SchemaVersion 是官方 Agent 实时任务内部契约版本。
	SchemaVersion = 1
)

// LiveTasksRequest 查询实时任务，不需要请求字段。
type LiveTasksRequest struct{}

// LiveTasksResponse 返回官方 Agent 当前任务快照。
type LiveTasksResponse struct {
	Tasks []LiveTask `json:"tasks"`
}

// CancelTaskRequest 指定待取消任务及管理操作人。
type CancelTaskRequest struct {
	RunID    string `json:"run_id"`
	Operator string `json:"operator"`
}

// CancelTaskResponse 返回官方 Agent 对取消请求的处理结果。
type CancelTaskResponse struct {
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// LiveTask 描述官方 Agent 当前的一条实时或排队任务。
type LiveTask struct {
	RunID          string `json:"run_id"`
	TurnID         string `json:"turn_id,omitempty"`
	TraceID        string `json:"trace_id,omitempty"`
	Status         string `json:"status"` // running 或 queued。
	Stage          string `json:"stage"`  // collecting、queued、waiting_model、executing_tool、waiting_confirmation、streaming 或 finishing。
	ProfileID      string `json:"profile_id"`
	InstanceID     string `json:"instance_id"`
	ChatID         string `json:"chat_id"`
	UserID         string `json:"user_id"`
	PluginID       string `json:"plugin_id"`
	TargetProvider string `json:"target_provider"`
	TargetModel    string `json:"target_model"`
	Model          string `json:"model"`
	StartedAtMS    int64  `json:"started_at_ms"`
	UpdatedAtMS    int64  `json:"updated_at_ms"`
	QueuePosition  int    `json:"queue_position,omitempty"`
	Summary        string `json:"summary,omitempty"`
}
