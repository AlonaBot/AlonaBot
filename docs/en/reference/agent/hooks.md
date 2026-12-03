# Eight Agent hook stages

The `sdk/agent/hook` package accepts `sdk.Registrar`, so registration works on Plugin and SubPlugin. Each registration requires a nonempty stable ID within the plugin and supports Priority(int32) and typed Handle. Internally these are ordinary services with reentry enabled and an allowlist for the current `@agent` role. Agent executes them in `(priority, plugin_id, route_id)` order, smaller priorities first.

```go
hook.BeforeRequest(p, "weather").Priority(10).
    Handle(func(c *sdk.ServiceContext, in hook.RequestInput) (hook.RequestPatch, error) {
        return hook.RequestPatch{Injections: []hook.InjectionChange{
            {Op: hook.Upsert, Key: "temperature", Scope: hook.Run, Text: "temperature: 28 C"},
        }}, nil
    })
```

| Registration | Input | Output |
|---|---|---|
| BeforeRun | RunInput | RunPatch, change initial input and injections |
| BeforeRequest | RequestInput | RequestPatch, change the current model request and injections |
| RewriteResponse | ResponseInput | ResponsePatch, rewrite complete mode text |
| RewriteStream | StreamInput | StreamPatch, rewrite/buffer/flush streaming text |
| BeforeToolCall | ToolCallInput | ToolCallPatch, change arguments |
| AfterToolCall | ToolResultInput | ToolResultPatch, change model-visible result text |
| OnResponse | ResponseOutcome | error, observe rewritten response, actual usage and failure |
| AfterRun | RunOutcome | error, observe Run result and failure |

Every input contains Meta. Meta.RunID is empty for independent Generate, RequestID is set once a model request starts, Iteration starts at 1 inside a Run, and GoalID is set for Goal execution. Trusted caller identity, permissions, cancellation and deadlines come from `*sdk.ServiceContext`.

| Type/field | Contract |
|---|---|
| RunInput.Request | agent.RunRequest, initial request |
| RunInput.Injections / RequestInput.Injections | []Injection, effective injections, separately from the base request |
| RunPatch.Request | *agent.RunRequest, nil keeps the original |
| RunPatch.Injections / RequestPatch.Injections | []InjectionChange, explicit updates/deletions |
| RequestInput.Request | RequestView, complete base model request |
| RequestView.Persona | string (`persona`), original current persona prompt |
| RequestView.Messages | []hook.Message, complete model context |
| RequestView.Model/MaxOutputTokens | string/int, same model and token semantics as llm.Request |
| RequestView.Tools | []Tool, tools actually visible to the model for this request |
| hook.Message.Role/Text | hook.Role (RoleUser, RoleAssistant or RoleTool); Text is the complete string |
| hook.Message.ToolCalls | []agent.ToolCall, assistant tool calls |
| hook.Message.ToolResult | *agent.ToolResult, corresponding tool result |
| hook.Message.Replay | json.RawMessage, read-only Provider state |
| Tool.Name/Description/InputSchema | full identifier, description, raw JSON Schema |
| RequestPatch.Messages/Model/MaxOutputTokens/Tools | pointers to their RequestView field types; nil keeps the value, a pointer to an empty value clears it |
| ResponseInput.Response | llm.Response, actual complete-mode response |
| ResponsePatch.Text | *string, nil keeps text, pointer to empty clears it |
| ToolCallInput.Call | agent.ToolCall, actual proposed call |
| ToolCallPatch.Arguments | *json.RawMessage, nil keeps arguments; replacement must be a JSON object |
| ToolResultInput.Result | agent.ToolResult, real execution result |
| ToolResultPatch.Text | *string, only model-visible text is writable |
| ResponseOutcome.Response/Failure | llm.Response / *agent.Failure, confirmed response and failure |
| RunOutcome.Result/Failure | agent.RunResult / *agent.Failure, confirmed Run and failure |

Actual model identity, token counts and execution results stay truthful. Agent validates the final patched arguments against the Schema and existing tool policy. Modification hook errors terminate the operation. Observer errors are logged in full and remaining observers continue. The observer service returns `Observed {}` while the SDK Handle accepts a function returning only error. Replay state remains unchanged across patches.

`RequestPatch.Persona *string` (`persona,omitempty`) replaces only this request's persona; nil keeps it and a pointer to an empty string clears it. BeforeRun retains the current persona prompt in RunInput.Request.Input.System.

