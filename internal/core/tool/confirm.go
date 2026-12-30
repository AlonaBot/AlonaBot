package tool

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	corei18n "github.com/AlonaBot/AlonaBot/internal/core/i18n"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// 摘要和实际参数展示上限，以 UTF-8 字节计数。
const (
	maxSummaryBytes          = 1024
	maxArgumentsDisplayBytes = 2048
	oneBot11                 = "onebot11"
	buttonsCapability        = "message.buttons"
	editCapability           = "message.edit"
)

type invoker struct {
	catalog *Catalog
	options InvokeOptions
	mu      sync.Mutex // 保护 pending、voided 和首次点击；不在锁内执行数据库或平台操作
	pending map[string]*confirmation
	voided  map[*router.Invocation]int // 正在使确认失效的父调用及其请求数
}

type confirmation struct {
	ctx         context.Context // 父调用结束、Session 失效、确认超时或被作废均结束本记录
	cancel      context.CancelFunc
	parent      *router.Invocation
	actor       *pb.Actor
	caller      router.Caller
	id          string
	traceID     string
	startedAtMS int64
	toolName    string
	detail      string
	textReply   bool
	decision    chan bool // 缓冲一个结果，点击处理无需等待平台 Send 返回
}

// PendingConfirmation 是管理端展示的待处理确认快照；detail 已经经过平台展示前的脱敏和截断。
type PendingConfirmation struct {
	ID          string `json:"id"`
	TraceID     string `json:"trace_id,omitempty"`
	StartedAtMS int64  `json:"started_at_ms"`
	ToolName    string `json:"tool_name"`
	Detail      string `json:"detail"`
	PluginID    string `json:"plugin_id"`
	ProfileID   string `json:"profile_id"`
	InstanceID  string `json:"instance_id"`
	ChatID      string `json:"chat_id"`
	UserID      string `json:"user_id"`
}

// ConfirmationDecision 是管理端处理确认后的结果。
type ConfirmationDecision struct {
	ID          string `json:"id"`
	Decision    string `json:"decision"`
	Status      string `json:"status"`
	Operator    string `json:"operator"`
	HandledAtMS int64  `json:"handled_at_ms"`
	TraceID     string `json:"-"`
}

// ErrConfirmationGone 表示确认已超时、作废或被其他入口处理。
var ErrConfirmationGone = errors.New("confirmation is no longer pending")

// PendingConfirmations 返回按签发时间排序的待处理确认快照。
func (c *Catalog) PendingConfirmations() []PendingConfirmation {
	return c.invoker.pendingConfirmations()
}

// DecideConfirmation 原子处理一条待处理确认，迟到的按钮和重复请求都会被拒绝。
func (c *Catalog) DecideConfirmation(ctx context.Context, id string, allow bool, operator string) (ConfirmationDecision, error) {
	return c.invoker.decideConfirmation(ctx, id, allow, operator)
}

// confirm 按可信父调用与操作策略决定是否向原会话发起确认；失败时返回相应的拒绝、取消或期限错误。
func (i *invoker) confirm(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 校验确认请求并读取操作的策略快照。
	request := &pb.ToolConfirmRequest{}
	if err := decodeRequest(in, request); err != nil {
		return wire.Response{Err: err}
	}
	if request.GetOperation() == "" || len(request.GetSummary()) > maxSummaryBytes {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "operation is required and summary must not exceed 1024 bytes")
	}
	if _, ok := pb.ToolEffect_name[int32(request.GetEffect())]; !ok {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unknown tool effect")
	}
	fallback := i.catalog.router.ObserveOperation(caller, request.GetOperation(), request.GetEffect())
	if fallback == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "operation provider generation is no longer current")
	}

	view, err := i.catalog.resolveProfilePolicy(ctx, in)
	if err != nil {
		if ctx.Err() != nil {
			return contextFailure(ctx)
		}
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read profile policies: "+err.Error())
	}
	rule, err := i.catalog.toolRule(ctx, caller.PluginID, request.GetOperation())
	if ctx.Err() != nil {
		return contextFailure(ctx)
	}
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read operation policy: "+err.Error())
	}
	parent, _ := router.ParentInvocation(in)
	if !allowsUser(rule.Permissions, parent) {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "operation permission denied")
	}
	policy, err := view.effective(caller.PluginID, request.GetOperation(), true, fallback, func() (pb.ToolPolicy, error) {
		return rule.Policy, nil
	})
	if ctx.Err() != nil {
		return contextFailure(ctx)
	}
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read operation policy: "+err.Error())
	}
	if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "operation policy denies confirmation")
	}

	// 2. 仅在策略或调用方要求时签发确认；等待期间优先返回父调用的结束原因。
	if policy == pb.ToolPolicy_TOOL_POLICY_CONFIRM || request.GetRequireConfirmation() {
		model := request.GetApprovedByModel()
		if request.GetRequireConfirmation() {
			model = ""
		}
		_, safe := i.confirmation(ctx, caller, parent, request.GetOperation(), request.GetSummary(), false, model)
		if ctx.Err() != nil {
			return contextFailure(ctx)
		}
		if safe != nil {
			return wire.Response{Err: safe}
		}
		latest, err := i.catalog.toolRule(ctx, caller.PluginID, request.GetOperation())
		if err != nil {
			return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read operation policy: "+err.Error())
		}
		if safe := i.catalog.checkAfterConfirmation(ctx, in, caller.PluginID, request.GetOperation(), true, latest.Policy); safe != nil {
			return wire.Response{Err: safe}
		}
		if !allowsUser(latest.Permissions, parent) {
			return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "operation permission denied")
		}
	}
	return toolResponse(&pb.ToolConfirmResponse{})
}

