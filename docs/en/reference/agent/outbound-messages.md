# Query and check outbound messages by target

Interactive rounds query through their current Handler and send through that Context. Scheduled tasks query and send through package-level functions using their saved session and instance. Queries apply current session/send admission. Context methods preserve the trusted parent call, Actor and original-target reply permission.

```go
description, err := c.DescribeMessage(c.Session(), send.Via(c.Instance()))
if err != nil {
    return err
}
// Use description.Formats, Extensions and Combinations for this round's tools.
status, err := c.CheckMessage(c.Session(), content, send.Via(c.Instance()))
if err != nil {
    return err
}
if status == message.SupportUnsupported {
    return errcode.Unsupported.New("message is unsupported")
}
_, err = c.Send(content)
return err
```

Package-level signatures are `send.DescribeMessage(ctx, to, opts...) (*message.OutboundDescription, error)` and `send.CheckMessage(ctx, to, content, opts...) (message.SupportStatus, error)`. Options use the existing `send.Via(instanceID)`. `to` is a session SID; Via selects the instance. Package-level functions retain `send.Send`'s independent-call permission behavior; interactive replies use Context methods.

`message.StandardFormats()` defines field Schemas and complete `send_message` examples for text, markdown, image, video, voice, file, mention, quote, forward and buttons. Standard part fields are `text/entities`, `content`, `source/caption` (plus `filename/mime` for files), `user_id/display`, `message_ref`, `nodes` and `rows`. SDK results provide the complete Schemas and recursive nodes. Entity offsets and lengths count UTF-16 code units; entity types retain SDK numeric enum values. A forward node selects bot-authored `parts` or a confirmed `message_ref` from the same target/instance. Choice buttons expose only `label`.

Description JSON uses snake_case. Standard formats have version 1. Undeclared formats have status `unknown`; declared `supported`/`unsupported` values are preserved. An older Adapter's existing instance `message.send.TextLimit` is still returned for text/markdown with unknown status. `Sources` uses `https_url`, `media_ref`, `incoming`, and `inline_base64`. Agent presents incoming as attachment and offers local_path under its administrator policy. Missing Sources means unknown source support. Missing TextLimit/ButtonLabelLimit means no declared limit; present limits retain SDK measurement units. Core may resolve same-account incoming media to `platform_file` for the Adapter during send.

The extension catalog preserves the full name, version, description, payload Schema, payload example and AdapterID. The Agent wraps the example as `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`. Combination descriptions list a rule name, affected formats and a send example. Platforms enforce those rules through `Registry.WithCheck`.

Preflight shares send authorization, chain validation, format policy and extension Schema checks. The media Store checks the source Session, expiry and full target grant. It replaces MIME and Incoming size, expiry and readability from its stored snapshot while retaining the original source kind and authorization token. Known unreadable Incoming sources are rejected before cross-instance retrieval; same-instance platform-file reuse remains available. Platform preflight receives buttons with CoreToken cleared before issuance. It returns `unknown` when decisive metadata is unavailable and `unsupported` when a rule rejects the chain. Preflight is read-only and preserves both status and error details.

Ordinary BeforeSend Hooks receive rendered rich text with reply prefixes already applied. Core clears external `core_markdown` values after every Hook and restores generic Markdown attribution only for equal round trips or uniquely matching original text. After rewriting text, a Hook can return explicit `message.Markdown(...)` for Core to render under Markdown policy. Native `Text.Format` continues to select platform-parsed Markdown. Send and Edit check final instance formats and limits after the last BeforeSend rewrite; Send also checks every media source. When the chain contains buttons or media that needs a lease, Core runs Adapter preflight before issuing tokens or leasing media. A plain text send needs only the platform send RPC.

To associate physical receipts with the original parts, use `c.Send(content, send.RequireOriginalSegmentIndexes())` or `c.SendTo(to, content, send.Via(instance), send.RequireOriginalSegmentIndexes())` for interactive sends, and `send.Send(ctx, to, content, send.Via(instance), send.RequireOriginalSegmentIndexes())` for scheduled sends. This option applies only to sends. DescribeMessage, CheckMessage, ReadNodes and platform actions accept only Via; passing this option returns INVALID_ARGUMENT.

