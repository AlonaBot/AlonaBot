// Package goal manages durable objectives evaluated by the installed Agent.
//
// [Create] saves a condition and its initial run. [Get] and [List] read the
// creator's saved goals. [Pause], [Resume] and [Cancel] change their execution
// state. [Checker] declares a service that evaluates saved run evidence.
//
// These calls require an Agent that provides the corresponding goal services.
// Core returns [errcode.Unavailable] if no Agent is available and
// [errcode.NotFound] if the Agent lacks the requested service. The Agent
// checks ownership against the authenticated creator plugin. The goal service
// contract also specifies [errcode.NotFound] for an unknown goal ID.
package goal

import (
	"context"
	"github.com/AlonaBot/AlonaBot/sdk/agent"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"time"
)

// RecoveryPolicy identifies the goal's restart policy.
type RecoveryPolicy string

const (
	// Manual pauses unfinished goals on restart until explicitly resumed. It is the default.
	Manual RecoveryPolicy = "manual"
	// Automatic is reserved for Agent implementations that resume goals
	// that were running before restart. An Agent without support must reject it.
	Automatic RecoveryPolicy = "automatic"
)

// Status describes a goal's state. Completed, Failed and Cancelled are terminal.
type Status string

const (
	// Pending awaits its first run.
	Pending Status = "pending"
	// Running is executing a run or an evaluation.
	Running Status = "running"
	// Paused retains progress and awaits resumption.
	Paused Status = "paused"
	// Completed has met the condition.
	Completed Status = "completed"
	// Failed has been judged impossible to complete.
	Failed Status = "failed"
	// Cancelled was explicitly canceled.
	Cancelled Status = "cancelled"
)

// Verdict records the outcome of a checker or separate model evaluation.
type Verdict string

const (
	// NotMet continues execution using Reason as guidance.
	NotMet Verdict = "not_met"
	// Met indicates that the condition was met.
	Met Verdict = "met"
	// Impossible indicates that the condition cannot be met with the available evidence.
	Impossible Verdict = "impossible"
)

// Evaluation gives a verdict and its reason.
type Evaluation struct {
	Verdict Verdict `json:"verdict"`
	Reason  string  `json:"reason"`
}

// CreateRequest supplies a verifiable condition and the first run. An empty EvaluatorModel uses the model selected for the run.
type CreateRequest struct {
	Condition      string           `json:"condition"`
	Run            agent.RunRequest `json:"run"`
	EvaluatorModel string           `json:"evaluator_model,omitempty"`
	Checker        string           `json:"checker,omitempty"`
	RecoveryPolicy RecoveryPolicy   `json:"recovery_policy,omitempty"`
}

