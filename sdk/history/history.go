// Package history reads shared Core archives and explicitly requests platform history.
//
// All installed plugins can read enabled archives. Use sdk/conversation for private entries.
// See [Core services].
//
// [Core services]: https://alonabot.github.io/en/docs/advanced/services
package history

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/historymodel"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// QueryRequest selects a half-open interval in a session. Zero times omit bounds.
type QueryRequest = historymodel.QueryRequest

// PullRequest selects a platform page using an opaque continuation token.
type PullRequest = historymodel.PullRequest

// Page carries records, coverage and either a local Next or a platform NextToken.
type Page = historymodel.Page

// Record identifies a session message. Deleted records have no chain.
type Record = historymodel.Record

// Cursor continues a local query with unchanged filters.
type Cursor = historymodel.Cursor

// Coverage reports proven bounds. Complete requires explicit platform evidence.
type Coverage = historymodel.Coverage

// Gap summarizes session write failures since startup or the last clear.
type Gap = historymodel.Gap

// Query reads local records in ascending time and key order.
//
//	page, err := history.Query(c, history.QueryRequest{Session:c.Session()})
//
// A disabled archive returns [errcode.FailedPrecondition]. See [Core services].
//
// [Core services]: https://alonabot.github.io/en/docs/advanced/services
func Query(ctx context.Context, q QueryRequest) (*Page, error) {
	return call(ctx, wire.ServiceHistoryQuery, q.Session, convert.HistoryQueryToProto(q))
}

// Get reads a local message or its tombstone by platform ID.
//
//	record, err := history.Get(c, c.Session(), "42")
//
// Missing messages return [errcode.NotFound]. See [Core services].
//
// [Core services]: https://alonabot.github.io/en/docs/advanced/services
func Get(ctx context.Context, session, id string) (*Record, error) {
	page, err := call(ctx, wire.ServiceHistoryGet, session, &pb.HistoryRequest{PlatformMessageId: id})
	if err != nil {
		return nil, err
	}
	if len(page.Records) != 1 {
		return nil, errcode.Internal.New("expected one history record")
	}
	return &page.Records[0], nil
}

// Pull requests one platform page, even with local archiving disabled.
//
//	page, err := history.Pull(c, history.PullRequest{Session:c.Session()})
//
// Inspect page alongside err for partial results. Unsupported chats return
// [errcode.Unsupported]. See [Core services].
//
// [Core services]: https://alonabot.github.io/en/docs/advanced/services
func Pull(ctx context.Context, q PullRequest) (*Page, error) {
	return call(ctx, wire.ServiceHistoryPull, q.Session, convert.HistoryPullToProto(q))
}

// SupportsPull checks the instance and chat type without requesting records.
//
//	supported, err := history.SupportsPull(c, c.Session())
//
// An unavailable instance returns an error. See [Core services].
//
// [Core services]: https://alonabot.github.io/en/docs/advanced/services
func SupportsPull(ctx context.Context, session string) (bool, error) {
	page, err := call(ctx, wire.ServiceHistorySupport, session, new(pb.HistoryRequest))
	return page != nil && page.Supported, err
}

// ClearCurrent immediately deletes the active handler's archived chat content.
//
//	err := history.ClearCurrent(c)
//
// Core checks the parent actor and returns [errcode.PermissionDenied] for
// non-admins. See [Core services].
//
// [Core services]: https://alonabot.github.io/en/docs/advanced/services
func ClearCurrent(ctx context.Context) error {
	if _, ok := registry.Parent(ctx); !ok {
		return errcode.FailedPrecondition.New("history clear requires an active handler")
	}
	_, err := registry.Proto[*pb.HistoryRequest, *pb.HistoryPage](wire.ServiceHistoryClear).Call(ctx, new(pb.HistoryRequest))
	return err
}

// call parses a session before requesting a typed Core service.
func call(ctx context.Context, name, session string, q *pb.HistoryRequest) (*Page, error) {
	target, err := convert.TargetToProto(session)
	if err != nil {
		return nil, err
	}
	q.Target = target
	page, err := registry.Proto[*pb.HistoryRequest, *pb.HistoryPage](name).Call(ctx, q)
	return convert.HistoryPageFromProto(page, target), err
}
