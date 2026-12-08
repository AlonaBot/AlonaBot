package llm

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// EmbedServiceName names the Agent embedding service.
const EmbedServiceName = "llm.embed"

// EmbedRequest supplies the strings to embed in input order.
type EmbedRequest struct {
	Inputs []string `json:"inputs"`          // At least one input.
	Model  string   `json:"model,omitempty"` // Empty uses the Agent's embedding_model.
}

// EmbedResponse holds vectors in input order, the selected model and any reported usage.
type EmbedResponse struct {
	Vectors     [][]float32 `json:"vectors"`
	Model       string      `json:"model"`                  // Name of the model configuration used.
	InputTokens *int        `json:"input_tokens,omitempty"` // Nil when the provider omits input usage.
}

// EmbedService binds the request and response types for embeddings.
var EmbedService = rpc.JSON[EmbedRequest, EmbedResponse](AgentTarget + "/" + EmbedServiceName)

// Embed asks the Agent for an embedding vector for each input string.
//
//	response, err := llm.Embed(ctx, llm.EmbedRequest{Inputs: []string{"buy milk", "buy juice"}})
//
// The call uses the caller's identity and deadline. The official Agent
// requires at least one input and returns INVALID_ARGUMENT for an empty list
// or any empty string. An unknown explicit model or one that is not an
// embedding model also returns INVALID_ARGUMENT. When Model is empty, a
// missing or invalid default embedding_model returns FAILED_PRECONDITION.
//
// Vectors correspond to the input order. Keep any returned vectors even if
// the call returns an error, for example when the official Agent computes
// the embeddings but fails to record usage.
func Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error) {
	return EmbedService.Call(ctx, req)
}
