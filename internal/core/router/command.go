package router

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	corei18n "github.com/AlonaBot/AlonaBot/internal/core/i18n"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const commandUsageKey = "core.usage.command"

type commandRoute struct {
	candidate
	regex *regexp.Regexp // Regex 匹配路由预编译的表达式，其他匹配方式为 nil。
}

// cacheCommands 在持有 mu 时构建插件路由快照；描述已经过 REGISTER 校验。
func (r *Router) cacheCommands(pluginID string, source routeSnapshot) {
	var routes []commandRoute
	for _, route := range source.routes {
		if route.GetKind() != pb.RouteKind_ROUTE_KIND_COMMAND {
			continue
		}
		snapshot := proto.CloneOf(route)
		next := commandRoute{candidate: candidate{pluginSession: source.session, pluginID: pluginID, generationID: source.generationID, committed: source.committed, route: snapshot, catalog: source.messages, locale: source.defaultLocale}}
		if snapshot.GetCommand().GetMatch() == pb.CommandMatch_COMMAND_MATCH_REGEX {
			next.regex = regexp.MustCompile(snapshot.GetCommand().GetRegex())
		}
		routes = append(routes, next)
	}

	r.matches[pluginID] = routes
}

// dispatchCommands 先尝试路径命令，未识别路径时再按 priority、plugin_id、route_id 尝试
// Regex、Keyword、StartsWith、EndsWith、FullMatch 文本匹配；某个命令返回 STOP 时第二个返回值为 true。
// 未识别路径命令时，第一个返回值按同一顺序保留全部 Raw 路由，交给 [Router.dispatchRaw] 在 Agent 阶段之后调用；
// 已识别路径命令或读取命令前缀失败时返回 nil，本条消息不再执行 Raw。
func (r *Router) dispatchCommands(ctx context.Context, ev *pb.Event, event *trustedEvent) ([]commandRoute, bool) {
	// 1. 在 r.mu 内取路径索引并复制全部命令路由后立即解锁；后续读取前缀和调用插件都在锁外进行。
	r.mu.Lock()
	index := r.commands
	var routes []commandRoute
	for _, cached := range r.matches {
		routes = append(routes, cached...)
	}
	r.mu.Unlock()

	// 2. 取出纯文本供文本匹配使用，再按命令前缀把消息开头切成路径 token；前缀读取失败时本条消息不执行任何命令与 Raw。
	var content strings.Builder
	for _, segment := range ev.GetEventPayload().GetMessageCreated().GetChain().GetSegments() {
		content.WriteString(segment.GetText().GetText())
	}
	text := content.String()

	head := commandHead(ev.GetEventPayload().GetMessageCreated().GetChain(), ev.GetAccountId())
	prefixes, reply, err := r.profiles.PlatformSettings(ctx, ev.GetTarget())
	if err != nil {
		plugins := make([]string, 0, len(routes))
		for _, route := range routes {
			plugins = append(plugins, route.pluginID)
		}
		slices.Sort(plugins)
		slog.Warn(fmt.Sprintf("Failed to read command prefixes for components %s: %v", strings.Join(slices.Compact(plugins), ", "), err), "target", event.retained.GetTarget(), "plugin_ids", slices.Compact(plugins), "error", err)
		return nil, false
	}

	// 3. 路径命中时只调用该路由，结果即本条命令的结果，不再尝试文本匹配与 Raw。
	tokens, prefix := r.commandTokens(head, ev, prefixes)
	if len(tokens) != 0 {
		if entry, consumed, ok := index.Lookup(tokens); ok {
			event.commandConsumed = true
			for _, route := range routes {
				if route.pluginID != entry.PluginID || route.route.GetRouteId() != entry.RouteID {
					continue
				}
				route.names = entry.Names
				var deniedCommand string
				if reply.CommandDenied && prefix != "" && !route.route.GetCommand().GetDynamicAvailability() {
					deniedCommand = prefix + strings.Join(entry.Path, " ")
				}
				if !r.commandAllowed(ctx, &route.candidate, ev, event.dispatch, deniedCommand) {
					return nil, false
				}
				tail := strings.TrimPrefix(head, prefix)
				for range consumed {
					tail = strings.TrimLeftFunc(tail, unicode.IsSpace)
					end := strings.IndexFunc(tail, unicode.IsSpace)
					if end < 0 {
						tail = ""
					} else {
						tail = tail[end:]
					}
				}
				// 前缀与已匹配路径在 head 中共占 skipped 字节；bind 在接收方事件上跳过同样长度后绑定参数。
				skipped := len(head) - len(tail)
				bind := func(prepared *pb.Event) (*pb.CommandInvocation, error) {
					cursor := commandStart(prepared.GetEventPayload().GetMessageCreated().GetChain(), prepared.GetAccountId())
					cursor.skipText(skipped)
					invocation, err := commandArgs(route.route.GetCommand().GetParams(), cursor)
					if err != nil {
						return nil, err
					}
					invocation.Path = entry.Path
					return invocation, nil
				}
				return nil, r.invokeCommand(ctx, route.candidate, ev, event, bind, prefix)
			}
			return nil, false
		}
	}

	// 4. 未命中路径时按 priority、plugin_id、route_id 依次尝试文本匹配；Raw 路由按同一顺序收集后返回，交给 Agent 之后的阶段。
	slices.SortFunc(routes, func(a, b commandRoute) int {
		if order := cmp.Compare(a.route.GetPriority(), b.route.GetPriority()); order != 0 {
			return order
		}
		if order := cmp.Compare(a.pluginID, b.pluginID); order != 0 {
			return order
		}
		return cmp.Compare(a.route.GetRouteId(), b.route.GetRouteId())
	})

	var raw []commandRoute
	for _, route := range routes {
		spec := route.route.GetCommand()
		invocation := &pb.CommandInvocation{}
		matched := false
		switch spec.GetMatch() {
		case pb.CommandMatch_COMMAND_MATCH_PATH:
			continue
		case pb.CommandMatch_COMMAND_MATCH_REGEX:
			invocation.RegexGroups = route.regex.FindStringSubmatch(text)
			matched = invocation.RegexGroups != nil
		case pb.CommandMatch_COMMAND_MATCH_RAW:
			raw = append(raw, route)
			continue
		default:
			for _, pattern := range spec.GetPatterns() {
				if matchPattern(text, pattern, spec.GetMatch(), spec.GetIgnoreCase()) {
					matched = true
					break
				}
			}
		}
		if matched && r.commandAllowed(ctx, &route.candidate, ev, event.dispatch, "") && r.invokeCommand(ctx, route.candidate, ev, event, func(*pb.Event) (*pb.CommandInvocation, error) { return invocation, nil }, "") {
			return nil, true
		}
	}
	return raw, false
}