// ask 在可信父调用允许发送时发出确认，并报告是否收到有效点击；拒绝、预检失败或等待失败时返回对应错误。
func (i *invoker) ask(ctx context.Context, caller router.Caller, parent *router.Invocation, name, detail string, arguments bool, model string) (decided bool, result *pb.ErrorInfo) {
	// 1. 可信身份和目标来自父附件；能力检查在签发及发送之前完成。
	if parent.SendForbidden {
		return false, failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "confirmation is forbidden in outbound hooks").Err
	}
	if ctx.Err() != nil {
		return false, contextFailure(ctx).Err
	}

	actor, target := parent.Event.GetActor(), parent.DefaultTarget
	if actor.GetExternalUserId() == "" || target.GetChatId() == "" || actor.GetAdapterInstanceId() != target.GetAdapterInstanceId() {
		return false, failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "confirmation requires a trusted actor and default target").Err
	}
	if i.options.CheckSessionAccess != nil {
		if safe := i.options.CheckSessionAccess(ctx, target); safe != nil {
			return false, safe
		}
	}
	instance, ok := i.options.Adapters.Get(target.GetAdapterInstanceId())
	if !ok {
		return false, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "confirmation adapter instance is unavailable").Err
	}
	if model != "" {
		agent, safe := i.catalog.router.AgentID(ctx)
		if safe != nil {
			return false, safe
		}
		if plugin, current := i.catalog.router.PluginFor(caller); caller.PluginID != agent || !current || !plugin.Activated() {
			return false, failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "only the active agent can submit model approval").Err
		}
		i.mu.Lock()
		voided := i.voided[parent] > 0
		i.mu.Unlock()
		if voided {
			return false, failure(pb.ErrorCode_ERROR_CODE_CANCELLED, "confirmation was voided").Err
		}
		slog.Info("Agent model approved a tool call", "model", model, "tool", name, "caller_plugin_id", caller.PluginID)
		return true, nil
	}
	textReply := !supports(instance, buttonsCapability) && instance.AdapterID() == oneBot11
	if !textReply && !supports(instance, buttonsCapability) {
		return false, failure(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support buttons").Err
	}
	locales := []string{actor.GetLocale(), i.options.DefaultLocale()}
	text := func(key string, args map[string]string) (string, error) {
		return corei18n.Messages().Format(locales, key, args)
	}
	detail = diagnostics.RedactDetail(detail, arguments)
	limit := maxSummaryBytes
	if arguments {
		limit = maxArgumentsDisplayBytes
	}
	if len(detail) > limit {
		suffix := "…"
		if arguments {
			note, err := text("core.tool.truncated", nil)
			if err != nil {
				return false, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()).Err
			}
			suffix = "\n" + note
		}
		limit -= len(suffix)
		for !utf8.RuneStart(detail[limit]) {
			limit--
		}
		detail = detail[:limit] + suffix
	}
	body, err := text("core.tool.confirm", map[string]string{"name": name, "detail": detail})
	if err != nil {
		return false, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()).Err
	}
	allowLabel, err := text("core.tool.allow", nil)
	if err != nil {
		return false, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()).Err
	}
	denyLabel, err := text("core.tool.deny", nil)
	if err != nil {
		return false, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()).Err
	}

	// 2. 先用未签发的确认链检查平台组合，再登记等待者与按钮。
	id := rand.Text()
	chain := textChain(body)
	allowButton := &pb.Button{ActionId: "allow", Label: allowLabel}
	denyButton := &pb.Button{ActionId: "deny", Label: denyLabel}
	if textReply {
		hint, err := text("core.tool.reply", map[string]string{"id": id})
		if err != nil {
			return false, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()).Err
		}
		chain = textChain(body + "\n" + hint)
	} else {
		chain.Segments = append(chain.Segments, &pb.Segment{Data: &pb.Segment_Buttons{Buttons: &pb.ButtonsSegment{
			Rows: []*pb.ButtonRow{{Buttons: []*pb.Button{allowButton, denyButton}}},
		}}})
	}
	ctx, cancel := context.WithTimeout(ctx, i.options.ConfirmTimeout)
	defer cancel()
	if checker, ok := instance.(adapter.MessageChecker); ok {
		status, safe := checker.CheckMessage(ctx, target, chain)
		if safe != nil {
			return false, safe
		}
		if status == pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED {
			return false, failure(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter rejected confirmation message").Err
		}
	}
	if ctx.Err() != nil {
		return false, contextFailure(ctx).Err
	}

	// 3. 记录先于 Send 可见，平台即时点击也由同一个等待者收束与编辑。
	record := &confirmation{textReply: textReply,
		id: id, ctx: ctx, cancel: cancel, parent: parent, actor: actor, caller: caller,
		traceID: wire.TraceID(ctx), startedAtMS: time.Now().UnixMilli(),
		toolName: name, detail: detail, decision: make(chan bool, 1),
	}
	i.mu.Lock()
	if i.voided[parent] > 0 {
		cancel()
	}
	i.pending[id] = record
	i.mu.Unlock()
	defer func() {
		i.mu.Lock()
		delete(i.pending, id)
		i.mu.Unlock()
		if textReply {
			return
		}
		// 即使父调用已结束，持久化的 token 仍须实际删除。
		if err := i.options.Buttons.RevokeConfirm(context.WithoutCancel(ctx), id); err != nil {
			slog.Error(fmt.Sprintf("Failed to revoke confirmation tokens for component %s: %v", caller.PluginID, err), "plugin_id", caller.PluginID, "error", err)
			if result == nil {
				result = failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "revoke confirmation tokens: "+err.Error()).Err
			}
		}
	}()
	if ctx.Err() != nil {
		return false, contextFailure(ctx).Err
	}
	if !textReply {
		allow, deny, err := i.options.Buttons.IssueConfirm(ctx, caller, target, id)
		if err != nil {
			return false, failure(wire.CodeOf(err), err.Error()).Err
		}
		allowButton.CoreToken = proto.String(allow)
		denyButton.CoreToken = proto.String(deny)
	}
	sent, sendError := instance.Send(ctx, target, chain)
	if sendError != nil {
		return false, sendError
	}

	// 4. 取消与点击可能同时就绪，继续执行前仍以父调用的存活状态为准。
	allowed, err := waitDecision(ctx, record.decision)
	if err != nil {
		return false, contextFailure(ctx).Err
	}
	if ctx.Err() != nil {
		return false, contextFailure(ctx).Err
	}
	decision := "denied"
	key := "core.tool.denied"
	if allowed {
		decision = "allowed"
		key = "core.tool.allowed"
	}
	slog.Info(fmt.Sprintf("Confirmation %s for %s tool %s was %s", id, caller.PluginID, name, decision), "confirmation_id", id, "caller_plugin_id", caller.PluginID, "tool", name, "decision", decision, "platform_message_id", sent.GetPrimaryPlatformMessageId())
	conclusion, err := text(key, map[string]string{"name": name})
	if err != nil {
		return true, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()).Err
	}
	if editor, ok := instance.(adapter.Editor); ok && supports(instance, editCapability) {
		_, err := editor.Edit(ctx, target, sent.GetPrimaryPlatformMessageId(), textChain(conclusion))
		if err != nil {
			slog.Warn(fmt.Sprintf("Failed to edit the confirmation result for component %s: %s", caller.PluginID, err.GetSafeMessage()), "plugin_id", caller.PluginID, "error", err.GetSafeMessage())
		}
	}
	if !allowed {
		return true, failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "user denied confirmation").Err
	}
	return true, nil
}

