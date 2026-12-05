# Query and check outbound messages by target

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

Description JSON uses snake_case. Standard formats have version 1. Undeclared formats have status `unknown`; declared `supported`/`unsupported` values are preserved. An older Adapter's existing instance `message.send.TextLimit` is still returned for text/markdown with unknown status. `Sources` uses `https_url`, `media_ref`, `incoming`, and `inline_base64`. Agent presents incoming as attachment and offers local_path under its administrator policy. Missing Sources means unknown source support. Missing TextLimit/ButtonLabelLimit means no declared limit; present limits retain SDK measurement units. Core may resolve same-account incoming media to `platform_file` for the Adapter during send.

The extension catalog preserves the full name, version, description, payload Schema, payload example and AdapterID. The Agent wraps the example as `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`. Combination descriptions list a rule name, affected formats and a send example. Platforms enforce those rules through `Registry.WithCheck`.

Preflight shares send authorization, chain validation, format policy and extension Schema checks. The media Store checks the source Session, expiry and full target grant. It reads trusted MIME while retaining the original source kind and token. Platform preflight receives buttons before token issuance. It returns `unknown` when decisive metadata is unavailable and `unsupported` when a rule rejects the chain. Preflight is read-only and preserves both status and error details.

After the final BeforeSend rewrite, Core checks the final chain and every media source. When the chain contains buttons or media that needs a lease, Core runs Adapter preflight before issuing tokens or leasing media. A plain text send needs only the platform send RPC.

To associate physical receipts with the original parts, use `c.Send(content, sdk.RequireOriginalSegmentIndexes())` or `c.SendTo(to, content, sdk.Via(instance), sdk.RequireOriginalSegmentIndexes())` for interactive sends, and `sdk.Send(ctx, to, content, sdk.Via(instance), sdk.RequireOriginalSegmentIndexes())` for scheduled sends. This option applies only to sends. DescribeMessage, CheckMessage, ReadNodes and platform actions accept only Via; passing this option returns INVALID_ARGUMENT.

With RequireOriginalSegmentIndexes enabled, Core tracks caller-input indexes for both interactive and root sends without a parent call. Core-inserted quotes, mentions and standalone prefixes have no caller source. Changes to existing text retain its source; a threshold-based forward wrapper maps to all wrapped original segments. Every physical result, status and error is preserved. AfterSend, debug observation and reply-decoration bookkeeping continue to receive the actual sent chain and internal platform indexes.

After each BeforeSend response, Core applies existing side-effect-free normalization and validation, then immediately compares the chain. Equal responses and sends without Hooks retain the original-index mapping. The first non-equal rewrite, including a caption-only change, returns FAILED_PRECONDITION with `rich receipt attribution unavailable after BeforeSend rewrite` and a REJECTED receipt, before button issuance, media leases or platform delivery. Later Hooks that would restore the content are not executed. Ordinary Send, SendTo, SendText and Stream retain their existing calling conditions and Hook rewriting behavior. Rich sends requiring attribution to original parts explicitly pass this option.

Before reading a local file that needs user confirmation, call `tool.ConfirmRequired(ctx, operation, summary, effect)` with full paths and target. It runs the existing confirmation flow even under allow; deny takes precedence. A missing trusted interactive Actor fails. The existing 1024-byte summary limit applies and oversized summaries return an error. `tool.Confirm` continues to follow the existing operation policy.

## Define platform features in a shared package

Plugins and Adapters can import the same typed definitions, keeping names and versions in one place:

```go
var Face = message.DefineExtension[FacePayload]("sample.face", 1)
var Poke = sdk.DefineAdapterEvent[PokePayload]("sample.poke", 1)
var SetMute = action.Define[MuteParams, MuteResult]("sample.set_mute", 1, action.ScopeChat)
var Mute = sdk.DefinePermission("sample.mute").Implies(sdk.ChatAdmin)

// Plugin sends, subscriptions and calls reference the definitions.
content := Face.Segment(FacePayload{ID: 1})
subscription := Poke.Subscription()
result, err := SetMute.Call(c, to, MuteParams{}, sdk.Via(instance))
```

Extensions expose name/version through `Key`, accept a typed example through `Describe`, return payload Schema and metadata through `Descriptor`, and check segment identity before `Decode`. Standard constants such as `message.StandardText.Key()` provide version identities. Event definitions register through `Registry.Events`, construct events through `New(base, payload)`, and check name/version in `Decode`. Permission definitions set display keys with `LabelKey`, export declarations through `Declaration`, and provide `Permission` and `Names` for plugin permission checks.

Action definitions expose `Declaration`, `EncodeParams`, `DecodeParams`, `EncodeResult` and `DecodeResult`. Scopes are `action.ScopeChat` and `action.ScopeAccount`. `Call` returns `Result.Value`, complete `Result.Raw` and a safe error together; decoding failures retain Raw. `CallRaw` returns the original result. `action.Value` constructs a typed result; `action.FromRaw` retains and decodes original JSON. Adapter dispatch gives nonempty Raw priority.

## Native extension resources