// dispatchRaw 按 routes 的顺序调用 Raw 路由，运行在 Agent 阶段之后、其余消息事件之前。
// 每条路由仍经命令策略检查，并以空 CommandInvocation 调用；某条返回 STOP 时立即返回 true，结束原消息的分发链。
func (r *Router) dispatchRaw(ctx context.Context, ev *pb.Event, event *trustedEvent, routes []commandRoute) bool {
	for _, route := range routes {
		if r.commandAllowed(ctx, &route.candidate, ev, event.dispatch, "") && r.invokeCommand(ctx, route.candidate, ev, event, func(*pb.Event) (*pb.CommandInvocation, error) { return &pb.CommandInvocation{}, nil }, "") {
			return true
		}
	}
	return false
}

// agentCommand 只匹配注册时的路径，命令别名与管理员改名不改变原路由身份。
func agentCommand(route *pb.RouteDescriptor, action string) bool {
	command := route.GetCommand()
	return command.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH && slices.Equal(command.GetPath(), []string{"agent", action})
}

// AgentSwitch 验证父调用确实是对应的启停命令，排除服务调用和延续。
func (inv *Invocation) AgentSwitch(enabled bool) bool {
	if inv == nil || inv.Continuation {
		return false
	}
	if enabled {
		return agentCommand(inv.candidate.route, "on")
	}
	return agentCommand(inv.candidate.route, "off")
}

// ProfileReply 允许原会话接收启停 Agent 或切换至已停用配置文件的命令结果。
func (inv *Invocation) ProfileReply() bool {
	if inv == nil || inv.Continuation {
		return false
	}
	return inv.AgentSwitch(false) || inv.AgentSwitch(true) || slices.Equal(inv.candidate.route.GetCommand().GetPath(), []string{"profile"})
}

