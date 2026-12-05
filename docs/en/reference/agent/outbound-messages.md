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

Description JSON uses snake_case. Standard formats have version 1. Undeclared formats have status `unknown`; declared `supported`/`unsupported` values are preserved. An older Adapter's existing instance `message.send.TextLimit` is still returned for text/markdown with unknown status. `Sources` uses `https_url`, `media_ref`, `incoming`, `inline_base64` and `platform_file`. Agent presents incoming as attachment and offers local_path under its administrator policy. Missing Sources means unknown source support. Missing TextLimit/ButtonLabelLimit means no declared limit; present limits retain SDK measurement units.

Extensions retain their full declared names, versions, purposes, payload Schemas/examples and AdapterID. Agent wraps a payload example as `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`. Combination rules carry a name, relevant formats, description and complete send example. The optional Adapter interface makes the actual platform decision.

```go
// sdk/adapter
func Extension[T any](name string, version uint32) ExtensionDeclaration
func ExtensionFrom[T any](definition message.ExtensionDefinition[T]) ExtensionDeclaration
func (d ExtensionDeclaration) Describe(description string, example any) ExtensionDeclaration

type MessageChecker interface {
    CheckMessage(ctx context.Context, to string, chain message.Chain) (message.SupportStatus, *errcode.Error)
}
```

Adapters declare current rules in Descriptor.Formats and Descriptor.Combinations. REGISTER validates extension examples against the same payload Schema. Existing `Extension[T](name, version)` declarations remain valid. Core reads descriptions from the current instance's Session/generation and advertises `sdk/message.check` only for instances implementing MessageChecker.

Checks apply send-equivalent target admission, basic structure and extension Schema validation before querying authorized media metadata. Caller-supplied MediaSource.MIME is rejected. Store checks Session ownership, expiry and full-target Grants, reads uploaded/registered MIME, and preserves MediaRef/Incoming kinds and tokens. Checks do not open media files, fetch content, execute outbound Hooks, issue buttons, create leases or send platform requests. Checker receives buttons before CoreToken issuance. Missing decisive metadata or an absent optional interface returns unknown. A definite rule violation returns unsupported with the concrete error. Permission, cancellation, catalog and RPC errors are preserved. Final Send retains its complete validation and execution chain.

To associate physical receipts with the original parts, use `c.Send(content, send.RequireOriginalSegmentIndexes())` or `c.SendTo(to, content, send.Via(instance), send.RequireOriginalSegmentIndexes())` for interactive sends, and `send.Send(ctx, to, content, send.Via(instance), send.RequireOriginalSegmentIndexes())` for scheduled sends. This option applies only to sends. DescribeMessage, CheckMessage, ReadNodes and platform actions accept only Via; passing this option returns INVALID_ARGUMENT.

With RequireOriginalSegmentIndexes enabled, Core tracks caller-input indexes for both interactive and package-level sends without a parent call. Core-inserted quotes, mentions and standalone prefixes have no caller source. Changes to existing text retain its source; a threshold-based forward wrapper maps to all wrapped original segments. Every physical result, status and error is preserved. AfterSend, debug observation and reply-decoration bookkeeping continue to receive the actual sent chain and internal platform indexes.

After each BeforeSend response, Core applies existing side-effect-free normalization and validation, then immediately compares the chain. Equal responses and sends without Hooks retain the original-index mapping. The first non-equal rewrite, including a caption-only change, returns FAILED_PRECONDITION with `rich receipt attribution unavailable after BeforeSend rewrite` and a REJECTED receipt, before button issuance, media leases or platform delivery. Later Hooks that would restore the content are not executed. Ordinary Send, SendTo, SendText and Stream retain their existing calling conditions and Hook rewriting behavior. Rich sends requiring attribution to original parts explicitly pass this option.

Before reading a local file that needs user confirmation, call `tool.ConfirmRequired(ctx, operation, summary, effect)` with full paths and target. It runs the existing confirmation flow even under allow; deny takes precedence. A missing trusted interactive Actor fails. The existing 1024-byte summary limit applies and oversized summaries return an error. `tool.Confirm` continues to follow the existing operation policy.