// Goal holds the saved state and authenticated creator. JSON timestamps use RFC 3339.
type Goal struct {
	ID               string         `json:"id"`
	CreatorPluginID  string         `json:"creator_plugin_id"`
	Condition        string         `json:"condition"`
	RecoveryPolicy   RecoveryPolicy `json:"recovery_policy"`
	Status           Status         `json:"status"`
	RunCount         uint64         `json:"run_count"`
	LatestEvaluation *Evaluation    `json:"latest_evaluation,omitempty"`
	Reason           string         `json:"reason"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// IDRequest identifies a goal. The Agent checks ownership against the authenticated caller.
type IDRequest struct {
	ID string `json:"id"`
}

// ListRequest asks for all goals owned by the caller.
type ListRequest struct{}

// ListResponse holds the caller's goals.
type ListResponse struct {
	Goals []Goal `json:"goals"`
}

// CheckerInput holds the condition and saved run results for evaluation.
type CheckerInput struct {
	GoalID    string            `json:"goal_id"`
	Condition string            `json:"condition"`
	Runs      []agent.RunResult `json:"runs"`
}

// CreateService binds the Agent goal creation service.
var CreateService = rpc.JSON[CreateRequest, Goal]("@agent/goal.create")

// GetService binds the Agent goal lookup service.
var GetService = rpc.JSON[IDRequest, Goal]("@agent/goal.get")

// ListService binds the Agent goal listing service.
var ListService = rpc.JSON[ListRequest, ListResponse]("@agent/goal.list")

// PauseService binds the Agent goal pause service.
var PauseService = rpc.JSON[IDRequest, Goal]("@agent/goal.pause")

// ResumeService binds the Agent goal resume service.
var ResumeService = rpc.JSON[IDRequest, Goal]("@agent/goal.resume")

// CancelService binds the Agent goal cancellation service.
var CancelService = rpc.JSON[IDRequest, Goal]("@agent/goal.cancel")

// Create asks the Agent to save an objective and schedule its first run.
//
//	g, err := goal.Create(ctx, goal.CreateRequest{
//		Condition: "Return a valid invoice total.",
//		Run: agent.RunRequest{Input: llm.Request{
//			Messages: []llm.Message{{Role: llm.RoleUser, Text: "Add the invoice line items."}},
//		}},
//	})
//
// Condition must be nonempty and Run.Input must pass [llm.Validate]. An
// unrecognized RecoveryPolicy returns [errcode.InvalidArgument]. An empty
// RecoveryPolicy uses [Manual] under the goal service contract.
func Create(ctx context.Context, req CreateRequest) (Goal, error) {
	if req.Condition == "" {
		return Goal{}, errcode.InvalidArgument.New("condition is required")
	}
	if req.RecoveryPolicy != "" && req.RecoveryPolicy != Manual && req.RecoveryPolicy != Automatic {
		return Goal{}, errcode.InvalidArgument.New("unknown recovery policy")
	}
	if err := llm.Validate(req.Run.Input); err != nil {
		return Goal{}, err
	}
	return CreateService.Call(ctx, req)
}

// Get returns the saved goal with id for the current caller.
//
//	g, err := goal.Get(ctx, id)
//
// Use the ID returned by [Create] or an entry from [List].
func Get(ctx context.Context, id string) (Goal, error) {
	return GetService.Call(ctx, IDRequest{ID: id})
}

// List returns all goals owned by the current caller.
//
//	goals, err := goal.List(ctx)
func List(ctx context.Context) ([]Goal, error) {
	out, err := ListService.Call(ctx, ListRequest{})
	return out.Goals, err
}

// Pause asks the Agent to stop the current run cooperatively and retain confirmed progress.
//
//	g, err := goal.Pause(ctx, id)
//
// id identifies a goal owned by the current caller. Service errors are returned.
func Pause(ctx context.Context, id string) (Goal, error) {
	return PauseService.Call(ctx, IDRequest{ID: id})
}

// Resume asks the Agent to schedule a new run using the saved goal record.
//
//	g, err := goal.Resume(ctx, id)
//
// id identifies a goal owned by the current caller. Service errors are returned.
func Resume(ctx context.Context, id string) (Goal, error) {
	return ResumeService.Call(ctx, IDRequest{ID: id})
}

// Cancel asks the Agent to mark the goal as canceled and stop its current work cooperatively.
//
//	g, err := goal.Cancel(ctx, id)
//
// id identifies a goal owned by the current caller. Service errors are returned.
func Cancel(ctx context.Context, id string) (Goal, error) {
	return CancelService.Call(ctx, IDRequest{ID: id})
}

// Checker declares a deterministic goal evaluation service.
//
//	p.AgentHook(goal.Checker, "invoice").Handle(func(c *sdk.AgentHookContext, in goal.CheckerInput) (goal.Evaluation, error) {
//		if len(in.Runs) == 0 || in.Runs[len(in.Runs)-1].Text != "$42.00" {
//			return goal.Evaluation{Verdict: goal.NotMet, Reason: "The total is not $42.00 yet."}, nil
//		}
//		return goal.Evaluation{Verdict: goal.Met}, nil
//	})
//
// Register during plugin construction. id must be nonempty and contain only
// lowercase letters, digits, underscores or dots. The service name, including
// the goal.checker. prefix, may be at most 64 bytes. Use the full registered
// target (for example alonabot-plugin-invoices/goal.checker.invoice) in
// [CreateRequest.Checker]. An invalid service name fails registration.
func Checker(id string) rpc.Method[CheckerInput, Evaluation] {
	target := "/goal.checker." + id
	if id == "" {
		target = "/"
	}
	return rpc.JSON[CheckerInput, Evaluation](target)
}