With RequireOriginalSegmentIndexes enabled, Core tracks caller-input indexes for both interactive and package-level sends without a parent call. Core-inserted quotes, mentions and standalone prefixes have no caller source. Changes to existing text retain its source; a threshold-based forward wrapper maps to all wrapped original segments. Every physical result, status and error is preserved. AfterSend, debug observation and reply-decoration bookkeeping continue to receive the actual sent chain and internal platform indexes.

After each BeforeSend response, Core applies existing side-effect-free normalization and validation, then immediately compares the chain. Equal responses and sends without Hooks retain the original-index mapping. The first non-equal rewrite, including a caption-only change, returns FAILED_PRECONDITION with `rich receipt attribution unavailable after BeforeSend rewrite` and a REJECTED receipt, before button issuance, media leases or platform delivery. Later Hooks that would restore the content are not executed. Ordinary Send, SendTo, SendText and Stream retain their existing calling conditions and Hook rewriting behavior. Rich sends requiring attribution to original parts explicitly pass this option.

Before reading a local file that needs user confirmation, call `tool.ConfirmRequired(ctx, operation, summary, effect)` with full paths and target. It runs the existing confirmation flow even under allow; deny takes precedence. A missing trusted interactive Actor fails. The existing 1024-byte summary limit applies and oversized summaries return an error. `tool.Confirm` continues to follow the existing operation policy.

## Define platform features in a shared package

Plugins and Adapters can import the same typed definitions, keeping names and versions in one place:

```go
package sampleapi

import (
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/action"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// FacePayload holds the platform face ID.
type FacePayload struct {
	ID int `json:"id"`
}

// PokePayload holds the platform user receiving the interaction.
type PokePayload struct {
	UserID string `json:"user_id"`
}

// MuteParams selects a platform user and mute state.
type MuteParams struct {
	UserID string `json:"user_id"`
	Muted  bool   `json:"muted"`
}

// MuteResult holds the mute state returned by the platform.
type MuteResult struct {
	Muted bool `json:"muted"`
}

// Face binds the shared face format and its display example.
var Face = message.DefineExtension[FacePayload]("sample.face", 1).
	Describe("Platform face by ID", FacePayload{ID: 1})

// Poke binds the shared interaction event.
var Poke = event.Define[PokePayload]("sample.poke", 1)

// SetMute binds the chat-scoped mute action.
var SetMute = action.Define[MuteParams, MuteResult]("sample.set_mute", 1, action.ScopeChat)

// Mute declares the platform mute permission and its implications.
var Mute = permission.Define("sample.mute").Implies(permission.ChatAdmin)
```

The Adapter binds shared definitions to its account methods in `Registry[I]`, freezing the identity, description, example and Schema for registration. In this example, `platform` implements `adapter.Adapter[*Instance]`; `Instance` implements account lifecycle plus `SendFace(context.Context, string, sampleapi.FacePayload) (*message.SendResult, *errcode.Error)` and `SetMute(context.Context, string, sampleapi.MuteParams) (*adapter.ActionResult[sampleapi.MuteResult], *errcode.Error)`:

```go
package sampleadapter

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

// Registry binds shared definitions to account instance methods.
func (*platform) Registry() *adapter.Registry[*Instance] {
	return adapter.NewRegistry[*Instance]("sample").
		Messages(adapter.Handle(sampleapi.Face, (*Instance).SendFace)).
		Events(sampleapi.Poke).
		Actions(adapter.HandleAction(sampleapi.SetMute, (*Instance).SetMute)).
		Permissions(sampleapi.Mute)
}

```

The plugin sends through the same `sampleapi.Face`:

```go
package sampleplugin

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk"
)

// sendFace sends through the definition registered by the Adapter.
func sendFace(c *sdk.EventContext) error {
	_, err := c.Send(sampleapi.Face.Segment(sampleapi.FacePayload{ID: 1}))
	return err
}
```

