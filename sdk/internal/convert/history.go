package convert

import (
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/internal/historymodel"
)

// historyBound distinguishes an omitted bound from the Unix epoch.
func historyBound(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	ms := t.UnixMilli()
	return &ms
}

// historyTime preserves an absent interval endpoint.
func historyTime(ms *int64) time.Time {
	if ms == nil {
		return time.Time{}
	}
	return time.UnixMilli(*ms)
}

// HistoryQueryToProto encodes local filters and the exclusive cursor.
func HistoryQueryToProto(q historymodel.QueryRequest) *pb.HistoryRequest {
	out := &pb.HistoryRequest{SenderId: q.SenderID, Keyword: q.Keyword, SegmentType: q.SegmentType, SinceUnixMs: historyBound(q.Since), UntilUnixMs: historyBound(q.Until), Limit: q.Limit}
	if q.After != nil {
		out.After = &pb.HistoryCursor{TimeUnixMs: q.After.Time.UnixMilli(), Key: q.After.Key}
	}
	return out
}

// HistoryPullToProto encodes the platform token independently of local cursors.
func HistoryPullToProto(q historymodel.PullRequest) *pb.HistoryRequest {
	return &pb.HistoryRequest{SinceUnixMs: historyBound(q.Since), UntilUnixMs: historyBound(q.Until), Limit: q.Limit, Token: q.Token}
}

// HistoryPullFromProto exposes only the selected session and platform filters.
func HistoryPullFromProto(q *pb.HistoryRequest) historymodel.PullRequest {
	return historymodel.PullRequest{Session: SessionFromProto(q.Target), Since: historyTime(q.SinceUnixMs), Until: historyTime(q.UntilUnixMs), Limit: q.Limit, Token: q.Token}
}

// HistoryPageToProto encodes platform records without accepting local archive metadata.
func HistoryPageToProto(p *historymodel.Page, t *pb.Target) (*pb.HistoryPage, error) {
	out := &pb.HistoryPage{NextToken: p.NextToken, CoveredSinceUnixMs: historyBound(p.Coverage.Since), CoveredUntilUnixMs: historyBound(p.Coverage.Until), Complete: p.Coverage.Complete}
	for _, r := range p.Records {
		chain, err := ChainToProto(r.Chain, t)
		if err != nil {
			return nil, err
		}
		out.Records = append(out.Records, &pb.HistoryRecord{PlatformMessageId: r.PlatformMessageID, TimeUnixMs: milliseconds(r.Time), SenderId: r.SenderID, DisplayName: r.DisplayName, Chain: chain, Outgoing: r.Outgoing, Deleted: r.Deleted})
	}
	return out, nil
}

// HistoryPageFromProto binds each record to the requested session, including tombstones.
func HistoryPageFromProto(p *pb.HistoryPage, t *pb.Target) *historymodel.Page {
	if p == nil {
		return nil
	}
	out := &historymodel.Page{Enabled: p.Enabled, Supported: p.Supported, Source: p.Source, NextToken: p.NextToken}
	out.Coverage = historymodel.Coverage{Since: historyTime(p.CoveredSinceUnixMs), Until: historyTime(p.CoveredUntilUnixMs), Complete: p.Complete && len(p.GapsUnixMs) == 0 && p.GapCount == 0}
	if gaps := p.GapsUnixMs; len(gaps) > 0 {
		out.Coverage.Gap = historymodel.Gap{First: time.UnixMilli(gaps[0]), Last: time.UnixMilli(gaps[len(gaps)-1]), Count: p.GapCount}
	}
	if p.Next != nil {
		out.Next = &historymodel.Cursor{Time: time.UnixMilli(p.Next.TimeUnixMs), Key: p.Next.Key}
	}
	session := SessionFromProto(t)
	for _, r := range p.Records {
		record := historymodel.Record{Session: session, Key: r.Key, PlatformMessageID: r.PlatformMessageId, SenderID: r.SenderId, DisplayName: r.DisplayName, Outgoing: r.Outgoing, Source: r.Source, Deleted: r.Deleted}
		if !r.Deleted {
			record.Time = time.UnixMilli(r.TimeUnixMs)
			record.Chain = ChainFromProto(r.Chain, t)
		}
		out.Records = append(out.Records, record)
	}
	return out
}
