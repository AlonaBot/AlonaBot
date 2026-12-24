// Package adapterhost holds the lifecycle and operation contracts shared by
// the SDK host and the public adapter builder. It does not depend on either.
package adapterhost

import (
	"context"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapteremit"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// EmitOption selects an explicit receive cursor for one update.
type EmitOption = adapteremit.Option

// Account contains the account identity verified by the platform.
type Account struct {
	ID          string
	DisplayName string // Empty when the platform supplies no display name.
	Username    string // Addressable username, if the platform supplies one.
}

// StartRequest carries the prepared account settings and receive position.
//
//	var account struct{ Token string }
//	if err := req.Config.Bind(&account); err != nil {
//		return nil, err
//	}
//
// InstanceID is the name in the adapter configuration. The platform account
// ID is established later, when the account starts.
//
// Config reads this account's declared settings from startup. It does not read
// plugin settings or the calling Profile. ConfigJSON may have extra keys.
// Editing ConfigJSON does not change Config. Do not log either value; both can
// contain credentials.
//
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
type StartRequest struct {
	InstanceID string
	ConfigJSON []byte        // Includes undeclared keys and may contain credentials.
	Cursor     []byte        // Opaque receive position; may be empty on first start.
	DataDir    string        // Working directory shared by this adapter process.
	Config     config.Config // Read-only; no declared fields without an account schema.
}

// Core connects one verified account to the host that started it.
//
//	accepted, err := core.Emit(ctx, incoming, adapter.Cursor(cursor))
//
// Use the client passed to Start only for that account.
//
// A managed adapter saves a supplied cursor before Core tries to queue the
// events. A false admission flag does not roll back the cursor, so do not
// replay the batch based on that flag. A standalone Bot instead runs all the
// callbacks before saving its cursor.
//
// See [Resume reception].
//
// [Resume reception]: https://alonabot.github.io/en/docs/develop/adapter#resume-reception
type Core interface {
	// Emit submits a single event using the same protocol as EmitBatch.
	Emit(ctx context.Context, ev *message.Event, options ...EmitOption) (bool, error)
	// EmitBatch submits the ordered events from a single platform update.
	//
	//	admissions, err := core.EmitBatch(ctx, events, adapter.Cursor(cursor))
	//
	// The SDK fills the adapter, instance, account and actor instance IDs.
	// A supplied SID must name the instance. An omitted cursor leaves the
	// resume position unchanged; an explicitly empty cursor clears it.
	// Core commits the observations and cursor for the entire
	// update before trying to enqueue its events. A false admission does
	// not undo the cursor commit and must not cause a replay. A standalone
	// Bot commits the cursor only after all callbacks succeed.
	EmitBatch(ctx context.Context, events []*message.Event, options ...EmitOption) ([]bool, error)
	// SaveCursor persists a receive cursor when there is no event to deliver.
	// A nil cursor stores an empty cursor.
	SaveCursor(ctx context.Context, cursor []byte) error
	// ReportFailure closes delivery and cursor writes before reporting a fatal
	// instance error. They stay closed if reporting returns an error.
	ReportFailure(ctx context.Context, safe *errcode.Error) error
	// ReportConnection tells the host whether the account can reach its platform.
	//
	//	if err := connect(ctx); err != nil {
	//		return core.ReportConnection(ctx, errcode.Unavailable.New("platform connection lost"))
	//	}
	//	return core.ReportConnection(ctx, nil)
	//
	// Pass an error while the adapter is reconnecting. Administrators see the
	// message, so leave out credentials. Pass nil once the connection works
	// again. The account keeps running either way. Use [Core.ReportFailure]
	// when the adapter gives up.
	//
	// Reporting nil on every successful receive is cheap: a connected account
	// sends nothing to the host. A report made before Start returns takes
	// effect with the started account.
	ReportConnection(ctx context.Context, safe *errcode.Error) error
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
	// ReadPlatformFile returns the chunk at offset. On success next must equal offset + uint64(len(data)).
	ReadPlatformFile(ctx context.Context, fileID string, offset uint64, length uint32) (data []byte, next uint64, eof bool, err error)
}

// Instance identifies a platform account and owns its receive lifecycle.
type Instance interface {
	// Account returns the account identity verified by the platform.
	Account() Account
	// Stop waits for platform receiving to end. After the SDK closes the instance, Emit, EmitBatch and SaveCursor return [errcode.FailedPrecondition].
	Stop(ctx context.Context) error
}

// NodesReader expands an inbound forward or a message reference in the same chat. Return any nodes recovered before an error.
type NodesReader interface {
	ReadNodes(ctx context.Context, to string, segment message.ForwardSegment) ([]message.ForwardItem, *errcode.Error)
}