Extensions expose name/version through `Key`, immediately encode and retain a typed example as a JSON snapshot with its original error through `Describe`, return payload Schema, metadata and independent example bytes through `Descriptor`, and check segment identity before `Decode`. Later changes to slices, maps or pointers in the input, or to returned example bytes, leave the stored snapshot unchanged. Calling `Describe` again replaces the snapshot and error in that definition copy. Standard constants such as `message.StandardText.Key()` provide version identities. Event definitions register through `Declaration`, construct events through `New(base, payload)`, and check name/version in `Decode`. Permission definitions set display keys with `LabelKey`, export declarations through `Declaration`, and provide `Permission` and `Names` for plugin permission checks.

Action definitions expose `Declaration`, `EncodeParams`, `DecodeParams`, `EncodeResult` and `DecodeResult`. Scopes are `action.ScopeChat` and `action.ScopeAccount`. `Call` preserves the complete `Result.Raw` alongside any safe error and stores the decoded value in `Result.Value`. If decoding fails, it returns the original JSON with the decoding error. `CallRaw` returns the original JSON and the call error. `action.Value` constructs a typed result; `action.FromRaw` retains and decodes original JSON. Methods bound through `adapter.HandleAction` return `adapter.ActionResult`: set `Raw` when platform JSON is available, or set `Value` for the binding to encode.

## Native extension resources

Extension formats and Adapter events can directly contain `message.MediaSource`, `ReferenceSegment`, `ButtonsSegment`, and `Chain`. Schema inference annotates those nodes with `x-alonabot-resource`, such as `{"type":"media","version":1}`. Arrays, maps, and pointers keep their native shape; nullable resources retain `null`. Core and SDK share compilation, exact numeric validation, and resource location from that definition Schema.

```go
type MediaCard struct {
    Title string              `json:"title"`
    Image message.MediaSource `json:"image"`
}
var ImageCard = message.DefineExtension[MediaCard]("sample.image_card", 1)
var MediaReceived = event.Define[MediaCard]("sample.media_received", 1)
```

Send typed content through `ImageCard.Segment(card)`. Given a `message.MessageFormat` from the instance's extension catalog, `message.FromFormat(format, rawJSON)` constructs the same segment. Use native JSON from `json.Marshal(card)`, retaining media field names such as `MediaRef`, `Incoming`, and `MIME`. Chain JSON is an array of segments with `type` and `value`, for example `[{"type":"text","value":{"Text":"hello","Format":0,"Entities":null}}]`. `message.StandardFormats()` continues to provide the existing Agent tool shapes and source options.

Resource location follows `properties`, `items`, `prefixItems`, `additionalProperties`, and local JSON Pointer `$ref` until a resource node. That resource's model owns its contents. Matching resource declarations at one payload position merge into a single visitor call; conflicting declarations report their locations during compilation. Registration rejects static references that cycle at the same payload position. Restrictions on anchor references, dynamic references, and nested schema IDs apply only to resources and paths leading to them; ordinary branches retain the reference syntax and dynamic scope accepted by the shared resolver. Registration rejects `oneOf`, `anyOf`, and `allOf` outside resources; the chain processor handles its segment union and nested extensions. Changes to a definition's shape require a new version.

Send, Edit, and CheckMessage process resources against the target instance's frozen definitions. After each BeforeSend response and before final side effects, Core completes references, checks structure and format/source policies, authorizes every media source with trusted MIME, and runs read-only combination preflight when needed. Actual sends and edits then issue buttons and prepare media leases. Failure or cancellation releases acquired leases. The Adapter receives prepared sources and button tokens in the same native JSON. Public Sources describe caller-accessible sources; a `platform_file` resolved by Core for this operation retains its existing authorization.

An edit body must contain exactly one text or declared extension segment, with optional existing buttons. Original message-ID, instance edit-capability, and reply-decoration conditions for text edits remain in effect. After validation and preparation, Core calls `Editor.Edit` once and preserves both the platform receipt and error.

