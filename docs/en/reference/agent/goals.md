# Persistent Goal management

The `sdk/agent/goal` package exposes Create(ctx, CreateRequest), Get(ctx,id), Pause(ctx,id), Resume(ctx,id), Cancel(ctx,id), each returning (Goal,error), and List(ctx) returning ([]Goal,error). Targets are `@agent/goal.create`, `.get`, `.list`, `.pause`, `.resume` and `.cancel`. IDRequest contains ID string; ListRequest is an empty object and ListResponse contains Goals []Goal. Missing IDs return NotFound.

| Type/field | Contract |
|---|---|
| CreateRequest.Condition | required string, verifiable completion condition |
| CreateRequest.Run | agent.RunRequest, initial execution input and tools |
| CreateRequest.EvaluatorModel | string, empty selects the model chosen for this Run; assessment is a separate model request |
| CreateRequest.Checker | optional full target of a deterministic checking service |
| CreateRequest.RecoveryPolicy | Manual by default (including empty); Automatic is reserved and must be rejected explicitly by Agents that do not implement it |
| Goal.ID/CreatorPluginID | strings, ID and authenticated owner |
| Goal.Condition/RecoveryPolicy | completion condition and effective recovery policy |
| Goal.Status | Pending, Running, Paused, Completed, Failed or Cancelled; JSON values are lowercase |
| Goal.RunCount | uint64, number of executed Runs |
| Goal.LatestEvaluation | *Evaluation, latest saved assessment if available |
| Goal.Reason | string, full pause or failure reason |
| Goal.CreatedAt/UpdatedAt | time.Time, JSON RFC3339 |
| Evaluation.Verdict | NotMet, Met or Impossible; JSON not_met/met/impossible |
| Evaluation.Reason | string, evidence and explanation; NotMet guides the next Run |
| CheckerInput.GoalID/Condition | strings, identity and condition |
| CheckerInput.Runs | []agent.RunResult, saved execution evidence in order |

`goal.Checker(owner,id)` accepts sdk.Registrar and returns a typed service builder for CheckerInput → Evaluation. The service name is `goal.checker.<id>`, route `svc.goal.checker.<id>`, with current Agent access and explicit reentry. The eight hook service names are `agent.hook.<lowercase-stage>.<id>` and routes add `svc.`.

After every Run, the default evaluator independently assesses the condition and recorded evidence. When Checker is provided its Evaluation decides acceptance. Met completes the Goal, Impossible fails it, and NotMet starts another Run with the reason as guidance. Operational errors during running or assessment pause the Goal and save their full reason. Pause cooperatively cancels the Run and saves confirmed steps; Cancel enters the terminal Cancelled state. Management authorizes by real creator plugin; Agent's interactive entry uses trusted user permissions.

Goals, execution evidence, progress and assessments belong to the Agent database. Scheduling reuses existing dynamic tasks. Manual recovery pauses unfinished work after restart. Automatic is reserved for future Agent implementation and restores only Goals that were running before restart. Explicitly paused Goals require Resume. Recovery schedules a new Run from saved evidence; later steps verify side-effect calls with unknown outcomes. Each Run reacquires location, temperature and other injections.

```go
g, err := goal.Create(c, goal.CreateRequest{
    Condition: "The requested report is saved and the checker accepts it",
    Run: agent.RunRequest{Input: llm.Request{
        Messages: []llm.Message{{Role: llm.RoleUser, Text: "Prepare the report"}},
    }},
    RecoveryPolicy: goal.Manual,
})
if err != nil { return err }
g, err = goal.Get(c, g.ID) // After restart, unfinished Manual Goals are Paused.
if err != nil { return err }
_, err = goal.Resume(c, g.ID) // Schedule a new Run from saved evidence.
return err
```

If cancellation prevents the terminal response from arriving, GenerateStream retains successfully delivered text. RunStream retains the confirmed RunID, model text and ToolFinished records; unavailable model identity and usage stay empty. Successful terminal text must match delivered text.