`RequestInput.Injections` contains Agent-owned paragraphs and plugin injections. Each paragraph's PluginID identifies its owner; Agent-owned paragraphs use the Agent's own plugin ID, with keys and content defined in that Agent's documentation. The slice order is the order sent to the model. The SDK declares no Agent-specific paragraph fields or constants.

`RequestInput.Injection(pluginID, key string) (Injection, bool)` returns the first paragraph matching both PluginID and Key. `RequestInput.SystemText() string` joins Persona followed by each Injection.Text in slice order with blank lines, skipping empty strings. Plugins may only Upsert or Delete their own injections; paragraphs owned by the Agent or other plugins are read-only. No field allows rewriting the entire system prompt.

## Injection ownership and lifetime

InjectionChange contains Op (Upsert or Delete), Key string, Scope (Request or Run), and Text string. Agent derives ownership from the trusted hook service. Injection exposes PluginID, RouteID, Key, Scope and Text. The storage key is `(plugin_id, scope, key)`.

Upsert replaces text for the same key; Delete explicitly removes it. A plugin's Request injection overrides its same-key Run injection for that model request, then the Run injection becomes effective again. Request injections returned by BeforeRun apply to the first request. Run injections last until the Run ends; independent Generate accepts Request injections. Plugin injections are ordered by hook order and then key within one route. Agent assembles these with its own paragraphs into the effective Injections slice, placed after Persona. Hooks receive the base request and the effective injection list separately, and Agent rebuilds the prompt for each model request. Injection text stays in runtime state; persisting it into long-term history is an explicit business operation.

For example, plugin A Upserts Run key `location` with `location: Singapore` and plugin B Upserts Run key `temperature` with `temperature: 28 C`. Both survive across requests. A can Upsert `location` again without affecting B. B deletes its temperature with `{Op: Delete, Key: "temperature", Scope: Run}`. A Request-scoped location overrides A's Run location only for that request.

## Streaming rewrite state and flush

StreamInput contains Meta, Phase (Start/Delta/End/Abort), Text string (Delta input), State json.RawMessage (the preceding private state), and Failure *agent.Failure (Abort cause). StreamPatch contains Texts []string (zero, one or several outputs) and State json.RawMessage (nil clears state). Agent isolates state by hook service plus RequestID.

Start initializes state. Delta may buffer incomplete matches: receiving `sec` can emit no text and save that prefix in State; the next `ret` can emit `[redacted]`. End flushes the remaining buffer and clears State. An upstream End output must pass through downstream Delta processing before downstream End is invoked. Abort cleans up state; if the link has failed, Agent releases its local state. Rewriting happens before delivery, so delivered text is final. Complete mode uses RewriteResponse; streaming completion uses OnResponse to observe the rewritten aggregate. Subsequent model context, Run results and chat history use rewritten content.

## Conversation context, delivery and Embedding

Both hook Builder and ObserverBuilder expose chainable Optional(), forwarding to service.Builder.Optional(). Hooks default to required; Descriptor.Optional returns the declaration.

Meta adds Session string (json: session,omitempty, session SID for conversation rounds and scheduled tasks), HistoryKey string (history_key,omitempty, Agent history key for conversation rounds), and Persona string (persona,omitempty, the round's persona name, empty for the built-in default prompt).

TurnInput contains Text string (text, user input matching saved history), Speaker string (speaker,omitempty, speaker user string), and Message string (message,omitempty, triggering message handle, empty for buttons without a message). RunInput and RunOutcome add Inputs []TurnInput (inputs,omitempty), in arrival order, empty for runs without user input. RunOutcome also adds Deliveries []Delivery (deliveries,omitempty) and HistoryWritten bool (history_written, always encoded), recording per-segment delivery and history persistence. Delivery contains Text string (text, actually delivered text), Messages []string (messages,omitempty, platform-accepted handles in send order), and Failure *agent.Failure (failure,omitempty, incomplete delivery cause).

llm.Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) directly calls EmbedService at @agent/llm.embed (EmbedServiceName = "llm.embed"). EmbedRequest contains Inputs []string (inputs, at least one) and Model string (model,omitempty, empty selects the Agent's global embedding_model). EmbedResponse contains Vectors [][]float32 (vectors, in input order), Model string (model, actual model configuration name), and InputTokens *int (input_tokens,omitempty, absent when the Provider omits usage, preserving explicit zero). Agent owns input validation. Schema IDs are github.com/AlonaBot/AlonaBot/sdk/llm.EmbedRequest and github.com/AlonaBot/AlonaBot/sdk/llm.EmbedResponse, both at version 1.
