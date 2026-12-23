// Package embed requests text embeddings from the installed Agent.
package embed

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// ServiceName names the Agent embedding service.
const ServiceName = "ai.embed"

// Request supplies the strings to embed in input order.
type Request struct {
	Inputs []string `json:"inputs"`          // At least one input.
	Model  string   `json:"model,omitempty"` // Empty uses the Agent's embedding_model.
}

// Response holds vectors in input order, the selected model and any reported usage.
type Response struct {
	Vectors     [][]float32 `json:"vectors"`
	Model       string      `json:"model"`                  // Name of the model configuration used.
	InputTokens *int        `json:"input_tokens,omitempty"` // Nil when the provider omits input usage.
}

// Service binds the request and response types for embeddings.
var Service = rpc.JSON[Request, Response](ai.AgentTarget + "/" + ServiceName)

// Text asks the Agent for an embedding vector for each input string.
//
//	response, err := embed.Text(ctx, embed.Request{Inputs: []string{"buy milk", "buy juice"}})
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
//
// See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func Text(ctx context.Context, req Request) (Response, error) {
	return Service.Call(ctx, req)
}
