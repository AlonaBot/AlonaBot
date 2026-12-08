package tracing

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// write 提交一批追踪变更及当前采集缺口。事务失败时恢复缺口计数，并记录本批未提交的变更。
func (s *Store) write(batch []mutation) error {
	// 1. 在同一事务内写入采集缺口、Trace 归属及对应 Span 变更。
	lost := s.lost.Swap(0)
	claims := make(map[*Span]traceClaim)
	err := s.commit(func(tx *gorm.DB, state *captureRow) error {
		if lost != 0 {
			if err := saveGap(tx, state, "span_queue_or_write", min(state.Observed, batch[0].observed), time.Now().UnixNano(), &lost, "", ""); err != nil {
				return err
			}
		}

		for _, entry := range batch {
			root := entry.span.root
			claim, known := claims[root]
			if root.claim != nil {
				claim = *root.claim
			} else if !known {
				var err error
				claim.trace, claim.reason, err = claimTrace(tx, state, root)
				if err != nil {
					return err
				}
				claims[root] = claim
			}
			if err := apply(tx, state, entry, claim); err != nil {
				return err
			}
		}
		return nil
	})

	// 2. 事务失败时把采集缺口记回内存，供下次写入。
	if err != nil {
		for _, entry := range batch {
			if s.markLost(entry) {
				lost++
			}
		}
		s.lost.Add(lost)
		return err
	}

	// 3. 提交后更新运行中的 Span 和根 Trace 归属，后续终态沿用本次提交结果。
	if s.running == nil {
		s.running = make(map[*Span]struct{})
	}
	for _, entry := range batch {
		switch {
		case entry.outcome.Status != "":
			entry.span.storedEnd = true
			delete(s.running, entry.span)
		case entry.call == 0 && !entry.delta && !entry.span.storedEnd:
			// 已经排队的终态也可能在下一事务失败，直到提交前保留运行记录。
			s.running[entry.span] = struct{}{}
			if entry.span.lostTerminal.Load() {
				s.repair.Store(true)
			}
		}
	}

	for root, claim := range claims {
		root.claim = &claim
		// 子步骤也可先提交根摘要，随后按同一规则补齐根终态。
		if claim.trace != nil && !root.storedEnd {
			s.running[root] = struct{}{}
			if root.lostTerminal.Load() {
				s.repair.Store(true)
			}
		}
	}
	return nil
}

type traceClaim struct {
	trace  *string
	reason string
}

// apply 保存步骤变更或实际发出的 RPC 关联。
func apply(tx *gorm.DB, state *captureRow, entry mutation, claim traceClaim) error {
	s := entry.span
	trace, linkReason := claim.trace, claim.reason
	if entry.call != 0 {
		return bindCall(tx, state, entry, trace)
	}
	if entry.delta {
		var row spanRow
		query := tx.Table("spans").Where(eq("span_id", s.id))
		if err := query.Select("status").Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		fields := map[string]any{"ack_count": s.deltas.Load(), "last_seq": state.next()}
		if row.Status != Running && row.Status != Succeeded {
			fields["partial"] = true
		}
		return tx.Table("spans").Where(eq("span_id", s.id)).UpdateColumns(fields).Error
	}
	status, reason := entry.outcome.Status, entry.outcome.Reason
	if status == "" {
		status = Running
	}
	seq := state.next()
	row := spanRow{
		SpanID: s.id, TraceID: trace, ParentSpanID: textPointer(s.parent), Category: s.step.Category,
		Operation: s.step.Operation, Name: s.step.Name, Source: s.step.Source, Target: s.step.Target,
		StartedAt: s.started, ObservedAt: entry.observed, Status: status, ErrorCode: int32(entry.outcome.Code),
		Reason: reason, Partial: entry.outcome.Partial, Phase: entry.phase, MatchedEventID: entry.matched,
		AckCount: s.deltas.Load(), FirstSeq: seq, LastSeq: seq, TraceLinkReason: linkReason,
	}
	if row.AckCount != 0 && status != Running && status != Succeeded {
		row.Partial = true
	}
	fields := []string{"observed_at", "last_seq", "ack_count"}
	if entry.outcome.Status != "" {
		if !entry.outcome.UnknownEnd {
			row.EndedAt = &entry.observed
		}
		row.Receipt, row.Accepted, row.Rejected, row.Unknown, row.NotAttempted = entry.outcome.Receipt, entry.outcome.Accepted, entry.outcome.Rejected, entry.outcome.Unknown, entry.outcome.NotAttempted
		fields = append(fields, "status", "reason", "error_code", "ended_at", "partial", "receipt", "accepted", "rejected", "unknown", "not_attempted")
		if entry.outcome.Target != "" {
			row.Target = entry.outcome.Target
			fields = append(fields, "target")
		}
		if entry.outcome.Source != "" {
			row.Source = entry.outcome.Source
			fields = append(fields, "source")
		}
		if entry.outcome.Name != "" {
			row.Name = entry.outcome.Name
			fields = append(fields, "name")
		}
	}
	if entry.phase != "" {
		fields = append(fields, "phase", "matched_event_id")
	}
	if err := tx.Table("spans").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "span_id"}}, DoUpdates: clause.AssignmentColumns(fields)}).Create(&row).Error; err != nil {
		return err
	}

	if trace != nil {
		if err := associateSpan(tx, state, s.id, *trace); err != nil {
			return err
		}
		values := map[string]any{"observed_at": entry.observed, "last_seq": state.next()}
		if s.rootRow && entry.outcome.Status != "" {
			values["status"], values["reason"], values["ended_at"] = row.Status, row.Reason, row.EndedAt
			if entry.outcome.Target != "" {
				values["target"] = row.Target
			}
		}
		if s.root.gap.Load() {
			values["incomplete"] = true
		}
		return tx.Table("traces").Where(eq("trace_id", *trace)).UpdateColumns(values).Error
	}
	return nil
}