// pendingConfirmations 在确认锁内复制管理端所需的安全快照。
func (i *invoker) pendingConfirmations() []PendingConfirmation {
	i.mu.Lock()
	result := make([]PendingConfirmation, 0, len(i.pending))
	for _, record := range i.pending {
		if record.ctx.Err() != nil {
			continue
		}
		target := record.parent.DefaultTarget
		result = append(result, PendingConfirmation{
			ID: record.id, TraceID: record.traceID, StartedAtMS: record.startedAtMS,
			ToolName: record.toolName, Detail: record.detail, PluginID: record.caller.PluginID,
			ProfileID: record.parent.ProfileID, InstanceID: target.GetAdapterInstanceId(),
			ChatID: target.GetChatId(), UserID: record.actor.GetExternalUserId(),
		})
	}
	i.mu.Unlock()
	slices.SortFunc(result, func(a, b PendingConfirmation) int {
		return cmp.Compare(a.StartedAtMS, b.StartedAtMS)
	})
	return result
}

// decideConfirmation 在确认锁内选定唯一结果，沿用 ask 的收尾和按钮回收流程。
func (i *invoker) decideConfirmation(ctx context.Context, id string, allow bool, operator string) (ConfirmationDecision, error) {
	decision := ConfirmationDecision{ID: id, Decision: "deny", Status: "denied", Operator: operator}
	if allow {
		decision.Decision, decision.Status = "allow", "allowed"
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	record := i.pending[id]
	if record == nil || record.ctx.Err() != nil {
		return ConfirmationDecision{}, ErrConfirmationGone
	}
	decision.HandledAtMS = time.Now().UnixMilli()
	decision.TraceID = record.traceID
	delete(i.pending, id)
	record.decision <- allow
	return decision, nil
}

// void 使父调用下尚未决定的确认失效，并在请求结束前拒绝该父调用的新确认。
func (i *invoker) void(ctx context.Context, _ router.Caller, in *wire.Inbound) wire.Response {
	parent, ok := router.ParentInvocation(in)
	if !ok {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "active parent invocation required")
	}
	i.mu.Lock()
	i.voided[parent]++
	for id, record := range i.pending {
		if record.parent == parent {
			delete(i.pending, id)
			record.cancel()
		}
	}
	i.mu.Unlock()

	<-ctx.Done()
	i.mu.Lock()
	if i.voided[parent]--; i.voided[parent] == 0 {
		delete(i.voided, parent)
	}
	i.mu.Unlock()
	return contextFailure(ctx)
}

