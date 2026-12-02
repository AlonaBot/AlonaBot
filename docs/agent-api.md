# Agent, service and lifecycle API

This page defines the shared public contract for SDK consumers and Agent/Core implementers. Matcher builders, OnSleep and the existing text generation call have SDK implementations. Agent runs, hook scheduling, injections, rewriting and persistent Goals require Agent services. The Core runtime supports discovery, role authorization, reentry and streaming through four negotiated capabilities at version 1.

## Matcher builders and sleep

Plugin, SubPlugin and CommandGroup return `*CommandBuilder` from Command, `*TextBuilder` from Keyword/StartsWith/EndsWith/FullMatch, `*RegexBuilder` from Regex, and `*RawBuilder` from Raw. Every builder supports Permission, Priority, Rule, Continue and Handle. Each fluent method returns its own builder type.

Command alone supports Menu, Alias, Args, Optional, RawTail, Description, UsageKey and Silent. Text/Regex/Raw support ID. Text alone supports IgnoreCase; regular expressions use `(?i)`. Private registration state is shared. Handle ends registration and retains the existing signature checks.

For `message.created`, dispatch runs path commands, the five text matchers above, Agent message events, Raw handlers, and remaining message events in that order. Priority sorts within each stage. Recognized path commands continue to suppress later text matching and Raw handlers. Text matchers that pass their Rules set command consumption, which `NotCommand()` checks. An Agent event Handler can call `StopPropagation()` after successfully registering its conversation continuation to end further dispatch of the original message.

Event `MessageFilter` retains OR semantics for `ToMe`, `ChatTypes`, and wake words; `TriggersConfig` selects `mention/private/wake_word` checks. Multiple Rules use AND, while `Any` uses OR, retaining short-circuiting and errors. `Regex(".*")` remains a text command; a regex executed inside `On(MessageCreated).Rule(...)` follows its event route's order.

Menu opts a command into publication. Publication still depends on the effective primary name being one token and existing permission, Profile, prefix and platform rules. Administrator renaming continues to affect eligibility.

`p.OnSleep(func(context.Context) error)` may be registered once. STOPPING with reason IDLE invokes OnSleep followed by OnStop, using the same original stopping deadline. Errors and panics are logged with their full cause and remaining cleanup proceeds. A callback that ignores cancellation is abandoned when the shared deadline expires. Other stop reasons invoke OnStop. Waking initializes through OnStart and OnReady.

## Generate and Run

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

## Eight Agent hook stages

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

### Injection ownership and lifetime

InjectionChange contains Op (Upsert or Delete), Key string, Scope (Request or Run), and Text string. Agent derives ownership from the trusted hook service. Injection exposes PluginID, RouteID, Key, Scope and Text. The storage key is `(plugin_id, scope, key)`.

Upsert replaces text for the same key; Delete explicitly removes it. A plugin's Request injection overrides its same-key Run injection for that model request, then the Run injection becomes effective again. Request injections returned by BeforeRun apply to the first request. Run injections last until the Run ends; independent Generate accepts Request injections. Plugin injections are ordered by hook order and then key within one route. Agent assembles these with its own paragraphs into the effective Injections slice, placed after Persona. Hooks receive the base request and the effective injection list separately, and Agent rebuilds the prompt for each model request. Injection text stays in runtime state; persisting it into long-term history is an explicit business operation.

For example, plugin A Upserts Run key `location` with `location: Singapore` and plugin B Upserts Run key `temperature` with `temperature: 28 C`. Both survive across requests. A can Upsert `location` again without affecting B. B deletes its temperature with `{Op: Delete, Key: "temperature", Scope: Run}`. A Request-scoped location overrides A's Run location only for that request.

### Streaming rewrite state and flush

StreamInput contains Meta, Phase (Start/Delta/End/Abort), Text string (Delta input), State json.RawMessage (the preceding private state), and Failure *agent.Failure (Abort cause). StreamPatch contains Texts []string (zero, one or several outputs) and State json.RawMessage (nil clears state). Agent isolates state by hook service plus RequestID.

Start initializes state. Delta may buffer incomplete matches: receiving `sec` can emit no text and save that prefix in State; the next `ret` can emit `[redacted]`. End flushes the remaining buffer and clears State. An upstream End output must pass through downstream Delta processing before downstream End is invoked. Abort cleans up state; if the link has failed, Agent releases its local state. Rewriting happens before delivery, so delivered text is final. Complete mode uses RewriteResponse; streaming completion uses OnResponse to observe the rewritten aggregate. Subsequent model context, Run results and chat history use rewritten content.

### Conversation context, delivery and Embedding

Both hook Builder and ObserverBuilder expose chainable Optional(), forwarding to service.Builder.Optional(). Hooks default to required; Descriptor.Optional returns the declaration.

