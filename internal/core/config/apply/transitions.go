package apply

import (
	"context"
	"fmt"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

type event string

const (
	candidateValidated event = "candidate validated"
	preparationFailed  event = "preparation failed"
	beginApply         event = "begin apply"
	restartReady       event = "restart ready"
	legacyPendingSaved event = "legacy pending saved"
	offlineDisabled    event = "offline disabled"
	offlineEnabled     event = "offline enabled"
	applyReplyLost     event = "apply reply lost"
	sessionGone        event = "original session ended"
	sessionConfirmed   event = "original session confirmed"
	sessionRejected    event = "original session rejected"
	sessionUncertain   event = "original session uncertain"
	startSucceeded     event = "start succeeded"
	offlineStartFailed event = "offline start failed"
	reloadFailed       event = "reload failed"
	startUnconfirmed   event = "start unconfirmed"
	targetFound        event = "target revision found"
	baseFound          event = "base revision found"
	otherRevision      event = "other revision found"
)

// transitions 保留状态库的阶段名称。终态没有出边，恢复事件只接受本路径能提供的证据。
var transitions = map[event]map[string]string{
	candidateValidated: {"preparing": "prepared"},
	preparationFailed:  {"preparing": "failed", "prepared": "failed"},
	beginApply:         {"prepared": "applying"},
	restartReady:       {"prepared": "restarting"},
	legacyPendingSaved: {"preparing": "restarting"},
	offlineDisabled:    {"preparing": "applied"},
	offlineEnabled:     {"preparing": "restarting"},

	applyReplyLost:   {"applying": "unknown"},
	sessionGone:      {"preparing": "failed", "prepared": "failed", "applying": "unknown", "unknown": "unknown"},
	sessionConfirmed: {"preparing": "applied", "prepared": "applied", "applying": "applied", "unknown": "applied"},
	sessionRejected:  {"preparing": "failed", "prepared": "failed", "applying": "failed", "unknown": "failed"},
	sessionUncertain: {"preparing": "unknown", "prepared": "unknown", "applying": "unknown", "unknown": "unknown"},

	startSucceeded:     {"restarting": "applied"},
	offlineStartFailed: {"restarting": "failed"},
	reloadFailed:       {"restarting": "unknown"},
	startUnconfirmed:   {"restarting": "unknown", "unknown": "unknown"},
	targetFound:        {"restarting": "applied", "unknown": "applied"},
	baseFound:          {"restarting": "failed", "unknown": "failed"},
	otherRevision:      {"restarting": "restarting", "unknown": "unknown"},
}

// next 保留操作原阶段，调用者可在非法转移时报告现场。
func next(from string, on event) (string, error) {
	to, ok := transitions[on][from]
	if !ok {
		return from, fmt.Errorf("invalid config transition from %q on %q", from, on)
	}
	return to, nil
}

func advance(op *component.ConfigOperation, on event) error {
	to, err := next(op.State, on)
	op.State = to
	return err
}

type saveOperation func(context.Context, component.ConfigOperation) error

func recordEvent(ctx context.Context, op component.ConfigOperation, on event, save saveOperation) (component.ConfigOperation, error) {
	if err := advance(&op, on); err != nil {
		return op, err
	}
	return op, save(ctx, op)
}

// recoverRestart 只能核对已提交的配置。修订或内容证据不足时保留原阶段，不消费后续草稿。
func recoverRestart(ctx context.Context, op component.ConfigOperation, read func(context.Context, string) (component.ConfigRevision, error), save saveOperation) (component.ConfigOperation, error) {
	current, err := read(ctx, op.PluginID)
	if err != nil {
		return op, err
	}
	ctx = context.WithoutCancel(ctx)
	if current.Revision == op.Revision && current.ConfigJSON == op.ConfigJSON {
		return recordEvent(ctx, op, targetFound, save)
	}
	if current.Revision == op.BaseRevision {
		return recordEvent(ctx, op, baseFound, save)
	}
	return recordEvent(ctx, op, otherRevision, save)
}