// InterceptReply 在同会话事件排队前消费一次性确认。编号关联原始调用，身份由入站事件提供。
func (c *Catalog) InterceptReply(ctx context.Context, ev *pb.Event) bool {
	if ev.GetAdapterId() != oneBot11 || ev.GetEventType() != "message.created" {
		return false
	}
	segments := ev.GetEventPayload().GetMessageCreated().GetChain().GetSegments()
	if len(segments) != 1 {
		return false
	}
	verb, id, ok := strings.Cut(strings.TrimSpace(segments[0].GetText().GetText()), " ")
	if !ok || (verb != "允许" && verb != "拒绝" && verb != "Allow" && verb != "Deny") {
		return false
	}
	i := c.invoker
	i.mu.Lock()
	record := i.pending[id]
	i.mu.Unlock()
	if record == nil || !record.textReply {
		return false
	}
	target := record.parent.DefaultTarget
	if ev.GetAdapterInstanceId() == target.GetAdapterInstanceId() && ev.GetTarget().GetAdapterInstanceId() == target.GetAdapterInstanceId() && ev.GetTarget().GetChatId() == target.GetChatId() && ev.GetTarget().GetThreadId() == target.GetThreadId() {
		i.clicked(ctx, id, verb == "允许" || verb == "Allow", ev)
	}
	return true
}

// clicked 接纳已核对目标的按钮点击；仅可信 Actor 的首次决定会移除 pending 中的记录并唤醒等待者。
func (i *invoker) clicked(ctx context.Context, id string, allow bool, ev *pb.Event) {
	// Core 确认点击在 Router 入队前处理，沿用同一会话策略。
	if i.options.CheckSessionAccess != nil {
		if safe := i.options.CheckSessionAccess(ctx, ev.GetTarget()); safe != nil {
			if safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
				slog.Warn(fmt.Sprintf("Failed to admit confirmation event %s to its Session: %s", ev.GetEventId(), safe.GetSafeMessage()), "event_id", ev.GetEventId(), "error", safe.GetSafeMessage())
			}
			return
		}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	record := i.pending[id]
	if record == nil || record.ctx.Err() != nil {
		return
	}
	if record.actor.GetExternalUserId() != ev.GetActor().GetExternalUserId() || record.actor.GetAdapterInstanceId() != ev.GetActor().GetAdapterInstanceId() {
		slog.Info(fmt.Sprintf("Discarded a confirmation click for component %s because it came from another actor", record.caller.PluginID), "plugin_id", record.caller.PluginID, "adapter_instance_id", ev.GetActor().GetAdapterInstanceId(), "external_user_id", ev.GetActor().GetExternalUserId())
		return
	}
	delete(i.pending, id)
	// 从表中移除即选定唯一结果；另一枚 token 也无法再次完成该记录。
	record.decision <- allow
}

// textChain 构造仅包含给定文本的消息链。
func textChain(text string) *pb.MessageChain {
	return &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: text}}}}}
}

// supports 判断 Adapter 实例是否声明支持指定能力。
func supports(instance adapter.Instance, name string) bool {
	return slices.ContainsFunc(instance.Capabilities(), func(c *pb.Capability) bool { return c.GetName() == name && c.GetSupported() })
}