## Define platform features in a shared package

Plugins and Adapters can import the same typed definitions, keeping names and versions in one place:

```go
package sampleapi

import (
	"github.com/AlonaBot/AlonaBot/sdk"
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
var Poke = sdk.DefineAdapterEvent[PokePayload]("sample.poke", 1)

// SetMute binds the chat-scoped mute action.
var SetMute = action.Define[MuteParams, MuteResult]("sample.set_mute", 1, action.ScopeChat)

// Mute declares the platform mute permission and its implications.
var Mute = sdk.DefinePermission("sample.mute").Implies(permission.ChatAdmin)
```

The Adapter projects the shared definition into `Descriptor.Extensions`, registering its identity together with its description, example and Schema:

```go
package sampleadapter

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

// descriptor returns the shared platform declarations.
func descriptor() *adapter.Descriptor {
	return &adapter.Descriptor{
		AdapterID:   "sample",
		Extensions:  []adapter.ExtensionDeclaration{adapter.ExtensionFrom(sampleapi.Face)},
		Events:      []adapter.EventDeclaration{sampleapi.Poke.Declaration()},
		Actions:     []adapter.ActionDeclaration{sampleapi.SetMute.Declaration()},
		Permissions: []adapter.PermissionDeclaration{sampleapi.Mute.Declaration()},
	}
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

Action definitions expose `Declaration`, `EncodeParams`, `DecodeParams`, `EncodeResult` and `DecodeResult`. Scopes are `action.ScopeChat` and `action.ScopeAccount`. `Call` preserves the complete `Result.Raw` alongside any safe error and stores the decoded value in `Result.Value`. If decoding fails, it returns the original JSON with the decoding error. `CallRaw` returns the original JSON and the call error. `action.Value` constructs a typed result; `action.FromRaw` retains and decodes original JSON. When implementing `adapter.ActionExecutor`, return the platform JSON directly when available, or encode the typed value with `EncodeResult`.

The current runtime still uses `Descriptor` and existing instance interfaces. To upgrade shared definitions, populate descriptor fields with event/action/permission `Declaration()` values and migrate plugin calls to the methods above. Register extensions with `adapter.ExtensionFrom(sharedDefinition)` to reuse the shared name, version, Schema, description, example and original errors. The existing `adapter.Extension[T](name, version)` entry remains available. `RunAdapter` calls `Descriptor.Validate()` before business preparation, collecting duplicate, ownership, Schema and example errors. Invalid declarations complete only the authentication handshake, then report the REGISTER phase and typed error code through the existing `SESSION_ERROR` path. Events are unique by name; extensions and actions are unique by name and version. Duplicates retain `ALREADY_EXISTS`. The Adapter keeps complete aggregated causes locally while Core receives the safe message `invalid adapter descriptor`. This path ends before the runtime lock, configuration preparation, HTTP listening, configuration snapshots or PREPARED. Extension, event and action payload Schemas reject `oneOf`, `anyOf` and `allOf` outside resource nodes.

Adapters can construct standard events with `adapter.MessageCreated`, `MessageEdited`, `MessageDeleted`, `MemberJoined`, `MemberLeft`, `ReactionAdded` and `ButtonClicked`, passing a base event and typed payload. The base event supplies source, session and associated-message fields.

Use `adapter.NewReceipt(to, instanceID)` for one logical send. After each physical operation, `Add(part)` assigns a consecutive PartIndex and copies SegmentIndexes and PlatformMessageIDs as a snapshot at recording time. Callers can reuse those input buffers; the Error object, unavailable-ID flag and other fields retain their existing semantics. If a failure stops execution, call `MarkNotAttempted(groups...)` with the remaining operations' segment-index groups. `Result(acceptedAt, capabilitiesUsed)` retains every physical receipt: all accepted yields accepted; some accepted yields partial; none accepted with an unknown yields unknown; otherwise rejected. The logical result deduplicates accepted message IDs in first-occurrence order, with the first as primary. A markup update to the same message keeps its separate physical receipt, and album IDs keep their order. The first operation error accompanies the result.
