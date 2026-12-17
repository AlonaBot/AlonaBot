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

// StartRequest carries instance settings and the last opaque receive cursor stored by Core.
type StartRequest struct {
	InstanceID string
	ConfigJSON []byte // Includes undeclared keys and may contain credentials.
	Cursor     []byte
	DataDir    string        // Working directory shared by this adapter process.
	Config     config.Config // Read-only snapshot of this instance's declared account fields.
}

// Core connects one adapter instance to its host.
//
//	accepted, err := core.Emit(ctx, incoming, Cursor(cursor))
//
// Use the client passed to Adapter.Start. Keep processing on a nil error even
// when accepted is false, since Core has already advanced the receive cursor.
type Core interface {
	// Emit submits a single event using the same protocol as EmitBatch.
	Emit(ctx context.Context, ev *message.Event, options ...EmitOption) (bool, error)
	// EmitBatch submits the ordered events from a single platform update.
	//
	//	admissions, err := core.EmitBatch(ctx, incoming, Cursor(cursor))
	//
	// The SDK fills the adapter, instance, account and actor instance IDs.
	// A supplied SID must name the instance. The Core commits the entire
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
	// Stop waits for platform receiving to end. After the SDK closes the instance, Emit, EmitBatch and SaveCursor return [errcode.FailedPrecondition].
	Stop(ctx context.Context) error
}

// NodesReader expands an inbound forward or a message reference in the same chat. Return any nodes recovered before an error.
type NodesReader interface {
	ReadNodes(ctx context.Context, to string, segment message.ForwardSegment) ([]message.ForwardItem, *errcode.Error)
}
