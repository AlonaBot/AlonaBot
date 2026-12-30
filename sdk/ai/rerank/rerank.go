// Package rerank ranks documents against a query using the installed Agent.
package rerank

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// ServiceName names the Agent document reranking service.
const ServiceName = "ai.rerank"

// Request supplies the query and candidate documents in their original order.
type Request struct {
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	Model     string   `json:"model"`
}

// Response lists one result per input document in descending score order.
type Response struct {
	ai.Usage
	Results []RankedDocument `json:"results"`
	Model   string           `json:"model"` // Name of the model configuration used.
}

// RankedDocument pairs a relevance score with the document's original position.
type RankedDocument struct {
	Index int     `json:"index"` // Zero-based index in Request.Documents.
	Score float64 `json:"score"`
}

// Service binds the request and response types for document reranking.
var Service = rpc.JSON[Request, Response](ai.AgentTarget + "/" + ServiceName)

// Documents asks the Agent to rank documents by relevance to a query.
//
//	docs := []string{"Train timetable", "Bus fares"}
//	response, err := rerank.Documents(ctx, rerank.Request{Query: "next train", Documents: docs, Model: "search"})
//	if err != nil {
//		return err
//	}
//	return c.Reply(docs[response.Results[0].Index])
//
// The Agent validates the query, documents and required model name. A service
// error may accompany partial results. Use Index to look up each original document.
//
// See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func Documents(ctx context.Context, req Request) (Response, error) {
	return Service.Call(ctx, req)
}
