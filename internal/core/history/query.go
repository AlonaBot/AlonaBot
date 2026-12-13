package history

import (
	"context"
	"database/sql"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"google.golang.org/protobuf/proto"
	"strings"
)

// query 在同一快照中执行清理与升序分页，单条查询可以返回墓碑。
func (s *Store) query(ctx context.Context, q *pb.HistoryRequest, p profile.Archive) (*pb.HistoryPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scope(q.Target)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = prune(ctx, tx, key, p); err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if q.PlatformMessageId != "" {
		rows, err = tx.QueryContext(ctx, "SELECT id,mid,body,deleted FROM messages WHERE session=? AND mid=?", key, q.PlatformMessageId)
	} else {
		statement := `SELECT id,coalesce(mid,''),body,deleted FROM messages WHERE session=? AND deleted=0`
		args := []any{key}
		if q.SinceUnixMs != nil {
			statement += " AND stamp>=?"
			args = append(args, *q.SinceUnixMs)
		}
		if q.UntilUnixMs != nil {
			statement += " AND stamp<?"
			args = append(args, *q.UntilUnixMs)
		}
		if q.After != nil {
			statement += " AND (stamp,id)>(?,?)"
			args = append(args, q.After.TimeUnixMs, q.After.Key)
		}
		rows, err = tx.QueryContext(ctx, statement+" ORDER BY stamp,id", args...)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	page := &pb.HistoryPage{Enabled: true, Source: "local"}
	if gap := s.gaps[key]; gap.count > 0 {
		page.GapsUnixMs = []int64{gap.first, gap.last}
		page.GapCount = gap.count
	}
	for rows.Next() {
		var id int64
		var mid string
		var body []byte
		var deleted bool
		if err = rows.Scan(&id, &mid, &body, &deleted); err != nil {
			return nil, err
		}
		r := new(pb.HistoryRecord)
		if err = proto.Unmarshal(body, r); err != nil {
			return nil, err
		}
		r.Key = id
		r.PlatformMessageId = mid
		r.Deleted = deleted
		if !matches(q, r) {
			continue
		}
		if q.Limit > 0 && len(page.Records) == int(q.Limit) {
			last := page.Records[len(page.Records)-1]
			page.Next = &pb.HistoryCursor{TimeUnixMs: last.TimeUnixMs, Key: last.Key}
			break
		}
		page.Records = append(page.Records, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	return page, tx.Commit()
}

// matches 按发送人、片段类型和文本筛选消息。
func matches(q *pb.HistoryRequest, r *pb.HistoryRecord) bool {
	if q.SenderId != "" && q.SenderId != r.SenderId {
		return false
	}
	found := q.SegmentType == ""
	var text strings.Builder
	for _, part := range r.Chain.GetSegments() {
		m := part.ProtoReflect()
		field := m.WhichOneof(m.Descriptor().Oneofs().Get(0))
		if field != nil && string(field.Name()) == q.SegmentType {
			found = true
		}
		text.WriteString(part.GetText().GetText())
		text.WriteString(part.GetMarkdown().GetContent())
	}
	return found && strings.Contains(text.String(), q.Keyword)
}
