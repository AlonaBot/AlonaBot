package adapter

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/oslock"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapteremit"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const botIdentifierBytes = 16

type botCore Bot

// botReceiveError distinguishes an adapter report from a host's cancellation cause.
type botReceiveError struct{ ErrorValue *errcode.Error }

// Error returns the adapter's safe error text.
func (e botReceiveError) Error() string { return e.ErrorValue.Error() }

var _ Core = (*botCore)(nil)

// Emit submits a single event using the batch path.
func (c *botCore) Emit(ctx context.Context, event *message.Event, options ...EmitOption) (bool, error) {
	admissions, err := c.EmitBatch(ctx, []*message.Event{event}, options...)
	if len(admissions) == 0 {
		return false, err
	}
	return admissions[0], err
}

// EmitBatch validates the entire update, dispatches in order and commits after the callbacks succeed.
func (c *botCore) EmitBatch(ctx context.Context, events []*message.Event, options ...EmitOption) ([]bool, error) {
	bot := (*Bot)(c)
	ctx, finish, safe := bot.begin(ctx)
	if safe != nil {
		return nil, safe
	}
	defer finish()

	if len(events) == 0 {
		return nil, errcode.InvalidArgument.New("an adapter update requires at least one event")
	}
	received := make([]*message.Event, len(events))
	for index, event := range events {
		bound, err := bot.event(event)
		if err != nil {
			return nil, adapteremit.EventError(index, err)
		}
		received[index] = bound
	}
	admissions := make([]bool, len(events))
	for index, event := range received {
		if err := ctx.Err(); err != nil {
			return admissions, adapteremit.EventError(index, err)
		}
		if bot.onEvent != nil {
			if err := bot.dispatchEvent(ctx, event); err != nil {
				return admissions, adapteremit.EventError(index, err)
			}
		}
		admissions[index] = true
	}
	if cursor := adapteremit.Cursor(options); cursor != nil {
		return admissions, c.SaveCursor(ctx, cursor)
	}
	return admissions, nil
}

// event validates the adapter envelope and returns a handler-owned event with this bot's identity.
func (b *Bot) event(event *message.Event) (*message.Event, error) {
	account := b.accountID.Load()
	if account == nil {
		return nil, errcode.FailedPrecondition.New("adapter account is still starting")
	}
	received, err := adapteremit.Bind(event, b.adapterID, b.instanceID, *account)
	if err != nil {
		return nil, err
	}
	if received.Actor != nil {
		received.Actor.Permissions = nil
	}

	encoded, err := convert.EventToProto(&received)
	if err != nil {
		return nil, err
	}
	if err := wire.ValidateAdapterEvent(encoded); err != nil {
		return nil, registryValidationError(err)
	}
	if err := b.definitions.ValidateIncoming(encoded); err != nil {
		return nil, registryValidationError(err)
	}

	id := make([]byte, botIdentifierBytes)
	rand.Read(id)
	encoded.EventId = hex.EncodeToString(id)
	encoded.SourceKind = pb.EventSourceKind_EVENT_SOURCE_KIND_ADAPTER
	encoded.Capabilities = b.capabilities
	return convert.EventFromProto(encoded), nil
}

// dispatchEvent converts callback panics into errors so failed callbacks do not advance the cursor.
func (b *Bot) dispatchEvent(ctx context.Context, event *message.Event) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("standalone adapter event callback panicked: %v", value)
		}
	}()
	return b.onEvent(ctx, event)
}

// loadCursor exclusively acquires the instance's cursor before reading its previous value.
// Cleanup releases the lock even if reading the cursor fails.
func (b *Bot) loadCursor() ([]byte, error) {
	// 1. Lock a sibling file so atomic replacement of the cursor preserves exclusion.
	directory := filepath.Dir(b.cursorPath)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, fmt.Errorf("create bot cursor directory: %w", err)
	}
	lock, err := oslock.TryLock(b.cursorPath + ".lock")
	if errors.Is(err, oslock.ErrLocked) {
		return nil, fmt.Errorf("lock bot cursor in %q for adapter %q instance %q: %w: %w", b.directory, b.adapterID, b.instanceID, errcode.AlreadyExists.New("bot cursor is already in use"), err)
	}
	if err != nil {
		return nil, fmt.Errorf("lock bot cursor: %w", err)
	}
	b.cursorLock = lock

	// 2. Read the previous cursor only while holding its lock.
	cursor, err := os.ReadFile(b.cursorPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read bot cursor: %w", err)
	}
	return cursor, nil
}

// SaveCursor persists the new opaque cursor while the instance still accepts updates.
func (c *botCore) SaveCursor(ctx context.Context, cursor []byte) error {
	b := (*Bot)(c)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lifetime.Err() != nil {
		return errcode.FailedPrecondition.New("bot has stopped")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return replaceBotCursor(b.cursorPath, cursor)
}

// replaceBotCursor publishes a complete cursor by replacing the old file from the same directory.
func replaceBotCursor(path string, cursor []byte) (err error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".cursor-*")
	if err != nil {
		return fmt.Errorf("create temporary bot cursor: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(file.Name()))
		}
	}()

	_, err = file.Write(cursor)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("write bot cursor: %w", err)
	}

	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace bot cursor: %w", err)
	}
	return nil
}

// ReportFailure closes delivery and makes safe available as the terminal error.
func (c *botCore) ReportFailure(_ context.Context, safe *errcode.Error) error {
	b := (*Bot)(c)
	b.mu.Lock()
	defer b.mu.Unlock()
	if safe == nil {
		b.cancel(nil)
		return errcode.InvalidArgument.New("adapter receive failure requires an error")
	}
	b.cancel(botReceiveError{ErrorValue: safe})
	return nil
}

// ReadMedia rejects Core media tokens in standalone mode.
func (*botCore) ReadMedia(context.Context, string, uint64, uint32) ([]byte, uint64, bool, error) {
	return nil, 0, false, unsupportedBotMedia()
}

// MediaURL rejects Core media tokens in standalone mode.
func (*botCore) MediaURL(context.Context, string, string) (string, time.Time, error) {
	return "", time.Time{}, unsupportedBotMedia()
}

// unsupportedBotMedia directs the caller to media sources that need no storage service.
func unsupportedBotMedia() *errcode.Error {
	return errcode.Unsupported.New("this media source requires Core; send an HTTPS URL or inline base64 instead")
}