// commandProfile 仅为当前 Agent 的管理员恢复命令放行配置文件开关，随后仍须检查命令策略。
func (r *Router) commandProfile(ctx context.Context, c *candidate, target *pb.Target, actor *pb.Actor) (string, bool, error) {
	id, enabled, err := r.Profile(ctx, c.pluginID, target)
	if err != nil || enabled || !agentCommand(c.route, "on") || r.agent == nil || r.policy == nil {
		return id, enabled, err
	}
	agent, err := r.agent(ctx)
	if err != nil || agent != c.pluginID {
		return id, false, err
	}
	admin, err := r.policy.IsAdmin(ctx, target.GetAdapterId(), actor)
	return id, admin, err
}

// commandPolicyFailure 检查命令能否在当前会话执行，并把选定的 Profile 写入 c.profileID；允许时返回 nil。
// 插件在该 Profile 下停用时返回 FAILED_PRECONDITION。未配置策略时按路由默认开关与权限判断，
// 否则交给策略检查：拒绝只记 Debug，检查本身失败记 Warn。
func (r *Router) commandPolicyFailure(ctx context.Context, c *candidate, ev *pb.Event) *pb.ErrorInfo {
	profileID, enabled, err := r.commandProfile(ctx, c, ev.GetTarget(), ev.GetActor())
	if err != nil {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
	}
	if !enabled {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "plugin is disabled for this profile"}
	}

	c.profileID = profileID
	if r.policy == nil {
		if !c.route.GetDefaultEnabled() {
			return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "handler route is disabled"}
		}
		if r.permitted(*c, ev) {
			return nil
		}
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED}
	}

	failure := r.policy.CheckCommand(ctx, c.pluginID, c.route, ev.GetActor(), ev.GetTarget())
	if failure == nil {
		return nil
	}
	if commandPolicyResult(failure.GetCode()) == contractmessage.CommandDenied {
		r.metrics.Add(c.pluginID, "event", "denied")
		slog.Debug(fmt.Sprintf("Denied command %s of component %s with code %s", c.route.GetRouteId(), c.pluginID, failure.GetCode()), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "code", failure.GetCode())
	} else {
		slog.Warn(fmt.Sprintf("Failed to check the policy for command %s of component %s: %s", c.route.GetRouteId(), c.pluginID, failure.GetSafeMessage()), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "code", failure.GetCode(), "error", failure.GetSafeMessage())
	}
	return failure
}

// commandStart 返回跳过开头引用、@本账号和空白文本段后的参数游标。
func commandStart(chain *pb.MessageChain, accountID string) argumentCursor {
	cursor := argumentCursor{segments: chain.GetSegments()}
	for cursor.segment < len(cursor.segments) {
		segment := cursor.segments[cursor.segment]
		if segment.GetReference() != nil || (segment.GetMention() != nil && segment.GetMention().GetExternalUserId() == accountID) || (segment.GetText() != nil && strings.TrimSpace(segment.GetText().GetText()) == "") {
			cursor.segment++
			continue
		}
		break
	}

	cursor.trimSpace()
	return cursor
}

// commandHead 只读取连续的开头文本；非文本参数后面的文字不参与路径选择。
func commandHead(chain *pb.MessageChain, accountID string) string {
	cursor := commandStart(chain, accountID)
	var head strings.Builder
	for _, segment := range cursor.segments[cursor.segment:] {
		if segment.GetText() == nil {
			break
		}
		head.WriteString(segment.GetText().GetText()[cursor.offset:])
		cursor.offset = 0
	}

	return head.String()
}

// commandTokens 用目标会话最长匹配的命令前缀切分 text，返回路径 token 和该前缀。没有前缀匹配、前缀后紧跟空白、
// 或首个 token 的 @账号名不是本 Adapter 账号时返回 nil token；首个 token 带 @本账号时去掉该后缀。
func (r *Router) commandTokens(text string, ev *pb.Event, prefixes []string) ([]string, string) {
	prefix := ""
	matched := false
	for _, candidate := range prefixes {
		if strings.HasPrefix(text, candidate) && (!matched || len(candidate) > len(prefix)) {
			prefix, matched = candidate, true
		}
	}
	if !matched {
		return nil, ""
	}

	remainder := strings.TrimPrefix(text, prefix)
	// 路径紧接前缀，保留 / cmd 不被识别为 /cmd 的既有行为。
	if remainder != strings.TrimLeftFunc(remainder, unicode.IsSpace) {
		return nil, ""
	}

	tokens := strings.Fields(remainder)
	if len(tokens) == 0 {
		return nil, ""
	}
	if name, user, hasName := strings.Cut(tokens[0], "@"); hasName {
		instance, ok := r.adapters.Get(ev.GetTarget().GetAdapterInstanceId())
		if !ok {
			return nil, ""
		}
		named, ok := instance.(adapter.Named)
		if !ok || user == "" || !strings.EqualFold(user, named.AccountName()) {
			return nil, ""
		}
		tokens[0] = name
	}

	return tokens, prefix
}