Extension formats and Adapter events can directly contain `message.MediaSource`, `ReferenceSegment`, `ButtonsSegment`, and `Chain`. Schema inference annotates those nodes with `x-alonabot-resource`, such as `{"type":"media","version":1}`. Arrays, maps, and pointers keep their native shape; nullable resources retain `null`. Core and SDK share compilation, exact numeric validation, and resource location from that definition Schema.

```go
type MediaCard struct {
    Title string              `json:"title"`
    Image message.MediaSource `json:"image"`
}
var ImageCard = message.DefineExtension[MediaCard]("sample.image_card", 1)
var MediaReceived = sdk.DefineAdapterEvent[MediaCard]("sample.media_received", 1)
```

Send typed content through `ImageCard.Segment(card)`. Given a `message.MessageFormat` from the instance's extension catalog, `message.FromFormat(format, rawJSON)` constructs the same segment. Use native JSON from `json.Marshal(card)`, retaining media field names such as `MediaRef`, `Incoming`, and `MIME`. Chain JSON is an array of segments with `type` and `value`, for example `[{"type":"text","value":{"Text":"hello","Format":0,"Entities":null}}]`. `message.StandardFormats()` continues to provide the existing Agent tool shapes and source options.

Resource location follows only `properties`, `items`, `additionalProperties`, and local `$ref` until a resource node. That resource's model owns its contents. Registration rejects `oneOf`, `anyOf`, and `allOf` outside resources; the chain processor handles its segment union and nested extensions. Changes to a definition's shape require a new version.

Send, Edit, and CheckMessage process resources against the target instance's frozen definitions. After each BeforeSend response and before final side effects, Core completes references, checks structure and format/source policies, authorizes every media source with trusted MIME, and runs read-only combination preflight when needed. Actual sends and edits then issue buttons and prepare media leases. Failure or cancellation releases acquired leases. The Adapter receives prepared sources and button tokens in the same native JSON. Public Sources describe caller-accessible sources; a `platform_file` resolved by Core for this operation retains its existing authorization.

An edit body must contain exactly one text or declared extension segment, with optional existing buttons. Original message-ID, instance edit-capability, and reply-decoration conditions for text edits remain in effect. After validation and preparation, Core calls `Editor.Edit` once and preserves both the platform receipt and error.

The protocol version is **2.0**. Build Core, plugins, Adapters, Agent, and WebUI from matching SDK sources when upgrading. An authenticated peer using an older major receives `FAILED_PRECONDITION: protocol major version mismatch`. The Protobuf package path `alonabot/v1` and existing payload `schemaVersion=1` stay unchanged.

## Register the Adapter implementation

```go
func (*platform) Registry() *adapter.Registry[*instance] {
    return adapter.NewRegistry[*instance]("sample").
        Messages(adapter.Handle(Face, (*instance).SendFace)).
        Actions(adapter.HandleAction(SetMute, (*instance).SetMute)).
        Events(Poke).
        Permissions(Mute).
        Support(message.StandardImage.Key(), adapter.FormatPolicy{
            Sources: []message.MediaSourceName{message.SourceHTTPSURL},
        })
}
```

`Adapter[I].Start` returns the concrete account instance `I`. `Instance` provides `Account` and `Stop`. Implement `TextSender`, `MentionSender`, the media Senders or `ForwardSender` according to platform support. The default routes independent segments in order. `ChainSender` takes the complete chain and uses `Receipt` to retain input segment indexes for each physical operation. Enable Markdown with `Support` and `TextSender`. Enable quotes and buttons with `Support` and `ChainSender`. Publish combination descriptions with `WithCombinations`, apply them in read-only `WithCheck`, and add platform capabilities with `WithCapabilities`. Built-in capabilities must match the method set and version 1. Text and Markdown use their own explicit limits. Markdown is rendered into text with entities after its format policy passes. Declare HTTP routes through the optional `HTTPProvider.HTTP()` method.

`sdk.RunAdapter` freezes one snapshot at each startup and calls `Descriptor.Validate()` before the handshake. Registration, action discovery and dispatch share that snapshot for the Session. Extension payloads pass the frozen Schema before they are decoded to Go values and dispatched to the platform. Restarting reads the registry again. The build entry point `New()` returns an implementation of `adapter.Adapter[I]`.

Adapters can construct standard events with `adapter.MessageCreated`, `MessageEdited`, `MessageDeleted`, `MemberJoined`, `MemberLeft`, `ReactionAdded` and `ButtonClicked`, passing a base event and typed payload. The base event supplies source, session and associated-message fields.

Use `adapter.NewReceipt(to, instanceID)` for one logical send. After each physical operation, `Add(part)` assigns a consecutive PartIndex and retains SegmentIndexes, every platform ID, the unavailable-ID flag and the error. After the first failure, call `MarkNotAttempted(groups...)` with the remaining operations' segment-index groups. `Result(acceptedAt, capabilitiesUsed)` retains every physical receipt: all accepted yields accepted; some accepted yields partial; none accepted with an unknown yields unknown; otherwise rejected. The first accepted message ID is primary; the first operation error accompanies the result.
