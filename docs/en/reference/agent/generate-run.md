# Generate and Run

```go
llm.Generate(ctx, req llm.Request) (llm.Response, error)
llm.GenerateStream(ctx, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error)
agent.Run(ctx, req agent.RunRequest) (agent.RunResult, error)
agent.RunStream(ctx, req agent.RunRequest, onEvent func(agent.RunEvent) error) (agent.RunResult, error)
```

Generate targets `@agent/llm.generate`; GenerateStream targets `@agent/llm.generate.stream`. Run targets the independent `@agent/agent.run` service; RunStream targets `@agent/agent.run.stream`. Complete and stream handlers have distinct registrations. One Generate makes one model request. A Run can make multiple requests and execute tools. Calling the SDK service returns execution results; reading and persisting chat history belongs to the Agent conversation entry point. Provider replay state stays in the Agent and must be returned to the Provider unchanged.

| Type/field | Contract |
|---|---|
| Message.Role | llm.Role: RoleUser or RoleAssistant |
| Message.Text | string, complete text, preserved as supplied |
| Request.Messages | []Message, at least one, in supplied order |
| Request.System | string, base system prompt |
| Request.Model | string; empty selects the configured chat model |
| Request.MaxOutputTokens | int; zero uses the model configuration; negative is InvalidArgument |
| Response.Text | string, complete rewritten response |
| Response.Model | string, actual model configuration name |
| Response.StopReason | string, normalized stop reason, unknown values preserved |
| Response.InputTokens/OutputTokens | *int; nil means unavailable, a pointer preserves an actual zero |
| Delta.RequestID | string, assigned by Agent per model request |
| Delta.Sequence | uint64, delivered sequence starting at zero within that request |
| Delta.Text | string, delta after streaming hooks |
| RunRequest.Input | llm.Request, initial input and model options |
| RunRequest.Tools | *ToolSelection; nil selects all tools accessible to this call |
| ToolSelection.Names | []string, only these full tool identifiers; an empty list disables tools |
| RunResult.RunID | string, execution identifier |
| RunResult.Text | string, concatenation of all delivered model text in this Run |
| RunResult.Steps | []RunStep, actual execution order |
| RunResult.InputTokens/OutputTokens | *int, summed only when every request supplies that usage |
| RunStep.Kind | StepKind, model or tool |
| RunStep.RequestID | string, originating model request |
| RunStep.Model/Tool | *llm.Response / *ToolResult; set exactly the branch selected by Kind |
| ToolCall.Name | string, full tool identifier |
| ToolCall.CallID | string, Provider tool call identifier |
| ToolCall.Arguments | json.RawMessage, complete JSON object after hooks |
| ToolResult.Call | ToolCall, actual executed call and arguments |
| ToolResult.Raw | json.RawMessage, original result |
| ToolResult.Text | string, result supplied to the model |
| ToolResult.Failure | *Failure, actual execution error if present |
| Failure.Code/Message | strings, error code and full cause |
| RunEvent.RunID/RequestID | strings, Run and model request identifiers |
| RunEvent.Sequence | uint64, starting at zero across the whole Run |
| RunEvent.Kind | EventKind: text_delta, tool_started or tool_finished |
| RunEvent.Text/Call/Result | string / *ToolCall / *ToolResult; use the corresponding Kind branch |

Successful streaming Response.Text equals the concatenation of successfully delivered deltas. Interrupted calls return confirmed partial results together with the error. Returning an error from a callback cancels the generation/Run and returns that error with the partial result. SDK encoding, handlers and calls preserve payload plus error.

Operations submitted through `tool.Confirm` default to `ALLOW` and return without sending a confirmation message, including calls with no Actor. Administrator overrides from `/api/v1/tools/policies` and profile policies remain effective; `CONFIRM` requires a trusted Actor and target. Tool services keep their declared default policies.