Meta adds Session string (json: session,omitempty, session SID for conversation rounds and scheduled tasks), HistoryKey string (history_key,omitempty, Agent history key for conversation rounds), and Persona string (persona,omitempty, the round's persona name, empty for the built-in default prompt).

TurnInput contains Text string (text, user input matching saved history), Speaker string (speaker,omitempty, speaker user string), and Message string (message,omitempty, triggering message handle, empty for buttons without a message). RunInput and RunOutcome add Inputs []TurnInput (inputs,omitempty), in arrival order, empty for runs without user input. RunOutcome also adds Deliveries []Delivery (deliveries,omitempty) and HistoryWritten bool (history_written, always encoded), recording per-segment delivery and history persistence. Delivery contains Text string (text, actually delivered text), Messages []string (messages,omitempty, platform-accepted handles in send order), and Failure *agent.Failure (failure,omitempty, incomplete delivery cause).

llm.Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) directly calls EmbedService at @agent/llm.embed (EmbedServiceName = "llm.embed"). EmbedRequest contains Inputs []string (inputs, at least one) and Model string (model,omitempty, empty selects the Agent's global embedding_model). EmbedResponse contains Vectors [][]float32 (vectors, in input order), Model string (model, actual model configuration name), and InputTokens *int (input_tokens,omitempty, absent when the Provider omits usage, preserving explicit zero). Agent owns input validation. Schema IDs are github.com/AlonaBot/AlonaBot/sdk/llm.EmbedRequest and github.com/AlonaBot/AlonaBot/sdk/llm.EmbedResponse, both at version 1.

## Generic service protocol

```go
service.Discover(ctx, filter service.Filter) ([]service.Descriptor, error)
service.StreamJSON[In, Delta, Out]("plugin_id/service_name")
service.ServeStream(owner, declaration).Handle(
    func(c *sdk.ServiceContext, in In, emit func(Delta) error) (Out, error) { /* ... */ })
declaration.Call(ctx, in, onDelta) (Out, error)
```

Service declarations on the provider may use `/service_name` to bind the authenticated plugin identity. Builder.Reentrant() explicitly allows callback reentry; Builder.Priority(int32) controls order. Access and Permission retain their meanings. Ordinary services retain cycle rejection. Reentrant calls still check the direct caller, permission, depth, deadline and valid Session. The `@agent` allowlist alias resolves to the currently installed Agent identity. `c.Reentrant()` on `*sdk.ServiceContext` returns true when the invocation's ancestor plugin chain already contains the receiving plugin's own ID.

`Builder.Optional()` declares that callers may skip the service after a call-level error; services default to required. `Descriptor.Optional` returns this declaration. Core stores and returns the flag; the caller applies its error policy.

Service calls inherit the parent event's `actor`, `default_target` and `chat_type` through `InvocationContext` (`chat_type = 8`). Use `c.User()`, `c.Session()` and `c.ChatType()` in a Service handler. Without a real inbound event, `c.ChatType()` returns `message.ChatUnspecified`.

Filter has InputSchemaID string, InputSchemaVersion uint32, OutputSchemaID string and OutputSchemaVersion uint32; empty IDs and zero versions independently mean unrestricted. Discovery returns only effective services accessible to the current caller, including valid snapshots that can be woken on demand. Disabled and uninstalled plugins are excluded, and discovery does not wake plugins. Results are ordered by `(priority, plugin_id, route_id)`. Descriptor contains Target, PluginID, RouteID, Priority, Encoding, InputSchemaID/Version, OutputSchemaID/Version, DeltaSchemaID/Version, Reentrant and Optional. Empty delta Schema means an ordinary service. Agent recognizes hook stages through their shared input/output Schema identities.

JSON Schema identities are the full package import path plus `.` plus the named type, at version 1. The generator recognizes JSON, StreamJSON and public Agent wrappers. It supports json.RawMessage as a raw JSON value and time.Time as an RFC3339 date-time string; other custom codec restrictions remain in effect. Tool Arguments receive the additional object requirement at Agent's boundary.

The four capability names are `service_discover`, `service_role_access`, `service_reentrant` and `service_stream`, each at version 1. Core and SDK advertise them through the existing HELLO/HELLO_ACK supported/required/intersection negotiation. The Core runtime checks discovery and streaming requests against the authenticated caller Session's actual intersection. Calls lacking discovery or streaming capability return Unsupported. Plugins declaring role authorization, reentry or streaming fail activation explicitly with Unsupported when the capability is absent. Ordinary Agent/Goal calls preserve lookup errors: missing services return NotFound; an unavailable Agent role preserves the existing Unavailable error.

The transport uses existing bidirectional REQUEST/RESPONSE frames. `core.service.discover` uses ServiceDiscoverRequest/Response. `core.service.stream.call` uses ServiceStreamCallRequest; the initial call stays in flight and the final RESPONSE carries the declared business result and optional error. Providers send ServiceStreamDeltaRequest to `core.service.stream.emit` under their trusted parent. Core assigns the provider stream ID and binds it to the receiver SDK's correlation ID, the authenticated Session and the in-flight parent, then forwards deltas to `sdk.service.stream.delta`. Receiver processing completes before its ACK, so emit supplies backpressure. Sequence starts at zero and increments per successful acknowledgement. Forged IDs, out-of-order sequences and emits after completion return specific errors. Cancellation, deadlines, disconnects, frame limits and in-flight budgets follow the original call chain.

Protocol sources: [service.proto](../contracts/proto/alonabot/v1/service.proto), [route.proto](../contracts/proto/alonabot/v1/route.proto), [invocation.proto](../contracts/proto/alonabot/v1/invocation.proto). ServiceSpec uses reentrant=7, delta_schema_id=8, delta_schema_version=9 and optional=10 (bool). Ordering uses the existing RouteDescriptor.priority. ServiceInvocation.stream_id=7 binds the trusted in-flight call. StreamCall fields target/stream_id/encoding/schema_id/schema_version/payload are numbered 1–6; StreamDelta fields stream_id/sequence/encoding/schema_id/schema_version/payload are numbered 1–6. Core validates Session, parent, identity, access, deadline and sequence. The stream ID correlates calls; Session and parent supply authentication.

## Persistent Goal management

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

## Read inbound references

`message.ReferenceSegment.Snapshot` optionally supplies the original message as a `*message.ForwardItem`: `Chain` contains text and media, while `Source` and `OccurredAt` retain the author and time supplied by the platform. Telegram includes snapshots for replies in the same chat and topic. Platforms without snapshots can query an original message through the current Context's `ReadNodes`, subject to Adapter support.

Core checks snapshot ownership against the current target at inbound-event, node-query, and PreEvent-response boundaries. Snapshot media uses existing incoming-object registration, Session/target-scoped tokens, and `media.Open`. SDK event and PreEvent round trips preserve snapshots; sending a reference encodes its original-message handle and omits the snapshot. Quoted authors remain content sources; the Actor and permissions come from the current call.

`ReadNodes` can return valid nodes together with an error. Process valid contents before reporting specific missing items. The official Agent takes `/ask` questions from arguments and references from the original event, sharing reference expansion with free conversation. Partial reference reads retain the question, valid contents, and missing-content details with paths. Images use the existing vision and image-caption flows.

## Query and check outbound messages by target

Interactive rounds query through their current Handler and send through that Context. Scheduled tasks query and send through root functions using their saved session and instance. Queries apply current session/send admission. Context methods preserve the trusted parent call, Actor and original-target reply permission.

```go
description, err := c.DescribeMessage(c.Session(), sdk.Via(c.Instance()))
if err != nil {
    return err
}
// Use description.Formats, Extensions and Combinations for this round's tools.
status, err := c.CheckMessage(c.Session(), content, sdk.Via(c.Instance()))
if err != nil {
    return err
}
if status == message.SupportUnsupported {
    return errcode.Unsupported.New("message is unsupported")
}
_, err = c.Send(content)
return err
```

Root signatures are `sdk.DescribeMessage(ctx, to, opts...) (*message.OutboundDescription, error)` and `sdk.CheckMessage(ctx, to, content, opts...) (message.SupportStatus, error)`. Options use the existing `sdk.Via(instanceID)`. `to` is a session SID; Via selects the instance. Root functions retain `sdk.Send`'s independent-call permission behavior; interactive replies use Context methods.

`message.StandardFormats()` defines field Schemas and complete `send_message` examples for text, markdown, image, video, voice, file, mention, quote, forward and buttons. Standard part fields are `text/entities`, `content`, `source/caption` (plus `filename/mime` for files), `user_id/display`, `message_ref`, `nodes` and `rows`. SDK results provide the complete Schemas and recursive nodes. Entity offsets and lengths count UTF-16 code units; entity types retain SDK numeric enum values. A forward node selects bot-authored `parts` or a confirmed `message_ref` from the same target/instance. Choice buttons expose only `label`.

Description JSON uses snake_case. Standard formats have version 1. Undeclared formats have status `unknown`; declared `supported`/`unsupported` values are preserved. An older Adapter's existing instance `message.send.TextLimit` is still returned for text/markdown with unknown status. `Sources` uses `https_url`, `media_ref`, `incoming`, `inline_base64` and `platform_file`. Agent presents incoming as attachment and offers local_path under its administrator policy. Missing Sources means unknown source support. Missing TextLimit/ButtonLabelLimit means no declared limit; present limits retain SDK measurement units.

Extensions retain their full declared names, versions, purposes, payload Schemas/examples and AdapterID. Agent wraps a payload example as `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`. Combination rules carry a name, relevant formats, description and complete send example. The optional Adapter interface makes the actual platform decision.

```go
// sdk/adapter
func Extension[T any](name string, version uint32) ExtensionDeclaration
func (d ExtensionDeclaration) Describe(description string, example any) ExtensionDeclaration

type MessageChecker interface {
    CheckMessage(ctx context.Context, to string, chain message.Chain) (message.SupportStatus, *errcode.Error)
}
```

Adapters declare current rules in Descriptor.Formats and Descriptor.Combinations. REGISTER validates extension examples against the same payload Schema. Existing `Extension[T](name, version)` declarations remain valid. Core reads descriptions from the current instance's Session/generation and advertises `sdk/message.check` only for instances implementing MessageChecker.

Checks apply send-equivalent target admission, basic structure and extension Schema validation before querying authorized media metadata. Caller-supplied MediaSource.MIME is rejected. Store checks Session ownership, expiry and full-target Grants, reads uploaded/registered MIME, and preserves MediaRef/Incoming kinds and tokens. Checks do not open media files, fetch content, execute outbound Hooks, issue buttons, create leases or send platform requests. Checker receives buttons before CoreToken issuance. Missing decisive metadata or an absent optional interface returns unknown. A definite rule violation returns unsupported with the concrete error. Permission, cancellation, catalog and RPC errors are preserved. Final Send retains its complete validation and execution chain.

To associate physical receipts with the original parts, use `c.Send(content, sdk.RequireOriginalSegmentIndexes())` or `c.SendTo(to, content, sdk.Via(instance), sdk.RequireOriginalSegmentIndexes())` for interactive sends, and `sdk.Send(ctx, to, content, sdk.Via(instance), sdk.RequireOriginalSegmentIndexes())` for scheduled sends. This option applies only to sends. DescribeMessage, CheckMessage, ReadNodes and platform actions accept only Via; passing this option returns INVALID_ARGUMENT.

With RequireOriginalSegmentIndexes enabled, Core tracks caller-input indexes for both interactive and root sends without a parent call. Core-inserted quotes, mentions and standalone prefixes have no caller source. Changes to existing text retain its source; a threshold-based forward wrapper maps to all wrapped original segments. Every physical result, status and error is preserved. AfterSend, debug observation and reply-decoration bookkeeping continue to receive the actual sent chain and internal platform indexes.

After each BeforeSend response, Core applies existing side-effect-free normalization and validation, then immediately compares the chain. Equal responses and sends without Hooks retain the original-index mapping. The first non-equal rewrite, including a caption-only change, returns FAILED_PRECONDITION with `rich receipt attribution unavailable after BeforeSend rewrite` and a REJECTED receipt, before button issuance, media leases or platform delivery. Later Hooks that would restore the content are not executed. Ordinary Send, SendTo, SendText and Stream retain their existing calling conditions and Hook rewriting behavior. Rich sends requiring attribution to original parts explicitly pass this option.

Before reading a local file that needs user confirmation, call `tool.ConfirmRequired(ctx, operation, summary, effect)` with full paths and target. It runs the existing confirmation flow even under allow; deny takes precedence. A missing trusted interactive Actor fails. The existing 1024-byte summary limit applies and oversized summaries return an error. `tool.Confirm` continues to follow the existing operation policy.

## Named SDK values

Fixed-value SDK fields use named enums: `tool.Info.Policy` uses `tool.Policy` (`PolicyAllow`, `PolicyConfirm`); `command.Position.Mode` uses `command.Mode` (`ModeAuto`, `ModeManual`); `message.CommandInvokedPayload.Result` uses `message.CommandResult`; `message.MessageFormat.Sources` uses `[]message.MediaSourceName`. `packages.Info.Role` and `pluginindex.Plugin.Role` share `manifest.Role`. Manifest declarations use `manifest.MigrationMode` and `manifest.PrepareEffects`; configuration corrections use `configschema.CorrectionReason`, and debug scope and phase use `debugapi.ActionScope` and `debugapi.Phase`. Convert dynamic strings explicitly and use `string(value)` when reading as a string; JSON values stay unchanged. `tool.Default` keeps its existing declaration; `llm.Response.StopReason` remains string to preserve other Provider finish reasons verbatim.

Command menu scope types use `command.MenuScopeType` and `adapter.MenuScopeType`: `MenuDefault`, `MenuChat`, `MenuAdministrators`, and `MenuMember`. Core reserves default-menu writes.

`contracts/manifest.Role`, `contracts/command` (menu mode and scope), and `contracts/message` (command result and media source) own the shared enums. SDK names remain type aliases. Core state uses these same string-backed types; stored and wire values are unchanged. Hook user/assistant constants derive from `llm.Role` while its tool role remains hook-specific.
