package llm

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/service"
)

// EmbedServiceName 指定 Agent 提供的向量生成服务。
const EmbedServiceName = "llm.embed"

// EmbedRequest 描述按输入顺序生成向量的请求。
type EmbedRequest struct {
	Inputs []string `json:"inputs"`          // 至少一条。
	Model  string   `json:"model,omitempty"` // 空值使用 Agent 的 embedding_model。
}

// EmbedResponse 返回与输入同序的向量、实际模型与可选用量。
type EmbedResponse struct {
	Vectors     [][]float32 `json:"vectors"`
	Model       string      `json:"model"`                  // 实际使用的模型配置名。
	InputTokens *int        `json:"input_tokens,omitempty"` // Provider 未提供时缺失。
}

// EmbedService 共享向量生成服务的目标和输入输出类型。
var EmbedService = service.JSON[EmbedRequest, EmbedResponse](AgentTarget + "/" + EmbedServiceName)

// Embed 沿用调用身份与期限，由 Agent 校验输入并生成向量。
func Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error) {
	return EmbedService.Call(ctx, req)
}