// matchPattern 按 Keyword、StartsWith、EndsWith、FullMatch 判断 text 是否匹配 pattern，ignoreCase 时先做大小写折叠；其他匹配方式返回 false。
func matchPattern(text, pattern string, match pb.CommandMatch, ignoreCase bool) bool {
	if ignoreCase {
		text = foldText(text)
		pattern = foldText(pattern)
	}
	switch match {
	case pb.CommandMatch_COMMAND_MATCH_KEYWORD:
		return strings.Contains(text, pattern)
	case pb.CommandMatch_COMMAND_MATCH_STARTSWITH:
		return strings.HasPrefix(text, pattern)
	case pb.CommandMatch_COMMAND_MATCH_ENDSWITH:
		return strings.HasSuffix(text, pattern)
	case pb.CommandMatch_COMMAND_MATCH_FULLMATCH:
		return text == pattern
	}

	return false
}

// foldText 取每个 SimpleFold 环的最小 rune，覆盖 Kelvin sign 与长 s 等非小写等价类。
func foldText(text string) string {
	return strings.Map(func(r rune) rune {
		canonical := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < canonical {
				canonical = next
			}
		}
		return canonical
	}, text)
}

// invokeCommand 调用一条命令路由，返回处理器是否要求 STOP。参数绑定失败时按 UsageMode 回复用法并返回 false；
// 其余情况记录调用结果与耗时，AUTO_REPLY 模式下把处理器返回的消息链回复到原会话。
func (r *Router) invokeCommand(ctx context.Context, c candidate, ev *pb.Event, event *trustedEvent, bind func(*pb.Event) (*pb.CommandInvocation, error), prefix string) bool {
	if ctx.Err() != nil || !r.available(c) {
		return false
	}

	step := routeStep(tracing.Command, "command.dispatch", c, ev)
	result := tracing.Record(tracing.RootContext(ctx), step, func(ctx context.Context) dispatchResult {
		return r.runCommand(ctx, c, ev, event, bind, prefix)
	}, dispatchResult.commandOutcome)
	return result.stopped()
}

