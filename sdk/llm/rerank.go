package llm

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// RerankServiceName names the Agent document reranking service.
const RerankServiceName = "llm.rerank"

// RerankRequest supplies the query and candidate documents in their original order.
type RerankRequest struct {
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	Model     string   `json:"model"`
}

// RerankResponse lists one result per input document in descending score order.
type RerankResponse struct {
	Results []RankedDocument `json:"results"`
	Model   string           `json:"model"` // Name of the model configuration used.
}

// RankedDocument pairs a relevance score with the document's original position.
type RankedDocument struct {
	Index int     `json:"index"` // Zero-based index in RerankRequest.Documents.
	Score float64 `json:"score"`
}

// RerankService binds the request and response types for document reranking.
var RerankService = rpc.JSON[RerankRequest, RerankResponse](AgentTarget + "/" + RerankServiceName)

// Rerank asks the Agent to rank documents by relevance to a query.
//
//	docs := []string{"Train timetable", "Bus fares"}
//	response, err := llm.Rerank(ctx, llm.RerankRequest{Query: "next train", Documents: docs, Model: "search"})
//	if err != nil {
//		return err
//	}
//	return c.Reply(docs[response.Results[0].Index])
//
// The Agent validates the query, documents and required model name. A service
// error may accompany partial results. Use Index to look up each original document.
func Rerank(ctx context.Context, req RerankRequest) (RerankResponse, error) {
	return RerankService.Call(ctx, req)
}
