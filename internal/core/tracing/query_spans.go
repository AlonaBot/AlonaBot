package tracing

import (
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm/clause"
)

// SpanPath 保存定位到步骤的已保留祖先以及缺失的首个父节点。
type SpanPath struct {
	Path                []SpanSummary `json:"path"`
	MissingParentSpanID *string       `json:"missing_parent_span_id"`
}

// LocateSpan 按主键追溯同一 Trace 内的保留路径。
func (s *Snapshot) LocateSpan(trace, id string) (SpanPath, error) {
	if _, err := s.traceRow(trace); err != nil {
		return SpanPath{}, err
	}
	var path []spanRow
	var missing *string
	visited := make(map[string]bool)
	for {
		if visited[id] {
			return SpanPath{}, fmt.Errorf("cycle in retained span path")
		}
		visited[id] = true

		row, err := s.spanRow(trace, id)
		if errors.Is(err, ErrSpanNotFound) && len(path) > 0 {
			missing = &id
			break
		}
		if err != nil {
			return SpanPath{}, err
		}
		path = append(path, row)
		if row.ParentSpanID == nil {
			break
		}
		id = *row.ParentSpanID
	}
	slices.Reverse(path)
	result, err := s.spanSummaries(path)
	return SpanPath{Path: result, MissingParentSpanID: missing}, err
}

// Children 读取父节点的直接保留子步骤；首层包含断开父边的保留分支。
func (s *Snapshot) Children(trace, parent string, page PageRequest) (Page[SpanSummary], error) {
	root, err := s.traceRow(trace)
	if err != nil {
		return Page[SpanSummary]{}, err
	}
	query := s.members(s.db.Table("spans"), "first_seq").Where(eq("trace_id", trace))
	if parent != "" {
		if _, err := s.spanRow(trace, parent); err != nil {
			return Page[SpanSummary]{}, err
		}
		query = query.Where(eq("parent_span_id", parent))
	} else {
		parents := s.members(s.db.Table("spans AS parent"), "parent.first_seq").Select("span_id").
			Where(eq("parent.trace_id", column("spans.trace_id"))).Where(eq("parent.span_id", column("spans.parent_span_id")))
		top := clause.Or(eq("parent_span_id", nil), exists{query: parents, not: true})
		if root.RootSpanID != nil {
			top = clause.Or(top, eq("parent_span_id", *root.RootSpanID))
			query = query.Where(clause.Neq{Column: column("span_id"), Value: *root.RootSpanID})
		}
		query = query.Where(top)
	}

	keys := []string{"started_at", "span_id"}
	if key := page.Anchor; key != nil {
		query = query.Where(tupleRange{keys: keys, values: []any{key.Time, key.ID}, older: page.Previous})
	}
	var rows []spanRow
	if err := ordered(query, page.Previous, keys...).Limit(page.Limit + 1).Find(&rows).Error; err != nil {
		return Page[SpanSummary]{}, err
	}
	shown, err := s.spanSummaries(rows[:min(len(rows), page.Limit)])
	if err != nil {
		return Page[SpanSummary]{}, err
	}
	out := make([]keyed[SpanSummary], len(rows))
	for i, row := range rows {
		out[i].key = Key{Time: row.StartedAt, ID: row.SpanID}
		if i < len(shown) {
			out[i].value = shown[i]
		}
	}
	return pageFrom(out, page), nil
}

// subtree 找到由当前保留父子边可达的全部步骤。
func (s *Snapshot) subtree(trace, root string) (map[string]bool, error) {
	var spans []spanRow
	graph := s.members(s.db.Table("spans"), "first_seq").Where(eq("trace_id", trace))
	if err := graph.Select("span_id", "parent_span_id").Find(&spans).Error; err != nil {
		return nil, err
	}

	children := make(map[string][]string)
	for _, row := range spans {
		if row.ParentSpanID != nil {
			children[*row.ParentSpanID] = append(children[*row.ParentSpanID], row.SpanID)
		}
	}
	seen := make(map[string]bool)
	stack := []string{root}
	for len(stack) > 0 {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !seen[id] {
			seen[id] = true
			stack = append(stack, children[id]...)
		}
	}
	return seen, nil
}

// TraceLogs 读取整条 Trace、直接步骤或子树的原始日志。
func (s *Snapshot) TraceLogs(trace, span string, subtree bool, page PageRequest) (Page[*LogRecord], error) {
	if _, err := s.traceRow(trace); err != nil {
		return Page[*LogRecord]{}, err
	}
	if err := s.checkFiles(); err != nil {
		return Page[*LogRecord]{}, err
	}

	query := s.members(s.positions(), "first_seq").Where(eq("trace_id", trace))
	var members map[string]bool
	if span != "" {
		if _, err := s.spanRow(trace, span); err != nil {
			return Page[*LogRecord]{}, err
		}
		if subtree {
			var err error
			members, err = s.subtree(trace, span)
			if err != nil {
				return Page[*LogRecord]{}, err
			}
		} else {
			query = query.Where(eq("span_id", span))
		}
	}

	rows, err := s.logPage(fileOrder(query, page), page, false, members)
	if err != nil {
		return Page[*LogRecord]{}, err
	}
	logs := make([]keyed[*LogRecord], len(rows))
	for i, row := range rows {
		logs[i] = keyed[*LogRecord]{key: row.key, value: row.value.Log}
	}
	return pageFrom(logs, page), nil
}