// runCommand 执行命令、回复用法或 Handler 的自动回复，并交回实际调用和解码结果。
func (r *Router) runCommand(ctx context.Context, c candidate, ev *pb.Event, event *trustedEvent, bind func(*pb.Event) (*pb.CommandInvocation, error), prefix string) dispatchResult {
	started := time.Now()

	response, callError := r.call(ctx, &c, event, bind)
	dispatch := dispatchResult{handlerCallResult: handlerCallResult{response: response, err: callError}}
	duration := time.Since(started)
	if errors.Is(callError, errCommandArguments) {
		slog.With("plugin_id", c.pluginID, "route_id", c.route.GetRouteId()).Debug(fmt.Sprintf("Rejected arguments for command %s of component %s: %v", c.route.GetRouteId(), c.pluginID, callError), "error", callError)
		if c.route.GetCommand().GetUsageMode() != pb.UsageMode_USAGE_MODE_SILENT {
			usage, asMarkdown, err := commandUsage(c, ev, prefix)
			if err != nil {
				slog.Warn(fmt.Sprintf("Failed to format usage for command %s of component %s: %v", c.route.GetRouteId(), c.pluginID, err), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "error", err)
			} else {
				r.sendReply(ctx, c, ev, replyTextOrMarkdown(usage, asMarkdown), event.invocation)
			}
		}
		return dispatch
	}

	result := contractmessage.CommandOK
	defer func() {
		log := slog.Debug
		if c.route.GetCommand().GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH && dispatch.decoded.GetMatched() {
			log = slog.Info
		}
		log(fmt.Sprintf("Command %s handled by component %s: %s (%s)", c.route.GetRouteId(), c.pluginID, result, duration.Round(time.Millisecond)), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "duration_ms", duration.Milliseconds(), "result", result)
	}()

	if callError != nil || response.Err != nil {
		result = contractmessage.CommandError
		if wire.CodeOf(callError) == pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED || response.Err.GetCode() == pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
			result = contractmessage.CommandDenied
		}
	}

	if callError != nil {
		slog.With("plugin_id", c.pluginID, "route_id", c.route.GetRouteId()).Warn(fmt.Sprintf("Failed to call command handler %s of component %s: %v", c.route.GetRouteId(), c.pluginID, callError), "error", callError)
	}

	if response.Err != nil && callError == nil {
		slog.With("plugin_id", c.pluginID, "route_id", c.route.GetRouteId()).Warn(fmt.Sprintf("Command handler %s of component %s returned an error: %s", c.route.GetRouteId(), c.pluginID, response.Err.GetSafeMessage()), "code", response.Err.GetCode(), "error", response.Err.GetSafeMessage())
	}

	if (callError != nil || response.Err != nil) && emptyOutcome(response.Payload) {
		r.commandInvoked(c, ev, result, duration, adapter.EventDefinitions(ctx))
		return dispatch
	}

	outcome, err := decodeOutcome(response.Payload)
	dispatch.decoded, dispatch.decodeError = outcome, err
	if err != nil {
		if result == contractmessage.CommandOK {
			result = contractmessage.CommandError
		}
		r.commandInvoked(c, ev, result, duration, adapter.EventDefinitions(ctx))
		slog.With("plugin_id", c.pluginID, "route_id", c.route.GetRouteId()).Warn(fmt.Sprintf("Failed to decode the outcome from command %s of component %s: %v", c.route.GetRouteId(), c.pluginID, err), "error", err)
		return dispatch
	}

	if outcome.GetMatched() || result != contractmessage.CommandOK {
		r.commandInvoked(c, ev, result, duration, adapter.EventDefinitions(ctx))
	}
	event.commandConsumed = event.commandConsumed || outcome.GetMatched()
	if callError == nil && response.Err == nil && outcome.GetMatched() && c.route.GetCommand().GetHandlerMode() == pb.HandlerMode_HANDLER_MODE_AUTO_REPLY && len(outcome.GetChain().GetSegments()) != 0 {
		r.sendReply(ctx, c, ev, outcome.Chain, event.invocation)
	}

	return dispatch
}

// CommandFeedback 报告当前调用是否来自命令路由。Raw 订阅和命令派生的服务调用均无命令反馈资格。
func (inv *Invocation) CommandFeedback() bool {
	command := inv.candidate.route.GetCommand()
	return command != nil && command.GetMatch() != pb.CommandMatch_COMMAND_MATCH_RAW
}

// sendReply 把 chain 回复到触发事件的会话。parent 为 nil 时按该路由的 Profile 新建调用上下文；
// 失败只记录日志。
func (r *Router) sendReply(ctx context.Context, c candidate, ev *pb.Event, chain *pb.MessageChain, parent *Invocation) {
	if parent == nil {
		profileID, _, err := r.Profile(ctx, c.pluginID, ev.GetTarget())
		if err != nil {
			slog.Warn(fmt.Sprintf("Failed to read the reply profile for component %s: %v", c.pluginID, err), "plugin_id", c.pluginID, "error", err)
			return
		}
		parent = &Invocation{ProfileID: profileID, Depth: 1, PluginID: c.pluginID, RouteID: c.route.GetRouteId(), candidate: c, Event: ev, DefaultTarget: ev.GetTarget()}
		defer parent.Begin()()
	}

	request := &pb.SendRequest{Chain: chain, ReplyConfig: parent.CommandFeedback(), ForwardConfig: true}
	encoded, err := proto.Marshal(request)
	if err != nil {
		slog.Warn(fmt.Sprintf("Failed to encode the reply from component %s: %v", c.pluginID, err), "error", err)
		return
	}

	// 静态策略在唤醒之前执行，休眠快照只有组件和代次身份。
	caller := Caller{PluginID: c.pluginID, GenerationID: c.generationID}
	if c.pluginSession != nil {
		caller = c.caller
	}
	response := r.send(ctx, caller, &wire.Inbound{Target: wire.ServiceSend, ParentAttach: parent, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: handlerSchemaVersion, Bytes: encoded}})

	result := &pb.SendResult{}
	if err := proto.Unmarshal(response.Payload.Bytes, result); err != nil {
		slog.Warn(fmt.Sprintf("Failed to decode the reply receipt for component %s: %v", c.pluginID, err), "error", err)
	}

	if response.Err != nil {
		slog.Warn(fmt.Sprintf("Failed to send the reply from route %s of component %s: %s", c.route.GetRouteId(), c.pluginID, response.Err.GetSafeMessage()), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "error", response.Err.GetSafeMessage(), "error_info", response.Err, "result", result)
	} else {
		slog.Debug(fmt.Sprintf("Completed the reply from route %s of component %s with status %s", c.route.GetRouteId(), c.pluginID, result.GetStatus()), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "result", result)
	}
}

