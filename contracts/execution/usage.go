package execution

// UsageService 是官方 Agent 查询本人用量的固定目标，用户身份取自 Core 持有的父调用。
const UsageService = "core.agent.usage"

// UsageRequest 指定时间范围 [FromMS, ToMS)，Unix 毫秒。
type UsageRequest struct {
	FromMS int64 `json:"from_ms"`
	ToMS   int64 `json:"to_ms"`
}

// TokenTotals 是各项用量之和；推理属于输出，缓存读写属于输入。Reported 为上游报告了该项的请求数。
type TokenTotals struct {
	Input              int64 `json:"input"`
	Output             int64 `json:"output"`
	Reasoning          int64 `json:"reasoning"`
	CacheRead          int64 `json:"cache_read"`
	CacheWrite         int64 `json:"cache_write"`
	InputReported      int64 `json:"input_reported"`
	OutputReported     int64 `json:"output_reported"`
	ReasoningReported  int64 `json:"reasoning_reported"`
	CacheReadReported  int64 `json:"cache_read_reported"`
	CacheWriteReported int64 `json:"cache_write_reported"`
}

// ModelTotals 是一个实际模型的用量。
type ModelTotals struct {
	Provider string      `json:"provider"`
	Model    string      `json:"model"`
	Requests int64       `json:"requests"`
	Tokens   TokenTotals `json:"tokens"`
}

// UsageResponse 是请求者本人的用量，Models 按请求数降序。
type UsageResponse struct {
	Requests int64         `json:"requests"`
	Tokens   TokenTotals   `json:"tokens"`
	Models   []ModelTotals `json:"models"`
}
