// Package adapter defines platform integration interfaces for adapters and standalone bots.
//
// [Adapter] creates account instances, [Registry] freezes declarations and dispatch,
// and [PlatformFileReader] provides optional access to platform files.
// [Editor] supports optional message editing, [CommandSynchronizer] synchronizes command menus,
// and [Registry.WithCheck] registers read-only checks for message combinations.
// [Core] delivers events and cursors to the host and reads outbound media.
// Instance configuration is supplied at startup. sdk.RunAdapter connects to a
// Core Session and [NewBot] runs an account directly in the host process.
// [HTTPRegistrar] declares component HTTP routes for either mode.
//
// See [Adapter and Instance interfaces].
//
// [Adapter and Instance interfaces]: https://alonabot.github.io/en/docs/develop/adapter#adapter-and-instance-interfaces
package adapter

import (
	"context"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

// Account contains the account identity verified by the platform.
type Account struct {
	ID          string
	DisplayName string // Empty when the platform supplies no display name.
	Username    string // Addressable username, if the platform supplies one.
}

// StartRequest carries the settings and receive position for one account.
//
//	var account struct{ Token string }
//	if err := req.Config.Bind(&account); err != nil {
//		return nil, err
//	}
//
// InstanceID is the name from the configuration, such as "work".
// [Account.ID] comes from the platform.
//
// Use Config to read this account's declared settings. It does not
// read the adapter plugin's configuration or apply a chat's Profile overrides.
// Use ConfigJSON only if you need a key that the schema does not declare.
// Both can contain credentials. Do not log them.
//
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
type StartRequest struct {
	InstanceID string

	// ConfigJSON contains the full account JSON, including undeclared keys.
	// Editing these bytes does not change Config.
	ConfigJSON []byte

	// Cursor records where to resume reading events.
	// If it is empty, there is no saved position.
	Cursor []byte

	// Config reads this account's declared fields as they were at startup.
	// If there is no account schema, it has no fields to read.
	Config config.Config
}

// Core connects one adapter instance to its host.
//
//	accepted, err := core.Deliver(ctx, incoming, cursor)
//
// Use the client passed to Adapter.Start. Keep processing on a nil error even
// when accepted is false, since Core has already advanced the receive cursor.
type Core interface {
	// Deliver submits an event and its cursor. Set the event's adapter, instance
	// and account IDs to the values for this instance. If the event has a SID,
	// it must identify this instance and match the event's ChatType. If Actor
	// is present, its AdapterInstanceID must match too. An identity mismatch
	// returns [errcode.InvalidArgument].
	//
	// A Core Session stores the cursor before queueing. If err is nil and
	// accepted is false, the queue was full and the cursor was saved. Do not
	// replay the dropped event. A standalone Bot fills omitted identity fields
	// and stores the cursor after its callback returns. Both modes replace the
	// previous cursor with an empty cursor when cursor is nil.
	Deliver(ctx context.Context, ev *message.Event, cursor []byte) (accepted bool, err error)
	// SaveCursor persists a receive cursor when there is no event to deliver.
	// A nil cursor stores an empty cursor.
	SaveCursor(ctx context.Context, cursor []byte) error
	// ReportFailure closes delivery and cursor writes before reporting a fatal
	// instance error. They stay closed if reporting returns an error.
	ReportFailure(ctx context.Context, safe *errcode.Error) error
	// ReadMedia reads a chunk using a media token held by this adapter Session.
	//
	//	for offset := uint64(0); ; {
	//		chunk, nextOffset, eof, err := core.ReadMedia(ctx, token, offset, 64<<10)
	//		if err != nil {
	//			return err
	//		}
	//		if _, err := output.Write(chunk); err != nil {
	//			return err
	//		}
	//		if eof {
	//			break
	//		}
	//		offset = nextOffset
	//	}
	//
	// length must be 1 byte to 1 MiB. An invalid length or an offset past
	// the file size returns [errcode.InvalidArgument]. An offset at the file
	// size returns no bytes and eof=true. The last nonempty chunk can also
	// set eof. A missing token or one owned by another Session returns
	// [errcode.NotFound].
	ReadMedia(ctx context.Context, token string, offset uint64, length uint32) ([]byte, uint64, bool, error)
	// MediaURL resolves a read-only send token to a temporary URL and expiry.
	//
	//	mediaURL, expiresAt, err := core.MediaURL(ctx, token, "")
	//
	// An empty baseURL uses Core's configured base URL. An override must be
	// an absolute HTTP(S) URL with a host, or the call returns
	// [errcode.InvalidArgument]. The token must refer to a file-backed send
	// lease held by this adapter Session. Otherwise the call returns
	// [errcode.NotFound]. The URL expires at expiresAt or when Core releases
	// the send lease, whichever comes first.
	MediaURL(ctx context.Context, token, baseURL string) (url string, expiresAt time.Time, err error)
}

// PlatformFileReader optionally reads a file from the platform, in chunks of 1 byte to 1 MiB.
// The SDK returns UNSUPPORTED for adapter.media.read on instances without this interface.
type PlatformFileReader interface {
	ReadPlatformFile(ctx context.Context, fileID string, offset uint64, length uint32) ([]byte, uint64, bool, error)
}

// Instance identifies a platform account and owns its receive lifecycle.
type Instance interface {
	// Account returns the account identity verified by the platform.
	Account() Account
	// Stop waits for platform receiving to end. After the SDK closes the instance, Deliver and SaveCursor return [errcode.FailedPrecondition].
	Stop(ctx context.Context) error
}

// Adapter exposes the platform registry and starts account instances of type I.
type Adapter[I Instance] interface {
	Registry() *Registry[I]
	// Start verifies the configured account and starts receiving. The Core client belongs to the instance and is valid until shutdown.
	Start(ctx context.Context, req StartRequest, core Core) (I, error)
}

// HTTPRegistrar declares HTTP routes and pages for the adapter Session.
// The SDK calls it once per start and freezes the registrar when the callback returns.
type HTTPRegistrar interface {
	// RegisterHTTP registers routes synchronously for this Session.
	RegisterHTTP(web.Registrar)
}

// NodesReader expands an inbound forward or a message reference in the same chat. Return any nodes recovered before an error.
type NodesReader interface {
	ReadNodes(ctx context.Context, to string, segment message.ForwardSegment) ([]message.ForwardItem, *errcode.Error)
}