// claimTrace 让根 ID 只归最先接纳的独立调用，空 ID 和冲突均保留原步骤。
func claimTrace(tx *gorm.DB, state *captureRow, root *Span) (*string, string, error) {
	if root.trace == "" {
		return nil, "legacy_untraced", nil
	}
	var existing traceRow
	err := tx.Table("traces").Select("root_span_id").Where(eq("trace_id", root.trace)).Take(&existing).Error
	switch {
	case err == nil:
		if existing.RootSpanID == nil || *existing.RootSpanID != root.id {
			return nil, "trace_collision", nil
		}
		return &root.trace, "", nil
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, "", err
	}
	step := root.step
	title := step.Name
	if title == "" {
		title = step.Operation
	}
	seq := state.next()
	row := traceRow{TraceID: root.trace, RootSpanID: &root.id, EventID: step.EventID, EventType: step.EventType,
		RootCategory: step.Category, Title: title, Source: step.Source, Target: step.Target, StartedAt: root.started,
		ObservedAt: root.started, Status: Running, FirstSeq: seq, LastSeq: seq}
	if err := tx.Table("traces").Create(&row).Error; err != nil {
		return nil, "", err
	}
	return &root.trace, "", nil
}

// bindCall 保存 Core 呼出方向的身份，也补齐已先到达文件的组件日志。
func bindCall(tx *gorm.DB, state *captureRow, entry mutation, trace *string) error {
	call := strconv.FormatUint(entry.call, 10)
	row := bindingRow{SessionID: entry.session, CallID: call, SpanID: entry.span.id, TraceID: trace}
	if err := tx.Table("call_bindings").Create(&row).Error; err != nil {
		return err
	}
	var pending []locationRow
	where := tx.Table("log_locations").Where(eq("session_id", entry.session)).Where(eq("call_id", call)).Where(eq("span_id", nil))
	if err := where.Select("record_id", "trace_hint").Find(&pending).Error; err != nil {
		return err
	}
	var linked bool
	for _, record := range pending {
		if trace != nil && record.TraceHint != "" && record.TraceHint != *trace {
			continue
		}
		if err := tx.Table("log_locations").Where(eq("record_id", record.RecordID)).UpdateColumns(map[string]any{
			"span_id": entry.span.id, "trace_id": trace, "last_seq": state.next(),
		}).Error; err != nil {
			return err
		}
		linked = true
	}
	if linked && trace != nil {
		return tx.Table("traces").Where(eq("trace_id", *trace)).UpdateColumn("last_seq", state.next()).Error
	}
	return nil
}

// associateSpan 将先于对应步骤持久化的 Core 日志并入已确认根。
func associateSpan(tx *gorm.DB, state *captureRow, span, trace string) error {
	var ids []string
	if err := tx.Table("log_locations").Where(eq("span_id", span)).Where(eq("trace_id", nil)).Pluck("record_id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := tx.Table("log_locations").Where(eq("record_id", id)).UpdateColumns(map[string]any{
			"trace_id": trace, "last_seq": state.next(),
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// captureLoss 写入文件或结构化写入故障后累计的缺口。
func (s *Store) captureLoss(tx *gorm.DB, state *captureRow, logs, spans uint64) error {
	for _, loss := range []struct {
		reason string
		count  uint64
	}{{"log_write", logs}, {"span_queue_or_write", spans}} {
		if loss.count == 0 {
			continue
		}
		if err := saveGap(tx, state, loss.reason, state.Observed, state.Observed, &loss.count, "", ""); err != nil {
			return fmt.Errorf("persist %s gap: %w", loss.reason, err)
		}
	}
	return nil
}