The protocol version is **2.0**. Build Core, plugins, Adapters, Agent, and WebUI from matching SDK sources when upgrading. An authenticated peer using an older major receives `FAILED_PRECONDITION: protocol major version mismatch`. The Protobuf package path `alonabot/v1` and existing payload `schemaVersion=1` stay unchanged.


## Register Adapter implementations

`Adapter[I].Registry()` returns `Registry[I]`, and `Start` returns that instance type. Instances implement standard Senders; `ChainSender` handles complete chains. Enable Markdown explicitly with `Support(message.StandardMarkdown.Key(), policy)` and implement `TextSender`. Quotes and buttons also require `ChainSender`. `Support` accepts version 1 standard format keys; unknown names or versions fail during freezing. Use `WithCombinations` for descriptions, `WithCheck` for read-only checks, and implement `adapter.HTTPRegistrar` to declare hosted routes with `web.Register` at each Session startup.

`I` may be an interface; freezing uses its static method set. `CommandSynchronizer` and `CommandMenuController` share the `commands.sync` capability name. Discovery, menu configuration and direct RPCs each require the frozen eligibility of the corresponding interface.

`ChainSender` fills `SendResult.PartResults` itself. `SegmentIndexes` uses zero-based top-level indexes into the chain received by that call. List all indexes when one physical operation consumes the entire chain; group split sends by their actual operations. Core uses accepted parts associated with the primary message ID to identify delivered reply prefixes and mentions for restoration on later edits. Strict original-segment receipts also remap only the indexes provided by the Adapter. Returning only top-level IDs or omitting relevant part details preserves the overall receipt while leaving the corresponding reply-edit decorations and original-segment associations absent. SDK dispatch supplies top-level segment mappings for independent Senders.

Each Session freezes declarations and dispatch before the runtime lock or business preparation, aggregating errors through `Descriptor.Validate()`. Registration, operation discovery and dispatch share this snapshot; extra dynamic methods on production instances leave frozen capabilities unchanged. Bind shared extensions with `adapter.Handle`; standalone declaration conversion remains available through `adapter.ExtensionFrom`. Invalid declarations complete only the authentication handshake, then report the REGISTER phase and typed error code through the existing `SESSION_ERROR` path. Events are unique by name; extensions and actions are unique by name and version. Duplicates retain `ALREADY_EXISTS`. The Adapter keeps complete aggregated causes locally while Core receives the safe message `invalid adapter descriptor`. This path ends before the runtime lock, configuration preparation, HTTP listening, configuration snapshots or PREPARED. Extension, event and action payload Schemas reject `oneOf`, `anyOf` and `allOf` outside resource nodes.

Adapters can construct standard events with `adapter.MessageCreated`, `MessageEdited`, `MessageDeleted`, `MemberJoined`, `MemberLeft`, `ReactionAdded` and `ButtonClicked`, passing a base event and typed payload. The base event supplies source, session and associated-message fields.

Use `adapter.NewReceipt(to, instanceID)` for one logical send. After each physical operation, `Add(part)` assigns a consecutive PartIndex and copies SegmentIndexes and PlatformMessageIDs as a snapshot at recording time. Callers can reuse those input buffers; the Error object, unavailable-ID flag and other fields retain their existing semantics. If a failure stops execution, call `MarkNotAttempted(groups...)` with the remaining operations' segment-index groups. `Result(acceptedAt, capabilitiesUsed)` retains every physical receipt: all accepted yields accepted; some accepted yields partial; none accepted with an unknown yields unknown; otherwise rejected. The logical result deduplicates accepted message IDs in first-occurrence order, with the first as primary. A markup update to the same message keeps its separate physical receipt, and album IDs keep their order. The first operation error accompanies the result. When an independent Sender returns partial with confirmed IDs and no physical details, an unknown part retains those IDs, the original error and segment attribution. The logical result preserves the Sender primary ID and marks remaining segments not_attempted. Cancellation or deadline expiry is checked before every physical send, preserving all receipts already obtained.
