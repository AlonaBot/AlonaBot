package llm

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// DecideServiceName names the Agent decision service.
const DecideServiceName = "llm.decide"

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

// DecideRequest groups named questions about one input for a decision or chat model.
type DecideRequest struct {
	Input     string              `json:"input"`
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

// DecideResponse maps each question name to its answer, including refusals.
type DecideResponse struct {
	Answers     map[string]Answer `json:"answers"`
	Model       string            `json:"model"`                  // Name of the model configuration used.
	InputTokens *int              `json:"input_tokens,omitempty"` // Nil when the provider omits input usage.
}

// DecideService binds the request and response types for decisions.
var DecideService = rpc.JSON[DecideRequest, DecideResponse](AgentTarget + "/" + DecideServiceName)

// Decide asks the Agent to answer named questions about the same input.
//
// Estimate whether a customer wants a refund.
//
//	response, err := llm.Decide(ctx, llm.DecideRequest{
//		Input: "Please return my payment.", Model: "support",
//		Questions: map[string]llm.Question{
//			"refund": {Type: llm.QuestionYesNo, Instructions: "Is the customer requesting a refund?"},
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
//	response, err := llm.Decide(ctx, llm.DecideRequest{
//		Input: "I was billed twice.", Model: "support",
//		Questions: map[string]llm.Question{
//			"team": {
//				Type: llm.QuestionChoice, Instructions: "Which team should handle this ticket?",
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
// The Agent validates the input, questions and required model name. Chat models
// estimate their own probabilities, which are uncalibrated. A service error may
// accompany partial answers. Check Refused for each answer before interpreting
// its fields. A probability or score of zero is valid even when omitted from JSON.
func Decide(ctx context.Context, req DecideRequest) (DecideResponse, error) {
	return DecideService.Call(ctx, req)
}
