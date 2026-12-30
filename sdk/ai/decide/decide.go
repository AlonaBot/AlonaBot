// Package decide asks the Agent to answer named questions about a shared input.
package decide

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// ServiceName names the Agent decision service.
const ServiceName = "ai.decide.v2"

// QuestionType determines which fields describe a question and its answer.
type QuestionType string

const (
	// QuestionYesNo asks for the probability that a statement is true.
	QuestionYesNo QuestionType = "yes_no"
	// QuestionChoice asks which named option is most likely.
	QuestionChoice QuestionType = "choice"
	// QuestionScore asks for a rating on an ordered scale.
	QuestionScore QuestionType = "score"
)

// Question describes one judgment to make about the shared input.
type Question struct {
	Type         QuestionType      `json:"type"`
	Instructions string            `json:"instructions"`
	Choices      map[string]string `json:"choices,omitempty"` // Choice only. At least two names mapped to optional descriptions.
	Levels       []string          `json:"levels,omitempty"`  // Score only. At least two labels from lowest to highest, starting at zero.
}

// Request groups named questions about one input for a decision or chat model.
type Request struct {
	State     any
	Questions map[string]Question
	Model     string
}

// ServiceRequest keeps arbitrary JSON objects separate from authorized content.
type ServiceRequest struct {
	State     json.RawMessage     `json:"state,omitempty"`
	Content   []ai.Part           `json:"content,omitempty"`
	Questions map[string]Question `json:"questions"`
	Model     string              `json:"model"`
}

// Answer reports one judgment. When Refused is true, all other fields have their zero values.
type Answer struct {
	Type          QuestionType       `json:"type"`
	Probability   float64            `json:"probability,omitempty"`   // Probability of yes for QuestionYesNo.
	Choice        string             `json:"choice,omitempty"`        // Most probable option for QuestionChoice.
	Score         float64            `json:"score,omitempty"`         // Probability-weighted mean of the zero-based level indices for QuestionScore.
	Probabilities map[string]float64 `json:"probabilities,omitempty"` // Keyed by option name or decimal level index ("0", "1", ...).
	Refused       bool               `json:"refused,omitempty"`
}

// Response maps each question name to its answer, including refusals.
type Response struct {
	ai.Usage
	Answers map[string]Answer `json:"answers"`
	Model   string            `json:"model"` // Name of the model configuration used.
}

// Service binds the request and response types for decisions.
var Service = rpc.JSON[ServiceRequest, Response](ai.AgentTarget + "/" + ServiceName)

// Ask asks the Agent to answer named questions about the same input.
//
// Estimate whether a customer wants a refund.
//
//	response, err := decide.Ask(ctx, decide.Request{
//		State: "Please return my payment.", Model: "support",
//		Questions: map[string]decide.Question{
//			"refund": {Type: decide.QuestionYesNo, Instructions: "Is the customer requesting a refund?"},
//		},
//	})
//	if err != nil {
//		return err
//	}
//	answer := response.Answers["refund"]
//	if answer.Refused {
//		return c.Reply("Please review this request manually.")
//	}
//	return c.Reply(fmt.Sprintf("Refund probability: %.2f", answer.Probability))
//
// Choose a team to handle a ticket.
//
//	response, err := decide.Ask(ctx, decide.Request{
//		State: "I was billed twice.", Model: "support",
//		Questions: map[string]decide.Question{
//			"team": {
//				Type: decide.QuestionChoice, Instructions: "Which team should handle this ticket?",
//				Choices: map[string]string{"billing": "Payments and invoices", "other": ""},
//			},
//		},
//	})
//	if err != nil {
//		return err
//	}
//	answer := response.Answers["team"]
//	if answer.Refused {
//		return c.Reply("Please assign this ticket manually.")
//	}
//	return c.Reply(answer.Choice)
//
// Ask grants the Agent read access to each image without changing the caller’s tokens.
// The Agent validates the input, questions and required model name. Chat models
// estimate their own probabilities, which are uncalibrated. A service error may
// accompany partial answers. Check Refused for each answer before interpreting
// its fields. A probability or score of zero is valid even when omitted from JSON.
//
// See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func Ask(ctx context.Context, req Request) (Response, error) {
	wire := ServiceRequest{Questions: req.Questions, Model: req.Model}
	var parts []ai.Part
	switch v := req.State.(type) {
	case string:
		parts = []ai.Part{ai.Text(v)}
	case message.Chain:
		parts = ai.Parts(v)
	case []ai.Part:
		parts = v
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return Response{}, fmt.Errorf("encode decision state: %w", err)
		}
		if raw[0] != '{' {
			return Response{}, errcode.InvalidArgument.New("decision state requires text, parts, a chain or a JSON object")
		}
		wire.State = raw
		return Service.Call(ctx, wire)
	}
	var err error
	wire.Content, err = ai.Grant(ctx, parts)
	if err != nil {
		return Response{}, err
	}
	return Service.Call(ctx, wire)
}