// commandUsage 返回命令的本地化用法文本及是否为通用 Markdown。CUSTOM 模式优先用插件的用法消息并保持纯文本，
// 格式化失败时记 Warn 并退回 Core 生成的「命令 | 别名 <参数>」Markdown 提示。
func commandUsage(c candidate, ev *pb.Event, prefix string) (string, bool, error) {
	spec := c.route.GetCommand()
	locales := []string{ev.GetActor().GetLocale(), c.defaultLocale()}
	names := c.names
	if names == nil {
		names = declaredCommandNames(spec)
	}

	command := strings.Join(names[0], " ")
	if spec.GetUsageMode() == pb.UsageMode_USAGE_MODE_CUSTOM {
		var text string
		var err error
		if catalog := c.messages(); catalog == nil {
			err = errors.New("plugin has no message catalog")
		} else {
			text, err = catalog.Format(locales, spec.GetUsageKey(), map[string]string{"prefix": prefix, "command": prefix + command})
		}
		if err == nil {
			return text, false, nil
		}
		slog.Warn(fmt.Sprintf("Failed to format custom usage for command %s of component %s: %v", c.route.GetRouteId(), c.pluginID, err), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "error", err)
	}

	var aliases, arguments string
	for _, alias := range names[1:] {
		aliases += " | " + prefix + strings.Join(alias, " ")
	}
	for _, param := range spec.GetParams() {
		label := param.GetName()
		switch param.GetType() {
		case pb.ParamType_PARAM_TYPE_INT:
			label += ":int"
		case pb.ParamType_PARAM_TYPE_FLOAT:
			label += ":float"
		case pb.ParamType_PARAM_TYPE_BOOL:
			label += ":bool"
		case pb.ParamType_PARAM_TYPE_USER:
			label += ":user"
		case pb.ParamType_PARAM_TYPE_IMAGE:
			label += ":image"
		case pb.ParamType_PARAM_TYPE_MESSAGE:
			label += ":message"
		}
		if param.GetRaw() {
			label += "..."
		}
		if param.GetRequired() {
			arguments += " <" + label + ">"
		} else {
			arguments += " [" + label + "]"
		}
	}

	formatted, err := corei18n.Messages().Format(locales, commandUsageKey, map[string]string{"usage": inlineCode(prefix + command + aliases + arguments)})
	return formatted, true, err
}

// replyTextOrMarkdown 按格式构造路由器自带提示的消息链；不支持 Markdown 的平台由 Core 自动降级。
func replyTextOrMarkdown(text string, asMarkdown bool) *pb.MessageChain {
	if asMarkdown {
		return &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Markdown{Markdown: &pb.MarkdownSegment{Content: text}}}}}
	}
	return &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: text}}}}}
}

// inlineCode 将动态命令名或用法片段安全包裹为 CommonMark 行内代码，避免内置反引号或换行破坏语法。
func inlineCode(text string) string {
	clean := strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " ")
	longest, current := 0, 0
	for _, r := range clean {
		if r == '`' {
			current++
			if current > longest {
				longest = current
			}
		} else {
			current = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(clean, "`") || strings.HasSuffix(clean, "`") || (strings.HasPrefix(clean, " ") && strings.HasSuffix(clean, " ") && strings.TrimSpace(clean) != "") {
		return fence + " " + clean + " " + fence
	}
	return fence + clean + fence
}
