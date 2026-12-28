// Package event declares typed standard and adapter events for SDK registration.
//
// Use built-in declarations such as [MessageCreated] to attach a plugin
// handler. Define platform extensions with [Chat] for events with a session
// or [Account] for events with no chat target. Both definitions keep the same
// format name and version for registration, delivery, and decoding.
//
// Core accepts [MessageFilter]
// on routes for [MessageCreated], [MessageEdited] and [MessageDeleted]. The
// SDK's OnMessage().Filter builder registers a new-message route.
//
// See [Event list].
//
// [Event list]: https://alonabot.github.io/en/docs/reference/events#events
package event

import (
	"fmt"
	"reflect"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Type describes an event independent of its typed registration methods.
type Type interface {
	Name() string
	Version() uint32
	Check() error
	PayloadType() reflect.Type
	IsAdapter() bool
	eventDeclaration()
}

type definition struct {
	name    string
	payload reflect.Type
	version uint32
	adapter bool
}

// eventDeclaration limits Type implementations to SDK event declarations.
func (e definition) eventDeclaration() {}

// Name returns the complete event name.
//
//	name := event.MessageCreated.Name()
func (e definition) Name() string { return e.name }

// Version returns the adapter extension version, or zero for a standard event.
//
//	version := event.Chat[Receipt]("shop.receipt", 1).Version()
func (e definition) Version() uint32 { return e.version }

// Check validates the event name, version, and payload type for SDK registration.
//
//	err := event.MessageCreated.Check()
func (e definition) Check() error {
	if e.payload == nil {
		return fmt.Errorf("zero EventType")
	}

	if e.adapter {
		if !validate.IsAdapterEventType(e.name) || e.version == 0 || e.payload.Elem().Kind() != reflect.Struct {
			return fmt.Errorf("invalid AdapterEvent %q: expected a valid name, nonzero version and struct payload", e.name)
		}
	} else if !validate.IsEventType(e.name) {
		return fmt.Errorf("unknown event type %q", e.name)
	}
	return nil
}

// PayloadType returns the Go type received by a handler.
//
//	payloadType := event.MessageCreated.PayloadType()
func (e definition) PayloadType() reflect.Type { return e.payload }

// IsAdapter reports whether the declaration describes an adapter extension.
//
//	extension := event.MessageCreated.IsAdapter()
func (e definition) IsAdapter() bool { return e.adapter }

// unavailable marks a callback form that cannot take this event's actual payload.
type unavailable struct{ _ struct{} }

type conversation[P any] struct{ definition }

// Subscribe carries the payload type for use only by SDK registration. Plugins register through On.
func (conversation[P]) Subscribe() (payload P) { return }

type rewriteEvent[P any] struct{ conversation[P] }

// Intercept carries the payload and conversation rewrite shape for use only by SDK registration.
// Plugins register through BeforeEvent.
func (rewriteEvent[P]) Intercept() (payload, rewrite P, observe, account unavailable) { return }

type observeEvent[P any] struct{ definition }

// Intercept carries the payload and observation shape for use only by SDK registration.
// Plugins register through BeforeEvent.
func (observeEvent[P]) Intercept() (payload P, rewrite unavailable, observe P, account unavailable) {
	return
}

type observableConversation[P any] struct {
	conversation[P]
}

// Intercept carries the payload and observation shape for use only by SDK registration.
// Plugins register through BeforeEvent.
func (observableConversation[P]) Intercept() (payload P, rewrite unavailable, observe P, account unavailable) {
	return
}

type accountEvent[P any] struct{ definition }

// SubscribeAccount carries the payload type for use only by SDK registration. Plugins register through OnAccount.
func (accountEvent[P]) SubscribeAccount() (payload P) { return }

type rewriteAccount[P any] struct{ accountEvent[P] }

// Intercept carries the payload and account rewrite shape for use only by SDK registration.
// Plugins register through BeforeEvent.
func (rewriteAccount[P]) Intercept() (payload P, rewrite, observe unavailable, account P) { return }

// standard binds a built-in event name to its payload type.
func standard[P any](name string) definition {
	return definition{name: name, payload: reflect.TypeFor[P]()}
}

// standardRewrite declares a subscribable conversation event with a rewriting Hook.
func standardRewrite[P any](name string) rewriteEvent[P] {
	return rewriteEvent[P]{conversation[P]{standard[P](name)}}
}

const (
	// MessageCreatedName identifies a new message.
	MessageCreatedName = "message.created"
	// MessageEditedName identifies a message edit.
	MessageEditedName = "message.edited"
	// MessageDeletedName identifies a message deletion.
	MessageDeletedName = "message.deleted"
	// ButtonClickedName identifies a signed button click.
	ButtonClickedName = "button.clicked"
	// MemberJoinedName identifies a member joining a chat.
	MemberJoinedName = "member.joined"
	// MemberLeftName identifies a member leaving a chat.
	MemberLeftName = "member.left"
	// ReactionAddedName identifies a reaction added to a message.
	ReactionAddedName = "reaction.added"
)

var (
	// MessageCreated binds a new message to [message.CreatedPayload].
	MessageCreated = standardRewrite[*message.CreatedPayload](MessageCreatedName)
	// MessageEdited binds the edited-message event to [message.EditedPayload]. Only Telegram emits it among the official adapters.
	MessageEdited = standardRewrite[*message.EditedPayload](MessageEditedName)
	// MessageDeleted binds the deletion event to [message.DeletedPayload]. Only OneBot 11 emits it among the official adapters.
	MessageDeleted = observableConversation[*message.DeletedPayload]{conversation[*message.DeletedPayload]{standard[*message.DeletedPayload](MessageDeletedName)}}
	// ButtonClicked binds a signed click to [message.ButtonClickedPayload] for BeforeEvent.
	ButtonClicked = observeEvent[*message.ButtonClickedPayload]{standard[*message.ButtonClickedPayload](ButtonClickedName)}
	// MemberJoined binds the join event to [message.MemberPayload]. Telegram and OneBot 11 emit it.
	MemberJoined = standardRewrite[*message.MemberPayload](MemberJoinedName)
	// MemberLeft binds the departure event to [message.MemberPayload]. Telegram and OneBot 11 emit it.
	MemberLeft = standardRewrite[*message.MemberPayload](MemberLeftName)
	// ReactionAdded binds the new-reaction event to [message.ReactionAddedPayload]. Only Telegram emits it among the official adapters.
	ReactionAdded = standardRewrite[*message.ReactionAddedPayload](ReactionAddedName)
	// BotOnline binds an account coming online to [message.BotOnlinePayload].
	BotOnline = rewriteAccount[*message.BotOnlinePayload]{accountEvent[*message.BotOnlinePayload]{standard[*message.BotOnlinePayload]("bot.online")}}
	// BotOffline binds an account going offline to [message.BotOfflinePayload].
	BotOffline = rewriteAccount[*message.BotOfflinePayload]{accountEvent[*message.BotOfflinePayload]{standard[*message.BotOfflinePayload]("bot.offline")}}
	// CommandInvoked reports the outcome of a command or text match through [message.CommandInvokedPayload].
	// Raw handlers receive every message and do not produce this event.
	CommandInvoked = conversation[*message.CommandInvokedPayload]{standard[*message.CommandInvokedPayload]("command.invoked")}
	// CommandMenuReady reports menu availability through [message.CommandMenuReadyPayload].
	CommandMenuReady = accountEvent[*message.CommandMenuReadyPayload]{standard[*message.CommandMenuReadyPayload]("bot.command_menu_ready")}
)
