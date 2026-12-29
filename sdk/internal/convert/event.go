package convert

import (
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// EventFromProto copies a protocol event into handler-owned values. It returns nil for a nil event.
func EventFromProto(e *pb.Event) *message.Event {
	if e == nil {
		return nil
	}

	// 1. Copy common event fields and the optional actor and platform message for this handler.
	out := &message.Event{ID: e.EventId, Type: e.EventType, ChatType: message.ChatType(e.ChatType), Source: message.EventSource(e.SourceKind), OccurredAt: timestamp(e.OccurredAtUnixMs), AdapterID: e.GetAdapterId(), AdapterInstanceID: e.GetAdapterInstanceId(), AccountID: e.GetAccountId(), Session: SessionFromProto(e.Target), Capabilities: CapabilitiesFromProto(e.Capabilities), PlatformPayload: slices.Clone(e.PlatformPayload), SourceEventID: e.GetSourceEventId()}
	out.ChatTitle = e.GetChatTitle()
	if a := e.Actor; a != nil {
		out.Actor = &message.Actor{ExternalUserID: a.ExternalUserId, AdapterInstanceID: a.AdapterInstanceId, DisplayName: a.GetDisplayName(), Locale: a.GetLocale(), Permissions: slices.Clone(a.Permissions)}
	}
	if m := e.Message; m != nil {
		out.Message = &message.PlatformMessage{PlatformMessageID: m.PlatformMessageId, Chain: ChainFromProto(m.Chain, e.Target), MediaGroupID: m.GetMediaGroupId()}
	}

	// 2. Convert the protocol payload to the Go type that the handler receives.
	switch p := e.EventPayload.GetKind().(type) {
	case *pb.EventPayload_MessageCreated:
		out.Payload = &message.CreatedPayload{PlatformMessageID: p.MessageCreated.PlatformMessageId, Chain: ChainFromProto(p.MessageCreated.Chain, e.Target), ToMe: p.MessageCreated.ToMe}
	case *pb.EventPayload_MessageEdited:
		out.Payload = &message.EditedPayload{PlatformMessageID: p.MessageEdited.PlatformMessageId, Chain: ChainFromProto(p.MessageEdited.Chain, e.Target)}
	case *pb.EventPayload_MessageDeleted:
		out.Payload = &message.DeletedPayload{PlatformMessageIDs: slices.Clone(p.MessageDeleted.PlatformMessageIds)}
	case *pb.EventPayload_ButtonClicked:
		v := p.ButtonClicked
		out.Payload = &message.ButtonClickedPayload{ActionID: v.ActionId, ActionSchemaVersion: v.ActionSchemaVersion, Value: v.Value, CallbackID: v.CallbackQueryId, OriginPlatformMessageID: v.GetOriginPlatformMessageId()}
	case *pb.EventPayload_MemberJoined:
		out.Payload = &message.MemberPayload{MemberExternalUserID: p.MemberJoined.MemberExternalUserId}
	case *pb.EventPayload_MemberLeft:
		out.Payload = &message.MemberPayload{MemberExternalUserID: p.MemberLeft.MemberExternalUserId}
	case *pb.EventPayload_ReactionAdded:
		out.Payload = &message.ReactionAddedPayload{PlatformMessageID: p.ReactionAdded.PlatformMessageId, Reaction: p.ReactionAdded.Reaction}
	case *pb.EventPayload_CommandInvoked:
		v := p.CommandInvoked
		out.Payload = &message.CommandInvokedPayload{PluginID: v.PluginId, RouteID: v.RouteId, CommandName: v.CommandName, Result: message.CommandResult(v.Result), DurationMS: v.DurationMs}
	case *pb.EventPayload_Scheduled:
		out.Payload = &message.ScheduledPayload{JobID: p.Scheduled.JobId, RunID: p.Scheduled.RunId, ScheduledAt: timestamp(p.Scheduled.ScheduledAtUnixMs), TaskKey: p.Scheduled.TaskKey}
	case *pb.EventPayload_BotOnline:
		v := p.BotOnline
		out.Payload = &message.BotOnlinePayload{AdapterID: v.AdapterId, AdapterInstanceID: v.AdapterInstanceId, AccountID: v.AccountId, AccountDisplayName: v.GetAccountDisplayName()}
	case *pb.EventPayload_CommandMenuReady:
		v := p.CommandMenuReady
		out.Payload = &message.CommandMenuReadyPayload{AdapterID: v.AdapterId, AdapterInstanceID: v.AdapterInstanceId, AccountID: v.AccountId, ChatID: v.ChatId}
	case *pb.EventPayload_BotOffline:
		v := p.BotOffline
		out.Payload = &message.BotOfflinePayload{AdapterID: v.AdapterId, AdapterInstanceID: v.AdapterInstanceId, AccountID: v.AccountId, Reason: message.OfflineReason(v.Reason), SafeError: ErrorFromProto(v.SafeError)}
	case *pb.EventPayload_AdapterEvent:
		out.Payload = &message.AdapterEventPayload{Version: p.AdapterEvent.Version, PayloadJSON: p.AdapterEvent.PayloadJson}
	}
	return out
}

// EventToProto encodes an adapter event. If present, the SID must match the
// instance and chat type. A nil event returns nil without error. A payload
// stored as a concrete pointer must point to a value.
func EventToProto(e *message.Event) (*pb.Event, error) {
	if e == nil {
		return nil, nil
	}

	// 1. Build the common envelope and bind the target before encoding any message chains.
	out := &pb.Event{EventId: e.ID, EventType: e.Type, ChatType: pb.ChatType(e.ChatType), SourceKind: pb.EventSourceKind(e.Source), OccurredAtUnixMs: milliseconds(e.OccurredAt), AdapterId: optional(e.AdapterID), AdapterInstanceId: optional(e.AdapterInstanceID), AccountId: optional(e.AccountID), Capabilities: CapabilitiesToProto(e.Capabilities), PlatformPayload: slices.Clone(e.PlatformPayload), SourceEventId: optional(e.SourceEventID)}
	out.ChatTitle = optional(e.ChatTitle)
	if e.Session != "" {
		target, err := TargetToProto(e.Session)
		if err != nil {
			return nil, err
		}
		_, chatType, _, _, _ := message.ParseSID(e.Session)
		if target.AdapterInstanceId != e.AdapterInstanceID || chatType != e.ChatType {
			return nil, errcode.InvalidArgument.New("session does not match the event instance or chat type")
		}
		target.AdapterId = e.AdapterID
		target.AccountId = e.AccountID
		out.Target = target
	}

	// 2. Copy actor details and encode the optional platform message using the resolved target.
	if a := e.Actor; a != nil {
		out.Actor = &pb.Actor{ExternalUserId: a.ExternalUserID, AdapterInstanceId: a.AdapterInstanceID, DisplayName: optional(a.DisplayName), Locale: optional(a.Locale), Permissions: slices.Clone(a.Permissions)}
	}
	if m := e.Message; m != nil {
		chain, err := ChainToProto(m.Chain, out.Target)
		if err != nil {
			return nil, err
		}
		out.Message = &pb.PlatformMessage{PlatformMessageId: m.PlatformMessageID, Chain: chain, MediaGroupId: optional(m.MediaGroupID)}
	}

	// 3. Encode the typed payload, using the same target for any payload message chain.
	payload := &pb.EventPayload{}
	switch p := e.Payload.(type) {
	case *message.CreatedPayload:
		chain, err := ChainToProto(p.Chain, out.Target)
		if err != nil {
			return nil, err
		}
		payload.Kind = &pb.EventPayload_MessageCreated{MessageCreated: &pb.MessageCreatedPayload{PlatformMessageId: p.PlatformMessageID, Chain: chain, ToMe: p.ToMe}}
	case *message.EditedPayload:
		chain, err := ChainToProto(p.Chain, out.Target)
		if err != nil {
			return nil, err
		}
		payload.Kind = &pb.EventPayload_MessageEdited{MessageEdited: &pb.MessageEditedPayload{PlatformMessageId: p.PlatformMessageID, Chain: chain}}
	case *message.DeletedPayload:
		payload.Kind = &pb.EventPayload_MessageDeleted{MessageDeleted: &pb.MessageDeletedPayload{PlatformMessageIds: slices.Clone(p.PlatformMessageIDs)}}
	case *message.ButtonClickedPayload:
		payload.Kind = &pb.EventPayload_ButtonClicked{ButtonClicked: &pb.ButtonClickedPayload{ActionId: p.ActionID, ActionSchemaVersion: p.ActionSchemaVersion, Value: p.Value, CallbackQueryId: p.CallbackID, OriginPlatformMessageId: optional(p.OriginPlatformMessageID)}}
	case *message.MemberPayload:
		member := &pb.MemberPayload{MemberExternalUserId: p.MemberExternalUserID}
		if e.Type == "member.joined" {
			payload.Kind = &pb.EventPayload_MemberJoined{MemberJoined: member}
		} else {
			payload.Kind = &pb.EventPayload_MemberLeft{MemberLeft: member}
		}
	case *message.ReactionAddedPayload:
		payload.Kind = &pb.EventPayload_ReactionAdded{ReactionAdded: &pb.ReactionAddedPayload{PlatformMessageId: p.PlatformMessageID, Reaction: p.Reaction}}
	case *message.CommandInvokedPayload:
		payload.Kind = &pb.EventPayload_CommandInvoked{CommandInvoked: &pb.CommandInvokedPayload{PluginId: p.PluginID, RouteId: p.RouteID, CommandName: p.CommandName, Result: string(p.Result), DurationMs: p.DurationMS}}
	case *message.ScheduledPayload:
		payload.Kind = &pb.EventPayload_Scheduled{Scheduled: &pb.ScheduledPayload{JobId: p.JobID, RunId: p.RunID, ScheduledAtUnixMs: milliseconds(p.ScheduledAt), TaskKey: p.TaskKey}}
	case *message.BotOnlinePayload:
		payload.Kind = &pb.EventPayload_BotOnline{BotOnline: &pb.BotOnlinePayload{AdapterId: p.AdapterID, AdapterInstanceId: p.AdapterInstanceID, AccountId: p.AccountID, AccountDisplayName: optional(p.AccountDisplayName)}}
	case *message.CommandMenuReadyPayload:
		payload.Kind = &pb.EventPayload_CommandMenuReady{CommandMenuReady: &pb.CommandMenuReadyPayload{AdapterId: p.AdapterID, AdapterInstanceId: p.AdapterInstanceID, AccountId: p.AccountID, ChatId: p.ChatID}}
	case *message.BotOfflinePayload:
		payload.Kind = &pb.EventPayload_BotOffline{BotOffline: &pb.BotOfflinePayload{AdapterId: p.AdapterID, AdapterInstanceId: p.AdapterInstanceID, AccountId: p.AccountID, Reason: pb.BotOfflineReason(p.Reason), SafeError: ErrorToProto(p.SafeError)}}
	case *message.AdapterEventPayload:
		payload.Kind = &pb.EventPayload_AdapterEvent{AdapterEvent: &pb.AdapterEventPayload{Version: p.Version, PayloadJson: p.PayloadJSON}}
	}
	if e.Payload != nil {
		out.EventPayload = payload
	}
	return out, nil
}

// SendResultFromProto copies the overall status, confirmed messages and operation receipts. A nil result stays nil.
func SendResultFromProto(r *pb.SendResult) *message.SendResult {
	if r == nil {
		return nil
	}
	out := &message.SendResult{Status: message.SendStatus(r.Status), Session: SessionFromProto(r.Target), PlatformMessageIDs: slices.Clone(r.PlatformMessageIds), PrimaryPlatformMessageID: r.GetPrimaryPlatformMessageId(), ProviderAcceptedAt: timestamp(r.GetProviderAcceptedTimeUnixMs()), CapabilitiesUsed: CapabilitiesFromProto(r.CapabilitiesUsed)}
	for _, p := range r.PartResults {
		out.PartResults = append(out.PartResults, message.PartResult{PartIndex: p.PartIndex, SegmentIndexes: slices.Clone(p.SegmentIndexes), Status: message.PartStatus(p.Status), PlatformMessageIDs: slices.Clone(p.PlatformMessageIds), MessageIDsUnavailable: p.MessageIdsUnavailable, Error: ErrorFromProto(p.Error)})
	}
	return out
}

// SendResultToProto encodes an adapter receipt. If supplied, requestTarget provides the platform and account fields omitted by the SID.
func SendResultToProto(r *message.SendResult, requestTarget *pb.Target) (*pb.SendResult, error) {
	if r == nil {
		return nil, nil
	}
	out := &pb.SendResult{Status: pb.SendStatus(r.Status), PlatformMessageIds: slices.Clone(r.PlatformMessageIDs), PrimaryPlatformMessageId: optional(r.PrimaryPlatformMessageID), ProviderAcceptedTimeUnixMs: optional(milliseconds(r.ProviderAcceptedAt)), CapabilitiesUsed: CapabilitiesToProto(r.CapabilitiesUsed)}
	if r.Session != "" {
		target, err := TargetToProto(r.Session)
		if err != nil {
			return nil, err
		}
		if requestTarget != nil {
			target.AdapterId = requestTarget.AdapterId
			target.AccountId = requestTarget.AccountId
		}
		out.Target = target
	}
	for _, p := range r.PartResults {
		out.PartResults = append(out.PartResults, &pb.PartResult{PartIndex: p.PartIndex, SegmentIndexes: slices.Clone(p.SegmentIndexes), Status: pb.PartStatus(p.Status), PlatformMessageIds: slices.Clone(p.PlatformMessageIDs), MessageIdsUnavailable: p.MessageIDsUnavailable, Error: ErrorToProto(p.Error)})
	}
	return out, nil
}
