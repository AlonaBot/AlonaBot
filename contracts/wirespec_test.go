package contracts_test

import (
	"bytes"
	"strings"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// TestHistoryFieldNumbers 固定历史查询、游标、消息和覆盖范围的字段编号。
func TestHistoryFieldNumbers(t *testing.T) {
	for msg, names := range map[proto.Message]string{
		&pb.HistoryRecord{}:  "key platform_message_id time_unix_ms sender_id display_name chain outgoing source deleted",
		&pb.HistoryCursor{}:  "time_unix_ms key",
		&pb.HistoryRequest{}: "target platform_message_id sender_id keyword segment_type since_unix_ms until_unix_ms limit after token instance_generation",
		&pb.HistoryPage{}:    "records next next_token covered_since_unix_ms covered_until_unix_ms gaps_unix_ms supported enabled source gap_count complete",
	} {
		for i, name := range strings.Fields(names) {
			field := msg.ProtoReflect().Descriptor().Fields().ByNumber(protoreflect.FieldNumber(i + 1))
			if field == nil || string(field.Name()) != name {
				t.Errorf("%T field %d: want %s", msg, i+1, name)
			}
		}
	}
}

// TestConfigUpdateFieldNumbers 固定配置修订和操作核对的线上字段编号。
func TestConfigUpdateFieldNumbers(t *testing.T) {
	field := (&pb.Bootstrap{}).ProtoReflect().Descriptor().Fields().ByNumber(16)
	if field == nil || field.Name() != "config_revision" || field.Kind() != protoreflect.Uint64Kind {
		t.Fatalf("Bootstrap field 16 = %v", field)
	}
	for _, check := range []struct {
		message proto.Message
		names   []protoreflect.Name
	}{
		{&pb.ConfigUpdateRequest{}, []protoreflect.Name{"operation_id", "base_revision", "revision", "config_json"}},
		{&pb.ConfigUpdateResponse{}, []protoreflect.Name{"state", "mode", "config_json", "changed_paths", "error_message", "revision", "corrections"}},
	} {
		fields := check.message.ProtoReflect().Descriptor().Fields()
		if fields.Len() != len(check.names) {
			t.Fatalf("%T field count = %d", check.message, fields.Len())
		}
		for index, name := range check.names {
			if field := fields.ByNumber(protoreflect.FieldNumber(index + 1)); field == nil || field.Name() != name {
				t.Fatalf("%T field %d = %v", check.message, index+1, field)
			}
		}
	}
}

// TestCommandMenuFieldTypes 固定菜单事件分支与配置、MIME 的类型及 presence。
func TestCommandMenuFieldTypes(t *testing.T) {
	field := (&pb.EventPayload{}).ProtoReflect().Descriptor().Fields().ByNumber(13)
	if field == nil || field.Name() != "command_menu_ready" || field.Kind() != protoreflect.MessageKind || field.IsList() || !field.HasPresence() || field.Message().FullName() != "alonabot.v1.CommandMenuReadyPayload" || field.ContainingOneof() == nil || field.ContainingOneof().Name() != "kind" {
		t.Fatalf("EventPayload field 13 = %v", field)
	}
	for _, check := range []struct {
		message  proto.Message
		number   protoreflect.FieldNumber
		kind     protoreflect.Kind
		presence bool
	}{
		{&pb.MediaSource{}, 6, protoreflect.StringKind, false},
		{&pb.CommandSpec{}, 14, protoreflect.BoolKind, false},
		{&pb.AdapterInstanceStartResponse{}, 5, protoreflect.MessageKind, true},
		{&pb.AdapterInstanceStartResponse{}, 6, protoreflect.MessageKind, true},
		{&pb.CommandMenuConfig{}, 1, protoreflect.BoolKind, false},
		{&pb.CommandMenuConfig{}, 2, protoreflect.BoolKind, false},
		{&pb.CommandMenuResponse{}, 3, protoreflect.BoolKind, false},
	} {
		field := check.message.ProtoReflect().Descriptor().Fields().ByNumber(check.number)
		if field == nil || field.Kind() != check.kind || field.HasPresence() != check.presence || field.IsList() || field.ContainingOneof() != nil {
			t.Errorf("%T field %d = %v", check.message, check.number, field)
		}
	}
}

// TestCommandInvokedFieldNumbers 固定命令结果载荷及事件分支的编号与类型。
func TestCommandInvokedFieldNumbers(t *testing.T) {
	fields := (&pb.CommandInvokedPayload{}).ProtoReflect().Descriptor().Fields()
	names := []protoreflect.Name{"plugin_id", "route_id", "command_name", "result", "duration_ms"}
	if fields.Len() != len(names) {
		t.Fatalf("CommandInvokedPayload fields = %d, want %d", fields.Len(), len(names))
	}
	for i, name := range names {
		kind := protoreflect.StringKind
		if name == "duration_ms" {
			kind = protoreflect.Uint64Kind
		}
		field := fields.ByNumber(protoreflect.FieldNumber(i + 1))
		if field == nil || field.Name() != name || field.Kind() != kind || field.HasPresence() || field.IsList() || field.ContainingOneof() != nil {
			t.Fatalf("CommandInvokedPayload field %d = %v", i+1, field)
		}
	}
	field := (&pb.EventPayload{}).ProtoReflect().Descriptor().Fields().ByNumber(12)
	if field == nil || field.Name() != "command_invoked" || field.Kind() != protoreflect.MessageKind || field.IsList() || !field.HasPresence() || field.Message().FullName() != "alonabot.v1.CommandInvokedPayload" || field.ContainingOneof() == nil || field.ContainingOneof().Name() != "kind" {
		t.Fatalf("EventPayload field 12 = %v", field)
	}
}

// TestLogSetLevelFieldNumbers 固定日志级别请求和响应的协议布局。
func TestLogSetLevelFieldNumbers(t *testing.T) {
	fields := (&pb.LogSetLevelRequest{}).ProtoReflect().Descriptor().Fields()
	f := fields.ByNumber(1)
	if fields.Len() != 1 || f == nil || f.Name() != "level" || f.Kind() != protoreflect.EnumKind || f.Enum().FullName() != "alonabot.v1.LogLevel" || f.HasPresence() || f.IsList() || f.ContainingOneof() != nil {
		t.Fatalf("LogSetLevelRequest field 1 should be singular LogLevel level, got %v", f)
	}
	if (&pb.LogSetLevelResponse{}).ProtoReflect().Descriptor().Fields().Len() != 0 {
		t.Fatal("LogSetLevelResponse should be empty")
	}
}

// TestCommandConsumedFieldNumber 固定可信命令消费标记的字段编号与类型。
func TestCommandConsumedFieldNumber(t *testing.T) {
	field := (&pb.InvocationContext{}).ProtoReflect().Descriptor().Fields().ByNumber(6)
	if field == nil || field.Name() != "command_consumed" || field.Kind() != protoreflect.BoolKind || field.IsList() || field.HasPresence() || field.ContainingOneof() != nil {
		t.Fatalf("InvocationContext field 6 should be bool command_consumed, got %v", field)
	}
}

// TestContinuationFieldNumbers 固定事件与服务延续调用、等待载荷的编号、类型及 presence。
func TestContinuationFieldNumbers(t *testing.T) {
	field := (&pb.HandlerRequest{}).ProtoReflect().Descriptor().Fields().ByNumber(5)
	if field == nil || field.Name() != "continuation_of" || field.Kind() != protoreflect.Uint64Kind || !field.HasOptionalKeyword() || !field.HasPresence() || field.IsList() {
		t.Fatalf("HandlerRequest field 5 should be optional uint64 continuation_of, got %v", field)
	}
	field = (&pb.ServiceInvocation{}).ProtoReflect().Descriptor().Fields().ByNumber(8)
	if field == nil || field.Name() != "continuation_of" || field.Kind() != protoreflect.Uint64Kind || !field.HasOptionalKeyword() || !field.HasPresence() || field.IsList() {
		t.Fatalf("ServiceInvocation field 8 should be optional uint64 continuation_of, got %v", field)
	}
	for _, c := range []struct {
		message proto.Message
		name    protoreflect.Name
		kind    protoreflect.Kind
	}{
		{&pb.ContinuationStartRequest{}, "", 0},
		{&pb.ContinuationStartResponse{}, "timeout_ms", protoreflect.Uint64Kind},
		{&pb.WaitRequest{}, "timeout_ms", protoreflect.Uint32Kind},
		{&pb.WaitResponse{}, "event", protoreflect.MessageKind},
	} {
		fields := c.message.ProtoReflect().Descriptor().Fields()
		if c.name == "" {
			if fields.Len() != 0 {
				t.Errorf("%T should be empty", c.message)
			}
			continue
		}
		f := fields.ByNumber(1)
		if fields.Len() != 1 || f == nil || f.Name() != c.name || f.Kind() != c.kind || f.IsList() || f.HasPresence() != (c.kind == protoreflect.MessageKind) {
			t.Fatalf("%T field 1 should be %s %s, got %v", c.message, c.kind, c.name, f)
		}
		if c.name == "event" && f.Message().FullName() != "alonabot.v1.Event" {
			t.Errorf("WaitResponse.event type = %s", f.Message().FullName())
		}
	}
}

// 以下期望值锁定已发布协议的字段号和枚举值；修改 .proto 后仍须保留这些编号。

// TestEnvelopeFieldNumbers Envelope 固定字段 1～16 的名称与编号，且没有多余字段；定义见 proto/alonabot/v1/envelope.proto。
func TestEnvelopeFieldNumbers(t *testing.T) {
	want := []string{
		1: "protocol_major", 2: "protocol_minor", 3: "session_id", 4: "initiator_side",
		5: "call_id", 6: "parent_call_id", 7: "deadline_unix_ms", 8: "kind",
		9: "source_plugin_id", 10: "target", 11: "trace_id", 12: "payload_encoding",
		13: "schema_id", 14: "schema_version", 15: "payload", 16: "error",
	}
	fields := (&pb.Envelope{}).ProtoReflect().Descriptor().Fields()
	if got := fields.Len(); got != len(want)-1 {
		t.Fatalf("Envelope has %d fields, WIRE specifies %d", got, len(want)-1)
	}
	for num := 1; num < len(want); num++ {
		f := fields.ByNumber(protoreflect.FieldNumber(num))
		if f == nil || string(f.Name()) != want[num] {
			t.Errorf("Envelope field %d should be %s, got %v", num, want[num], f)
			continue
		}
		// 6/7 用 optional 区分缺失与零值；16 是消息字段，天然有 presence。
		wantPresence := num == 6 || num == 7 || num == 16
		if f.HasPresence() != wantPresence {
			t.Errorf("Envelope.%s presence = %v, want %v", f.Name(), f.HasPresence(), wantPresence)
		}
		if f.ContainingOneof() != nil && !f.ContainingOneof().IsSynthetic() {
			t.Errorf("Envelope.%s must not be in a oneof", f.Name())
		}
	}
}

// TestErrorInfoFieldNumbers ErrorInfo 固定字段 1～3 的名称与编号；定义见 proto/alonabot/v1/errors.proto。
func TestErrorInfoFieldNumbers(t *testing.T) {
	fields := (&pb.ErrorInfo{}).ProtoReflect().Descriptor().Fields()
	for num, name := range map[int]string{1: "code", 2: "safe_message", 3: "trace_id"} {
		if f := fields.ByNumber(protoreflect.FieldNumber(num)); f == nil || string(f.Name()) != name {
			t.Errorf("ErrorInfo field %d should be %s, got %v", num, name, f)
		}
	}
	if fields.Len() != 3 {
		t.Errorf("ErrorInfo has %d fields, want 3", fields.Len())
	}
}

// TestOptionsSourceFieldNumber 固定 Service 选项来源标记的字段编号和类型。
func TestOptionsSourceFieldNumber(t *testing.T) {
	field := (&pb.ServiceSpec{}).ProtoReflect().Descriptor().Fields().ByNumber(6)
	if field == nil || field.Name() != "options_source" || field.Kind() != protoreflect.BoolKind || field.IsList() || field.HasPresence() || field.ContainingOneof() != nil {
		t.Fatalf("ServiceSpec field 6 should be bool options_source, got %v", field)
	}
}

// TestMessageFilterFieldNumbers 固定事件过滤声明及其条件的协议编号。
func TestMessageFilterFieldNumbers(t *testing.T) {
	f := (&pb.EventSpec{}).ProtoReflect().Descriptor().Fields().ByNumber(6)
	if f == nil || f.Name() != "message_filter" || f.Kind() != protoreflect.MessageKind || !f.HasPresence() || f.IsList() || f.Message().FullName() != "alonabot.v1.MessageFilter" {
		t.Fatalf("EventSpec field 6 should be MessageFilter message_filter, got %v", f)
	}
	fields := f.Message().Fields()
	for i, want := range []struct {
		name protoreflect.Name
		kind protoreflect.Kind
	}{
		{"to_me", protoreflect.BoolKind}, {"chat_types", protoreflect.EnumKind},
		{"wake_words_config", protoreflect.StringKind}, {"triggers_config", protoreflect.StringKind},
	} {
		field := fields.ByNumber(protoreflect.FieldNumber(i + 1))
		if field == nil || field.Name() != want.name || field.Kind() != want.kind || field.IsList() != (i == 1) || field.HasPresence() {
			t.Fatalf("MessageFilter field %d = %v, want %s %s", i+1, field, want.kind, want.name)
		}
		if i == 1 && field.Enum().FullName() != "alonabot.v1.ChatType" {
			t.Errorf("chat_types enum = %s, want ChatType", field.Enum().FullName())
		}
	}
}

// TestButtonCoreTokenFieldNumber 固定 Core 回调令牌的字段编号、类型与 optional presence。
func TestButtonCoreTokenFieldNumber(t *testing.T) {
	field := (&pb.Button{}).ProtoReflect().Descriptor().Fields().ByNumber(4)
	if field == nil || field.Name() != "core_token" || field.Kind() != protoreflect.StringKind || !field.HasOptionalKeyword() || !field.HasPresence() || field.IsList() {
		t.Errorf("Button field 4 should be optional string core_token, got %v", field)
	}
}

// TestHookFilterFieldNumber 固定 PreEvent 事件过滤器的编号与 repeated string 类型。
func TestHookFilterFieldNumber(t *testing.T) {
	fields := (&pb.HookSpec{}).ProtoReflect().Descriptor().Fields()
	field := fields.ByNumber(2)
	if fields.Len() != 2 || field == nil || field.Name() != "event_type_filter" || field.Kind() != protoreflect.StringKind || !field.IsList() || field.HasPresence() || field.ContainingOneof() != nil {
		t.Fatalf("HookSpec field 2 should be repeated string event_type_filter, got %v", field)
	}
}

// TestOutboundHookFieldNumbers 固定出站操作字段的编号、类型和编辑消息 ID 的 presence。
func TestOutboundHookFieldNumbers(t *testing.T) {
	for _, c := range []struct {
		message proto.Message
		names   []protoreflect.Name
	}{
		{&pb.BeforeSendRequest{}, []protoreflect.Name{"route_id", "context", "target", "chain", "operation", "edited_platform_message_id"}},
		{&pb.AfterSendRequest{}, []protoreflect.Name{"route_id", "context", "target", "chain", "result", "error", "operation", "edited_platform_message_id"}},
	} {
		d := c.message.ProtoReflect().Descriptor()
		fields := d.Fields()
		if fields.Len() != len(c.names) {
			t.Fatalf("%s field count = %d, want %d", d.Name(), fields.Len(), len(c.names))
		}
		for i, name := range c.names {
			f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
			if f == nil || f.Name() != name || f.IsList() {
				t.Fatalf("%s field %d = %v, want singular %s", d.Name(), i+1, f, name)
			}
			switch name {
			case "operation":
				if f.Kind() != protoreflect.EnumKind || f.Enum().FullName() != "alonabot.v1.SendOperation" || f.HasPresence() || f.ContainingOneof() != nil {
					t.Errorf("%s.operation = %v, want SendOperation without presence", d.Name(), f)
				}
			case "edited_platform_message_id":
				if f.Kind() != protoreflect.StringKind || !f.HasOptionalKeyword() || !f.HasPresence() || f.ContainingOneof() == nil || !f.ContainingOneof().IsSynthetic() {
					t.Errorf("%s.edited_platform_message_id = %v, want optional string", d.Name(), f)
				}
			}
		}
	}
}

// TestExtensionFieldNumbers 固定 extension 分支与载荷的编号、类型和 oneof 归属。
func TestExtensionFieldNumbers(t *testing.T) {
	field := (&pb.Segment{}).ProtoReflect().Descriptor().Fields().ByNumber(9)
	if field == nil || field.Name() != "extension" || field.Kind() != protoreflect.MessageKind || field.IsList() || field.Message().FullName() != "alonabot.v1.ExtensionSegment" {
		t.Fatalf("Segment field 9 should be ExtensionSegment extension, got %v", field)
	}
	if oneof := field.ContainingOneof(); oneof == nil || oneof.Name() != "data" {
		t.Errorf("extension oneof = %v, want data", oneof)
	}
	names := []protoreflect.Name{"adapter_id", "name", "version", "payload_json"}
	kinds := []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.Uint32Kind, protoreflect.StringKind}
	fields := (&pb.ExtensionSegment{}).ProtoReflect().Descriptor().Fields()
	if fields.Len() != len(names) {
		t.Fatalf("ExtensionSegment has %d fields, want %d", fields.Len(), len(names))
	}
	for i, name := range names {
		f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
		if f == nil || f.Name() != name || f.Kind() != kinds[i] || f.IsList() || f.HasPresence() || f.ContainingOneof() != nil {
			t.Errorf("ExtensionSegment field %d should be singular %s %s, got %v", i+1, kinds[i], name, f)
		}
	}
}

// TestEnumValues 规格列出取值的枚举逐项一致；全部已注册枚举的零值都是 *_UNSPECIFIED。
func TestEnumValues(t *testing.T) {
	cases := []struct {
		enum   protoreflect.EnumDescriptor
		prefix string // 枚举值名称的类型前缀
		// values 按数值顺序列出不含前缀的名称，下标即枚举数值。
		values []string
	}{
		{pb.InitiatorSide(0).Descriptor(), "INITIATOR_SIDE_", []string{"UNSPECIFIED", "CORE", "PLUGIN"}},
		{pb.StopReason(0).Descriptor(), "STOP_REASON_", []string{"UNSPECIFIED", "DISABLE", "RESTART", "RELOAD", "UPDATE", "CORE_SHUTDOWN", "IDLE"}},
		{pb.FrameKind(0).Descriptor(), "FRAME_KIND_", []string{
			"UNSPECIFIED", "HELLO", "HELLO_ACK", "REGISTER", "PREPARED", "ACTIVATE", "ACTIVATED",
			"REQUEST", "RESPONSE", "CANCEL", "EVENT", "STOPPING", "", "SESSION_ERROR"}},
		{pb.PayloadEncoding(0).Descriptor(), "PAYLOAD_ENCODING_", []string{"UNSPECIFIED", "PROTOBUF", "JSON"}},
		{pb.ErrorCode(0).Descriptor(), "ERROR_CODE_", []string{
			"UNSPECIFIED", "INVALID_ARGUMENT", "UNAUTHENTICATED", "PERMISSION_DENIED", "NOT_FOUND",
			"ALREADY_EXISTS", "FAILED_PRECONDITION", "UNSUPPORTED", "RESOURCE_EXHAUSTED",
			"DEADLINE_EXCEEDED", "CANCELLED", "UNAVAILABLE", "INTERNAL", "PROTOCOL_ERROR",
			"CALL_CYCLE", "PLUGIN_NOT_READY", "NO_DEFAULT_TARGET", "NEEDS_MANUAL_MIGRATION"}},
		// 已发布枚举的名称与编号保持不变。
		{pb.AdapterInstanceState(0).Descriptor(), "ADAPTER_INSTANCE_STATE_", []string{"UNSPECIFIED", "FAILED", "RUNNING", "RECONNECTING"}},
		{pb.ActionScope(0).Descriptor(), "ACTION_SCOPE_", []string{"UNSPECIFIED", "CHAT", "ACCOUNT"}},
		{pb.BotOfflineReason(0).Descriptor(), "BOT_OFFLINE_REASON_", []string{"UNSPECIFIED", "STOPPED", "ADAPTER_EXITED", "INSTANCE_FAILED"}},
		{pb.TextUnit(0).Descriptor(), "TEXT_UNIT_", []string{"UNSPECIFIED", "UTF16_CODE_UNITS", "UNICODE_CODE_POINTS", "BYTES"}},
		{pb.SupportStatus(0).Descriptor(), "SUPPORT_STATUS_", []string{"UNSPECIFIED", "SUPPORTED", "UNSUPPORTED"}},
		{pb.SendStatus(0).Descriptor(), "SEND_STATUS_", []string{"UNSPECIFIED", "ACCEPTED", "PARTIAL", "REJECTED", "UNKNOWN"}},
		{pb.SendOperation(0).Descriptor(), "SEND_OPERATION_", []string{"UNSPECIFIED", "SEND", "EDIT"}},
		{pb.ChatType(0).Descriptor(), "CHAT_TYPE_", []string{"UNSPECIFIED", "PRIVATE", "GROUP", "CHANNEL"}},
		{pb.PartStatus(0).Descriptor(), "PART_STATUS_", []string{"UNSPECIFIED", "ACCEPTED", "REJECTED", "UNKNOWN", "NOT_ATTEMPTED"}},
		// 已发布枚举的名称与编号保持不变。
		{pb.Propagation(0).Descriptor(), "PROPAGATION_", []string{"UNSPECIFIED", "CONTINUE", "STOP"}},
		// 路由类别与 Hook 阶段的编号分别保持不变。
		{pb.RouteKind(0).Descriptor(), "ROUTE_KIND_", []string{
			"UNSPECIFIED", "COMMAND", "EVENT", "HOOK", "SERVICE", "SCHEDULE", "HTTP", "BUS_SUBSCRIPTION", "TASK", "TOOL"}},
		{pb.HookPhase(0).Descriptor(), "HOOK_PHASE_", []string{"UNSPECIFIED", "PRE_EVENT", "BEFORE_SEND", "AFTER_SEND"}},
		{pb.ParamType(0).Descriptor(), "PARAM_TYPE_", []string{"UNSPECIFIED", "STRING", "INT", "FLOAT", "BOOL", "USER", "IMAGE", "MESSAGE"}},
		{pb.CommandMatch(0).Descriptor(), "COMMAND_MATCH_", []string{"UNSPECIFIED", "PATH", "REGEX", "RAW", "KEYWORD", "STARTSWITH", "ENDSWITH", "FULLMATCH"}},
		// 日志级别保留已发布编号。
		{pb.LogLevel(0).Descriptor(), "LOG_LEVEL_", []string{"UNSPECIFIED", "DEBUG", "INFO", "WARN", "ERROR", "OFF", "CRITICAL"}},
		// 工具策略与作用类别各自保留已发布编号。
		{pb.ToolPolicy(0).Descriptor(), "TOOL_POLICY_", []string{"UNSPECIFIED", "ALLOW", "CONFIRM", "DENY"}},
		{pb.ToolEffect(0).Descriptor(), "TOOL_EFFECT_", []string{"UNSPECIFIED", "READ_ONLY", "WRITE", "DESTRUCTIVE"}},
		{pb.ToolAccess(0).Descriptor(), "TOOL_ACCESS_", []string{"UNSPECIFIED", "PRIVATE", "ALLOWLIST", "PUBLIC"}},
		{pb.ToolVisibility(0).Descriptor(), "TOOL_VISIBILITY_", []string{"UNSPECIFIED", "ALWAYS", "CONDITIONAL"}},
	}
	for _, c := range cases {
		vals := c.enum.Values()
		count := 0
		for _, name := range c.values {
			if name != "" {
				count++
			}
		}
		if vals.Len() != count {
			t.Errorf("%s has %d values, WIRE specifies %d", c.enum.Name(), vals.Len(), count)
		}
		for num, name := range c.values {
			v := vals.ByNumber(protoreflect.EnumNumber(num))
			if name == "" {
				if v != nil || !c.enum.ReservedRanges().Has(protoreflect.EnumNumber(num)) {
					t.Errorf("%s value %d must be reserved, got %v", c.enum.Name(), num, v)
				}
				continue
			}
			if v == nil || string(v.Name()) != c.prefix+name {
				t.Errorf("%s value %d should be %s%s, got %v", c.enum.Name(), num, c.prefix, name, v)
			}
		}
	}
	if !pb.FrameKind(0).Descriptor().ReservedNames().Has("FRAME_KIND_HEARTBEAT") {
		t.Fatal("FRAME_KIND_HEARTBEAT must be reserved")
	}
	if pb.File_alonabot_v1_control_proto.Messages().ByName("Heartbeat") != nil {
		t.Fatal("Heartbeat message must be absent")
	}
}

// TestCommandSpecFieldNumbers 固定命令描述及追加文本匹配字段的编号、类型与重复性。
func TestCommandSpecFieldNumbers(t *testing.T) {
	names := []protoreflect.Name{"match", "path", "aliases", "params", "handler_mode", "rule", "regex", "usage_mode", "", "patterns", "ignore_case", "usage_key", "description", "menu", "dynamic_availability"}
	kinds := []protoreflect.Kind{protoreflect.EnumKind, protoreflect.StringKind, protoreflect.MessageKind, protoreflect.MessageKind, protoreflect.EnumKind, protoreflect.MessageKind, protoreflect.StringKind, protoreflect.EnumKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.BoolKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.BoolKind, protoreflect.BoolKind}
	fields := (&pb.CommandSpec{}).ProtoReflect().Descriptor().Fields()
	if fields.Len() != len(names)-1 {
		t.Fatalf("CommandSpec has %d fields, want %d", fields.Len(), len(names)-1)
	}
	for i, name := range names {
		f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
		if name == "" {
			if f != nil {
				t.Errorf("CommandSpec field %d must be absent, got %v", i+1, f)
			}
			continue
		}
		if f == nil || f.Name() != name || f.Kind() != kinds[i] {
			t.Errorf("CommandSpec field %d should be %s %s, got %v", i+1, kinds[i], name, f)
			continue
		}
		if name == "description" && !f.HasOptionalKeyword() {
			t.Error("CommandSpec.description must be optional")
		}
		repeated := name == "path" || name == "aliases" || name == "params" || name == "patterns"
		if f.IsList() != repeated {
			t.Errorf("CommandSpec.%s list = %v, want %v", name, f.IsList(), repeated)
		}
	}
}

// TestAllEnumsHaveUnspecifiedZero 本包所有枚举的零值必须是 *_UNSPECIFIED，且每个值都带枚举类型前缀（含嵌套在消息内的枚举）。
func TestAllEnumsHaveUnspecifiedZero(t *testing.T) {
	_ = pb.File_alonabot_v1_envelope_proto // 确保本包已注册
	n := 0
	protoregistry.GlobalFiles.RangeFilesByPackage("alonabot.v1", func(fd protoreflect.FileDescriptor) bool {
		for i := 0; i < fd.Enums().Len(); i++ {
			checkEnum(t, fd.Enums().Get(i))
			n++
		}
		return true
	})
	if n < 20 {
		t.Fatalf("only %d enums were checked; the registry scan may be broken", n)
	}
}

// checkEnum 检查枚举零值名为 <类型前缀>_UNSPECIFIED。
func checkEnum(t *testing.T, e protoreflect.EnumDescriptor) {
	t.Helper()
	prefix := screamingSnake(string(e.Name())) + "_"
	zero := e.Values().ByNumber(0)
	if zero == nil || string(zero.Name()) != prefix+"UNSPECIFIED" {
		t.Errorf("zero value of %s should be %sUNSPECIFIED, got %v", e.FullName(), prefix, zero)
	}
	for j := 0; j < e.Values().Len(); j++ {
		if n := string(e.Values().Get(j).Name()); !strings.HasPrefix(n, prefix) {
			t.Errorf("%s value %s is missing prefix %s", e.FullName(), n, prefix)
		}
	}
}

// TestServiceInvocationCarriesContext Service 调用必须同时携带可信上下文与业务载荷。
func TestServiceInvocationCarriesContext(t *testing.T) {
	fields := (&pb.ServiceInvocation{}).ProtoReflect().Descriptor().Fields()
	ctx := fields.ByName("context")
	if ctx == nil || ctx.Message().FullName() != "alonabot.v1.InvocationContext" {
		t.Errorf("ServiceInvocation.context should be InvocationContext, got %v", ctx)
	}
	for _, name := range []protoreflect.Name{"payload", "encoding", "schema_id", "schema_version"} {
		if fields.ByName(name) == nil {
			t.Errorf("ServiceInvocation is missing %s", name)
		}
	}
}

// TestHandlerOutcomeFields HandlerOutcome 锁定 invocation.proto 中的业务字段；error 放在 Envelope，不在此消息内。
func TestHandlerOutcomeFields(t *testing.T) {
	fields := (&pb.HandlerOutcome{}).ProtoReflect().Descriptor().Fields()
	for _, name := range []protoreflect.Name{"matched", "propagation", "chain"} {
		if fields.ByName(name) == nil {
			t.Errorf("HandlerOutcome is missing %s", name)
		}
	}
	if fields.Len() != 3 {
		t.Errorf("HandlerOutcome has %d fields, want 3", fields.Len())
	}
}

// screamingSnake 把 FrameKind 转成 FRAME_KIND。
func screamingSnake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			b.WriteByte('_')
		}
		b.WriteRune(r)
	}
	return strings.ToUpper(b.String())
}

// TestSessionLimitsFieldNumbers SessionLimits 锁定 control.proto 中已发布的字段名称、类型与编号。
func TestSessionLimitsFieldNumbers(t *testing.T) {
	fields := (&pb.SessionLimits{}).ProtoReflect().Descriptor().Fields()
	names := []string{"max_inflight", "max_payload_bytes", "request_timeout_ms"}
	if fields.Len() != len(names) {
		t.Fatalf("SessionLimits has %d fields, want %d", fields.Len(), len(names))
	}
	for i, name := range names {
		field := fields.ByNumber(protoreflect.FieldNumber(i + 1))
		if field == nil || string(field.Name()) != name || field.Kind() != protoreflect.Uint32Kind {
			t.Errorf("SessionLimits field %d should be uint32 %s, got %v", i+1, name, field)
		}
	}
}

// TestBootstrapSessionLimitsFieldNumber Bootstrap.session_limits 固定为字段 11，并引用 SessionLimits。
func TestBootstrapSessionLimitsFieldNumber(t *testing.T) {
	field := (&pb.Bootstrap{}).ProtoReflect().Descriptor().Fields().ByNumber(11)
	if field == nil || field.Name() != "session_limits" || field.Kind() != protoreflect.MessageKind || field.Message().FullName() != "alonabot.v1.SessionLimits" {
		t.Errorf("Bootstrap field 11 should be SessionLimits session_limits, got %v", field)
	}
}

// TestAdapterFieldNumbers 固定 Adapter 载荷与追加字段的线上编号。
func TestAdapterFieldNumbers(t *testing.T) {
	cases := map[string][]string{
		"Capability":                   {"name", "version", "supported", "text_limit"},
		"MessageFormat":                {"name", "version", "status", "description", "schema_json", "example_json", "sources", "text_limit", "button_label_limit", "adapter_id"},
		"MessageCombination":           {"name", "formats", "description", "example_json"},
		"MessageDescription":           {"formats", "extensions", "combinations"},
		"DescribeMessageRequest":       {"to"},
		"SendRequest":                  {"to", "chain", "keep_segment_indexes", "reply_config", "mention", "quote", "prefix", "forward_threshold"},
		"CheckMessageResponse":         {"status"},
		"TextLimit":                    {"max", "unit"},
		"MediaSource":                  {"media_ref", "incoming_ref", "https_url", "inline_base64", "platform_file", "mime"},
		"MediaURLRequest":              {"token", "base_url"},
		"MediaURLResponse":             {"url", "expires_at_unix_ms"},
		"AdapterDescriptor":            {"adapter_id", "capabilities", "extensions", "permissions", "events", "actions", "message_formats", "message_combinations"},
		"PermissionDeclaration":        {"name", "implies", "label_key"},
		"EventDeclaration":             {"name", "version", "schema_json", "scope"},
		"AdapterEventPayload":          {"version", "payload_json"},
		"ExtensionDeclaration":         {"name", "version", "schema_json", "description", "example_json", "inbound", "outbound"},
		"AdapterInstanceStartRequest":  {"instance_id", "config_json", "cursor", "instance_generation"},
		"AdapterInstanceStartResponse": {"account_id", "account_display_name", "capabilities", "account_username", "command_menu", "connection_error"},
		"AdapterInstanceStopRequest":   {"instance_id"},
		"AdapterInstanceStopResponse":  {},
		"AdapterSendRequest":           {"instance_id", "target", "chain", "instance_generation"},
		"MarkdownSegment":              {"content"},
		"EditRequest":                  {"to", "platform_message_id", "chain"},
		"CommandMenuItem":              {"name", "descriptions"},
		"AdapterCommandsSyncRequest":   {"instance_id", "commands", "instance_generation"},
		"AdapterCommandsSyncResponse":  {},
		"CommandMenuConfig":            {"auto_sync_commands", "clear_commands_on_disable"},
		"CommandMenuScope":             {"type", "chat_id", "user_id"},
		"CommandMenuEntry":             {"name", "description"},
		"CommandMenu":                  {"scope", "language_code", "commands"},
		"CommandMenuRequest":           {"instance_id", "operation", "menu", "instance_generation"},
		"CommandMenuResponse":          {"commands", "config", "ready", "last_error", "positions"},
		"CommandMenuPosition":          {"scope", "language_code", "mode", "owner_plugin_id"},
		"CommandMenuReadyPayload":      {"adapter_id", "adapter_instance_id", "account_id", "chat_id"},
		"AdapterEditRequest":           {"instance_id", "target", "platform_message_id", "chain", "instance_generation"},
		"DeleteRequest":                {"to", "platform_message_ids"},
		"DeleteItemResult":             {"platform_message_id", "status", "error"},
		"DeleteResult":                 {"target", "items"},
		"AdapterDeleteRequest":         {"instance_id", "target", "platform_message_ids", "instance_generation"},
		"AdapterCursorRequest":         {"instance_id", "cursor", "instance_generation"},
		"AdapterCursorResponse":        {},
		"AdapterStatusRequest":         {"instance_id", "state", "safe_error", "instance_generation"},
		"AdapterStatusResponse":        {},
		"AdapterMediaReadRequest":      {"instance_id", "file_id", "offset", "length", "instance_generation"},
		"AdapterDiscoverRequest":       {"to", "adapter_instance_id"},
		"DiscoveredAction":             {"declaration", "support", "availability", "policy"},
		"AdapterDiscoverResponse":      {"target", "actions", "messages", "events", "permissions", "extensions", "registry_epoch"},
		"AdapterOperationsRequest":     {"instance_id", "instance_generation"},
		"AdapterMediaReadResponse":     {"data", "next_offset", "eof"},
		"BotOnlinePayload":             {"adapter_id", "adapter_instance_id", "account_id", "account_display_name"},
		"BotOfflinePayload":            {"adapter_id", "adapter_instance_id", "account_id", "reason", "safe_error"},
	}
	for name, names := range cases {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName("alonabot.v1." + name))
		if err != nil {
			t.Fatal(err)
		}
		fields := d.(protoreflect.MessageDescriptor).Fields()
		if fields.Len() != len(names) {
			t.Errorf("%s field count = %d, want %d", name, fields.Len(), len(names))
		}
		for i, name := range names {
			f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
			if f == nil || string(f.Name()) != name {
				t.Errorf("%s field %d should be %s, got %v", d.FullName(), i+1, name, f)
			}
		}
	}
	for _, c := range []struct {
		fields protoreflect.FieldDescriptors
		number protoreflect.FieldNumber
		name   protoreflect.Name
	}{
		{(&pb.Register{}).ProtoReflect().Descriptor().Fields(), 7, "adapter"},
		{(&pb.EventPayload{}).ProtoReflect().Descriptor().Fields(), 9, "bot_online"},
		{(&pb.EventPayload{}).ProtoReflect().Descriptor().Fields(), 10, "bot_offline"},
	} {
		f := c.fields.ByNumber(c.number)
		if f == nil || f.Name() != c.name {
			t.Errorf("field %d should be %s, got %v", c.number, c.name, f)
		}
	}
}

// TestTelegramMetadataFieldNumbers 固定入站语言与消息指向字段的编号和 presence。
func TestTelegramMetadataFieldNumbers(t *testing.T) {
	for _, c := range []struct {
		message  protoreflect.MessageDescriptor
		name     protoreflect.Name
		number   protoreflect.FieldNumber
		kind     protoreflect.Kind
		presence bool
	}{
		{(&pb.Actor{}).ProtoReflect().Descriptor(), "locale", 5, protoreflect.StringKind, true},
		{(&pb.MessageCreatedPayload{}).ProtoReflect().Descriptor(), "to_me", 3, protoreflect.BoolKind, false},
	} {
		f := c.message.Fields().ByNumber(c.number)
		if f == nil || f.Name() != c.name || f.Kind() != c.kind || f.HasPresence() != c.presence {
			t.Errorf("%s field %d = %v, want %s (%s, presence=%v)", c.message.Name(), c.number, f, c.name, c.kind, c.presence)
		}
	}
}

// TestConversationFieldNumbers 会话消息固定字段编号、类型、重复性与分页游标的 presence。
func TestConversationFieldNumbers(t *testing.T) {
	cases := []struct {
		message protoreflect.Message
		names   []protoreflect.Name
		kinds   []protoreflect.Kind
	}{
		{(&pb.ConversationAppendRequest{}).ProtoReflect(), []protoreflect.Name{"conversation_key", "entries_json"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind}},
		{(&pb.ConversationAppendResponse{}).ProtoReflect(), []protoreflect.Name{"last_seq"}, []protoreflect.Kind{protoreflect.Uint64Kind}},
		{(&pb.ConversationListRequest{}).ProtoReflect(), []protoreflect.Name{"conversation_key", "from_seq"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.Uint64Kind}},
		{(&pb.ConversationEntry{}).ProtoReflect(), []protoreflect.Name{"seq", "entry_json"}, []protoreflect.Kind{protoreflect.Uint64Kind, protoreflect.StringKind}},
		{(&pb.ConversationListResponse{}).ProtoReflect(), []protoreflect.Name{"entries", "next_seq"}, []protoreflect.Kind{protoreflect.MessageKind, protoreflect.Uint64Kind}},
		{(&pb.ConversationClearRequest{}).ProtoReflect(), []protoreflect.Name{"conversation_key"}, []protoreflect.Kind{protoreflect.StringKind}},
		{(&pb.ConversationClearResponse{}).ProtoReflect(), nil, nil},
	}
	for _, c := range cases {
		t.Run(string(c.message.Descriptor().Name()), func(t *testing.T) {
			fields := c.message.Descriptor().Fields()
			if fields.Len() != len(c.names) {
				t.Fatalf("field count = %d, want %d", fields.Len(), len(c.names))
			}
			for i, name := range c.names {
				f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
				if f == nil || f.Name() != name || f.Kind() != c.kinds[i] {
					t.Fatalf("field %d should be %s %s, got %v", i+1, c.kinds[i], name, f)
				}
				repeated := name == "entries" || name == "entries_json"
				wantCardinality := protoreflect.Optional
				if repeated {
					wantCardinality = protoreflect.Repeated
				}
				if f.Cardinality() != wantCardinality {
					t.Errorf("%s cardinality = %v, want %v", name, f.Cardinality(), wantCardinality)
				}
				if f.HasPresence() != (name == "next_seq") {
					t.Errorf("%s presence = %v", name, f.HasPresence())
				}
				if name == "entries" && f.Message().FullName() != "alonabot.v1.ConversationEntry" {
					t.Errorf("entries type = %s, want ConversationEntry", f.Message().FullName())
				}
			}
		})
	}
}

// TestEnvelopeSchemaVersions 区分业务版本和固定控制帧版本。
func TestEnvelopeSchemaVersions(t *testing.T) {
	for _, kind := range []pb.FrameKind{pb.FrameKind_FRAME_KIND_REQUEST, pb.FrameKind_FRAME_KIND_RESPONSE, pb.FrameKind_FRAME_KIND_EVENT} {
		for _, version := range []uint32{0, 1, 2} {
			env := &pb.Envelope{ProtocolMajor: validate.ProtocolMajor, SessionId: make([]byte, 16), Kind: kind, PayloadEncoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaId: "test.service.v1", SchemaVersion: version}
			if kind == pb.FrameKind_FRAME_KIND_EVENT {
				env.SchemaId = validate.SchemaID(&pb.BusEvent{})
			} else {
				env.InitiatorSide = pb.InitiatorSide_INITIATOR_SIDE_PLUGIN
				env.CallId = 1
			}
			if kind == pb.FrameKind_FRAME_KIND_REQUEST {
				env.Target = "a/echo"
				env.DeadlineUnixMs = proto.Int64(1)
			}
			wantValid := version >= 1 && (kind != pb.FrameKind_FRAME_KIND_EVENT || version == 1)
			err := validate.Envelope(env)
			if (err == nil) != wantValid {
				t.Errorf("kind=%s version=%d: error=%v want_valid=%v", kind, version, err, wantValid)
			}
		}
	}
}

// TestPermissionProtocolFields 固定权限、扩展事件和片段参数字段的编号、类型与 oneof 归属。
func TestPermissionProtocolFields(t *testing.T) {
	for _, c := range []struct {
		message     proto.Message
		number      protoreflect.FieldNumber
		name        protoreflect.Name
		kind        protoreflect.Kind
		repeated    bool
		oneof       protoreflect.Name
		messageName protoreflect.FullName
	}{
		{&pb.Actor{}, 6, "permissions", protoreflect.StringKind, true, "", ""},
		{&pb.RouteDescriptor{}, 17, "required_permissions", protoreflect.StringKind, true, "", ""},
		{&pb.CommandSpec{}, 12, "usage_key", protoreflect.StringKind, false, "", ""},
		{&pb.AdapterDescriptor{}, 4, "permissions", protoreflect.MessageKind, true, "", "alonabot.v1.PermissionDeclaration"},
		{&pb.AdapterDescriptor{}, 5, "events", protoreflect.MessageKind, true, "", "alonabot.v1.EventDeclaration"},
		{&pb.PermissionDeclaration{}, 1, "name", protoreflect.StringKind, false, "", ""},
		{&pb.PermissionDeclaration{}, 2, "implies", protoreflect.StringKind, true, "", ""},
		{&pb.PermissionDeclaration{}, 3, "label_key", protoreflect.StringKind, false, "", ""},
		{&pb.EventDeclaration{}, 1, "name", protoreflect.StringKind, false, "", ""},
		{&pb.EventDeclaration{}, 2, "version", protoreflect.Uint32Kind, false, "", ""},
		{&pb.EventDeclaration{}, 3, "schema_json", protoreflect.StringKind, false, "", ""},
		{&pb.EventDeclaration{}, 4, "scope", protoreflect.EnumKind, false, "", ""},
		{&pb.EventPayload{}, 11, "adapter_event", protoreflect.MessageKind, false, "kind", "alonabot.v1.AdapterEventPayload"},
		{&pb.AdapterEventPayload{}, 1, "version", protoreflect.Uint32Kind, false, "", ""},
		{&pb.AdapterEventPayload{}, 2, "payload_json", protoreflect.StringKind, false, "", ""},
		{&pb.ArgValue{}, 6, "user_id", protoreflect.StringKind, false, "value", ""},
		{&pb.ArgValue{}, 7, "image", protoreflect.MessageKind, false, "value", "alonabot.v1.ImageSegment"},
		{&pb.ArgValue{}, 8, "message", protoreflect.MessageKind, false, "value", "alonabot.v1.MessageChain"},
	} {
		d := c.message.ProtoReflect().Descriptor()
		t.Run(string(d.Name())+"."+string(c.name), func(t *testing.T) {
			f := d.Fields().ByNumber(c.number)
			if f == nil || f.Name() != c.name || f.Kind() != c.kind || f.IsList() != c.repeated {
				t.Fatalf("field %d = %v, want %s (%s, repeated=%v)", c.number, f, c.name, c.kind, c.repeated)
			}
			var oneof protoreflect.Name
			if o := f.ContainingOneof(); o != nil {
				oneof = o.Name()
			}
			if oneof != c.oneof {
				t.Errorf("oneof = %q, want %q", oneof, c.oneof)
			}
			if c.messageName != "" && f.Message().FullName() != c.messageName {
				t.Errorf("message type = %s, want %s", f.Message().FullName(), c.messageName)
			}
		})
	}
}

// TestRemovedPermissionFieldsReserved 固定已删除字段的编号与名称保留，检查旧枚举已删除。
func TestRemovedPermissionFieldsReserved(t *testing.T) {
	for _, c := range []struct {
		message proto.Message
		number  protoreflect.FieldNumber
		name    protoreflect.Name
	}{
		{&pb.Actor{}, 4, "trusted_roles"},
		{&pb.RouteDescriptor{}, 5, "required_permission"},
		{&pb.RuleDescriptor{}, 2, "require_chat_admin"},
		{&pb.CommandSpec{}, 9, "custom_usage"},
	} {
		d := c.message.ProtoReflect().Descriptor()
		if d.Fields().ByNumber(c.number) != nil || d.Fields().ByName(c.name) != nil || !d.ReservedRanges().Has(c.number) || !d.ReservedNames().Has(c.name) {
			t.Errorf("%s field %s (%d) must be removed and reserved", d.Name(), c.name, c.number)
		}
	}
	for _, name := range []protoreflect.FullName{"alonabot.v1.TrustedRole", "alonabot.v1.Permission"} {
		if _, err := protoregistry.GlobalFiles.FindDescriptorByName(name); err != protoregistry.NotFound {
			t.Errorf("removed enum %s: descriptor lookup error = %v, want NotFound", name, err)
		}
	}
}

// TestBootstrapDefaultLocaleFieldNumber 固定默认语言字段的线上编号与类型。
func TestBootstrapDefaultLocaleFieldNumber(t *testing.T) {
	field := (&pb.Bootstrap{}).ProtoReflect().Descriptor().Fields().ByNumber(12)
	if field == nil || field.Name() != "default_locale" || field.Kind() != protoreflect.StringKind {
		t.Errorf("Bootstrap field 12 should be string default_locale, got %v", field)
	}
}

// TestBootstrapPluginDataDirFieldNumber 固定插件数据目录字段的线上编号与类型。
func TestBootstrapPluginDataDirFieldNumber(t *testing.T) {
	field := (&pb.Bootstrap{}).ProtoReflect().Descriptor().Fields().ByNumber(13)
	if field == nil || field.Name() != "plugin_data_dir" || field.Kind() != protoreflect.StringKind {
		t.Errorf("Bootstrap field 13 should be string plugin_data_dir, got %v", field)
	}
}

// TestToolFieldNumbers 固定工具描述、公共 Schema、调用与目录字段，禁止复用旧工具字段。
func TestToolFieldNumbers(t *testing.T) {
	routeFields := (&pb.RouteDescriptor{}).ProtoReflect().Descriptor().Fields()
	route := routeFields.ByNumber(21)
	if route == nil || route.Name() != "tool" || route.Kind() != protoreflect.MessageKind ||
		route.Message().FullName() != "alonabot.v1.ToolSpec" || route.ContainingOneof() == nil || route.ContainingOneof().Name() != "spec" {
		t.Fatalf("RouteDescriptor.tool = %v, want ToolSpec field 21 in spec", route)
	}

	for _, want := range []struct {
		number protoreflect.FieldNumber
		name   protoreflect.Name
		typ    protoreflect.Kind
	}{
		{6, "input_schema_id", protoreflect.StringKind},
		{7, "input_schema_version", protoreflect.Uint32Kind},
		{8, "output_schema_id", protoreflect.StringKind},
		{9, "output_schema_version", protoreflect.Uint32Kind},
	} {
		field := routeFields.ByNumber(want.number)
		if field == nil || field.Name() != want.name || field.Kind() != want.typ || field.IsList() || field.ContainingOneof() != nil {
			t.Errorf("RouteDescriptor field %d = %v, want singular %s %s outside oneof", want.number, field, want.typ, want.name)
		}
	}

	for _, c := range []struct {
		message proto.Message
		names   []protoreflect.Name
		kinds   []protoreflect.Kind
	}{
		{&pb.ServiceSpec{}, []protoreflect.Name{"service_name", "access", "allowlist_plugin_ids", "encoding", "", "options_source", "reentrant", "delta_schema_id", "delta_schema_version", "optional"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.EnumKind, protoreflect.StringKind, protoreflect.EnumKind, 0, protoreflect.BoolKind, protoreflect.BoolKind, protoreflect.StringKind, protoreflect.Uint32Kind, protoreflect.BoolKind}},
		{&pb.ToolSpec{}, []protoreflect.Name{"description", "default_policy", "input_schema_json", "effect", "name", "access", "allowlist_plugin_ids", "reentrant", "visibility"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.EnumKind, protoreflect.StringKind, protoreflect.EnumKind, protoreflect.StringKind, protoreflect.EnumKind, protoreflect.StringKind, protoreflect.BoolKind, protoreflect.EnumKind}},
		{&pb.ToolInvocation{}, []protoreflect.Name{"route_id", "context", "schema_id", "schema_version", "arguments_json", "caller_plugin_id"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.MessageKind, protoreflect.StringKind, protoreflect.Uint32Kind, protoreflect.BytesKind, protoreflect.StringKind}},
		{&pb.ToolInfo{}, []protoreflect.Name{"name", "description", "input_schema_json", "policy", "effect", "always_visible"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.EnumKind, protoreflect.EnumKind, protoreflect.BoolKind}},
		{&pb.ToolListRequest{}, nil, nil},
		{&pb.ToolListResponse{}, []protoreflect.Name{"tools"}, []protoreflect.Kind{protoreflect.MessageKind}},
		{&pb.ToolInvokeRequest{}, []protoreflect.Name{"name", "arguments_json"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind}},
		{&pb.ToolInvokeResponse{}, []protoreflect.Name{"result_json"}, []protoreflect.Kind{protoreflect.StringKind}},
		{&pb.ToolConfirmRequest{}, []protoreflect.Name{"operation", "summary", "effect", "require_confirmation"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.EnumKind, protoreflect.BoolKind}},
		{&pb.ToolConfirmResponse{}, nil, nil},
		{&pb.ToolOperationSpec{}, []protoreflect.Name{"name", "default_policy", "effect"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.EnumKind, protoreflect.EnumKind}},
		{&pb.ToolSyncOperationsRequest{}, []protoreflect.Name{"operations"}, []protoreflect.Kind{protoreflect.MessageKind}},
		{&pb.ToolSyncOperationsResponse{}, nil, nil},
		{&pb.ToolOperationPolicy{}, []protoreflect.Name{"name", "policy"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.EnumKind}},
		{&pb.ToolOperationPoliciesRequest{}, nil, nil},
		{&pb.ToolOperationPoliciesResponse{}, []protoreflect.Name{"policies"}, []protoreflect.Kind{protoreflect.MessageKind}},
	} {
		t.Run(string(c.message.ProtoReflect().Descriptor().Name()), func(t *testing.T) {
			descriptor := c.message.ProtoReflect().Descriptor()
			fields := descriptor.Fields()
			count := len(c.names)
			if _, service := c.message.(*pb.ServiceSpec); service {
				count--
				if !descriptor.ReservedNames().Has("tool") || !descriptor.ReservedRanges().Has(5) {
					t.Fatal("ServiceSpec must reserve field name tool and number 5")
				}
			}
			if fields.Len() != count {
				t.Fatalf("field count = %d, want %d", fields.Len(), count)
			}
			for i, name := range c.names {
				f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
				if name == "" {
					if f != nil {
						t.Fatalf("field %d must be absent, got %v", i+1, f)
					}
					continue
				}
				repeated := name == "tools" || name == "allowlist_plugin_ids" || name == "operations" || name == "policies"
				if f == nil || f.Name() != name || f.Kind() != c.kinds[i] || f.IsList() != repeated {
					t.Fatalf("field %d = %v, want %s (%s, repeated=%v)", i+1, f, name, c.kinds[i], repeated)
				}
				switch name {
				case "effect":
					if f.Enum().FullName() != "alonabot.v1.ToolEffect" || f.HasPresence() || f.ContainingOneof() != nil {
						t.Errorf("%s should be singular ToolEffect without presence, got %v", name, f)
					}
				case "tools":
					if f.Message().FullName() != "alonabot.v1.ToolInfo" {
						t.Errorf("%s message = %s, want ToolInfo", name, f.Message().FullName())
					}
				case "operations":
					if f.Message().FullName() != "alonabot.v1.ToolOperationSpec" {
						t.Errorf("operations message = %s, want ToolOperationSpec", f.Message().FullName())
					}
				case "policies":
					if f.Message().FullName() != "alonabot.v1.ToolOperationPolicy" {
						t.Errorf("policies message = %s, want ToolOperationPolicy", f.Message().FullName())
					}
				case "access":
					if _, tool := c.message.(*pb.ToolSpec); tool && f.Enum().FullName() != "alonabot.v1.ToolAccess" {
						t.Errorf("ToolSpec.access enum = %s, want ToolAccess", f.Enum().FullName())
					}
				case "context":
					if f.Message().FullName() != "alonabot.v1.InvocationContext" {
						t.Errorf("ToolInvocation.context message = %s, want InvocationContext", f.Message().FullName())
					}
				case "default_policy", "policy":
					if f.Enum().FullName() != "alonabot.v1.ToolPolicy" {
						t.Errorf("%s enum = %s, want ToolPolicy", name, f.Enum().FullName())
					}
				}
			}
		})
	}
}

// TestHTTPAuthModeNumbers 固定 HTTP 认证模式的线上编号。
func TestHTTPAuthModeNumbers(t *testing.T) {
	values := pb.HttpAuthMode(0).Descriptor().Values()
	names := []protoreflect.Name{"HTTP_AUTH_MODE_UNSPECIFIED", "HTTP_AUTH_MODE_CORE_SESSION", "HTTP_AUTH_MODE_CALLBACK_STATE", "HTTP_AUTH_MODE_CALLBACK_SIGNATURE", "HTTP_AUTH_MODE_CALLBACK_NONCE", "HTTP_AUTH_MODE_PLATFORM_TOKEN", "HTTP_AUTH_MODE_STATIC"}
	if values.Len() != len(names) {
		t.Fatalf("HttpAuthMode has %d values, want %d", values.Len(), len(names))
	}
	for i, name := range names {
		value := values.ByNumber(protoreflect.EnumNumber(i))
		if value == nil || value.Name() != name {
			t.Errorf("HttpAuthMode value %d should be %s, got %v", i, name, value)
		}
	}
}

// TestActionFieldNumbers 固定动作声明与两段服务载荷的编号、类型和重复性。
func TestActionFieldNumbers(t *testing.T) {
	for _, tc := range []struct {
		message proto.Message
		names   []protoreflect.Name
		kinds   []protoreflect.Kind
	}{
		{&pb.ActionDeclaration{}, []protoreflect.Name{"name", "version", "scope", "params_schema_json", "result_schema_json", "description", "example_json", "effect"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.Uint32Kind, protoreflect.EnumKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.EnumKind}},
		{&pb.ActionRequest{}, []protoreflect.Name{"to", "adapter_instance_id", "name", "version", "params_json", "use_default_target", "resolve_scope", "registry_epoch", "expected_account"}, []protoreflect.Kind{protoreflect.MessageKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.Uint32Kind, protoreflect.StringKind, protoreflect.BoolKind, protoreflect.BoolKind, protoreflect.Uint64Kind, protoreflect.StringKind}},
		{&pb.AdapterActionRequest{}, []protoreflect.Name{"instance_id", "target", "name", "version", "params_json", "instance_generation"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.MessageKind, protoreflect.StringKind, protoreflect.Uint32Kind, protoreflect.StringKind, protoreflect.Uint64Kind}},
		{&pb.ActionResponse{}, []protoreflect.Name{"result_json"}, []protoreflect.Kind{protoreflect.StringKind}},
	} {
		descriptor := tc.message.ProtoReflect().Descriptor()
		fields := descriptor.Fields()
		if fields.Len() != len(tc.names) {
			t.Errorf("%s field count = %d", descriptor.Name(), fields.Len())
		}
		for i, name := range tc.names {
			f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
			if f == nil || f.Name() != name || f.Kind() != tc.kinds[i] || f.IsList() || f.HasPresence() != (tc.kinds[i] == protoreflect.MessageKind) || f.ContainingOneof() != nil {
				t.Errorf("%s field %d should be singular %s %s, got %v", descriptor.Name(), i+1, tc.kinds[i], name, f)
			}
			if f != nil && f.Kind() == protoreflect.MessageKind && f.Message().FullName() != "alonabot.v1.Target" {
				t.Errorf("%s.%s target type = %v", descriptor.Name(), name, f.Message().FullName())
			}
			if f != nil && f.Kind() == protoreflect.EnumKind && f.Enum().FullName() != map[protoreflect.Name]protoreflect.FullName{"scope": "alonabot.v1.ActionScope", "effect": "alonabot.v1.ToolEffect"}[name] {
				t.Errorf("%s.%s scope type = %v", descriptor.Name(), name, f.Enum().FullName())
			}
		}
	}
	field := (&pb.AdapterDescriptor{}).ProtoReflect().Descriptor().Fields().ByNumber(6)
	if field == nil || field.Name() != "actions" || field.Kind() != protoreflect.MessageKind || !field.IsList() || field.Message().FullName() != "alonabot.v1.ActionDeclaration" {
		t.Errorf("AdapterDescriptor field 6 should be repeated ActionDeclaration actions, got %v", field)
	}
}

// TestTextSegmentFieldNumbers 固定文本、实体和 Core Markdown 归属的编号，保留旧格式字段。
func TestTextSegmentFieldNumbers(t *testing.T) {
	d := (&pb.TextSegment{}).ProtoReflect().Descriptor()
	fields := d.Fields()
	for number, name := range map[protoreflect.FieldNumber]protoreflect.Name{1: "text", 3: "entities", 4: "core_markdown"} {
		if field := fields.ByNumber(number); field == nil || field.Name() != name {
			t.Errorf("TextSegment field %d should be %s, got %v", number, name, field)
		}
	}
	if fields.Len() != 3 {
		t.Errorf("TextSegment field count = %d, want 3", fields.Len())
	}
	if fields.ByNumber(2) != nil || fields.ByName("format") != nil || !d.ReservedRanges().Has(2) || !d.ReservedNames().Has("format") {
		t.Error("TextSegment field format (2) must be removed and reserved")
	}
}

// TestCaptionEntityWireNumbers 固定说明实体的字段号和引用类型，供独立发布的组件互通。
func TestCaptionEntityWireNumbers(t *testing.T) {
	for segment, number := range map[proto.Message]protoreflect.FieldNumber{
		&pb.ImageSegment{}: 4, &pb.VideoSegment{}: 4, &pb.VoiceSegment{}: 4, &pb.FileSegment{}: 5,
	} {
		field := segment.ProtoReflect().Descriptor().Fields().ByNumber(number)
		if field == nil || field.Name() != "caption_entities" || !field.IsList() || field.Kind() != protoreflect.MessageKind || field.Message().FullName() != "alonabot.v1.TextEntity" {
			t.Errorf("%T field %d = %v", segment, number, field)
		}
	}
	if pb.EntityType_ENTITY_TYPE_BLOCKQUOTE != 10 || pb.EntityType_ENTITY_TYPE_EXPANDABLE_BLOCKQUOTE != 11 {
		t.Error("blockquote entity numbers changed")
	}
}

// TestMessageSegmentFieldNumbers 固定消息片段、节点查询和会话字段的追加编号。
func TestMessageSegmentFieldNumbers(t *testing.T) {
	for _, c := range []struct {
		message  proto.Message
		number   protoreflect.FieldNumber
		name     protoreflect.Name
		kind     protoreflect.Kind
		optional bool
		typeName protoreflect.FullName
	}{
		{&pb.Segment{}, 10, "voice", protoreflect.MessageKind, false, "alonabot.v1.VoiceSegment"},
		{&pb.Segment{}, 11, "markdown", protoreflect.MessageKind, false, "alonabot.v1.MarkdownSegment"},
		{&pb.MarkdownSegment{}, 1, "content", protoreflect.StringKind, false, ""},
		{&pb.ForwardItem{}, 4, "occurred_at_unix_ms", protoreflect.Int64Kind, false, ""},
		{&pb.ReferenceSegment{}, 3, "snapshot", protoreflect.MessageKind, false, "alonabot.v1.ForwardItem"},
		{&pb.ReadNodesRequest{}, 1, "to", protoreflect.MessageKind, false, "alonabot.v1.Target"},
		{&pb.ReadNodesRequest{}, 2, "segment", protoreflect.MessageKind, false, "alonabot.v1.ForwardSegment"},
		{&pb.AdapterReadNodesRequest{}, 1, "instance_id", protoreflect.StringKind, false, ""},
		{&pb.AdapterReadNodesRequest{}, 2, "target", protoreflect.MessageKind, false, "alonabot.v1.Target"},
		{&pb.AdapterReadNodesRequest{}, 3, "segment", protoreflect.MessageKind, false, "alonabot.v1.ForwardSegment"},
		{&pb.AdapterReadNodesRequest{}, 4, "instance_generation", protoreflect.Uint64Kind, false, ""},
		{&pb.VoiceSegment{}, 1, "source", protoreflect.MessageKind, false, "alonabot.v1.MediaSource"},
		{&pb.VoiceSegment{}, 2, "duration_ms", protoreflect.Uint64Kind, true, ""},
		{&pb.VoiceSegment{}, 3, "caption", protoreflect.StringKind, true, ""},
		{&pb.ForwardItem{}, 3, "platform_message_id", protoreflect.StringKind, true, ""},
		{&pb.ForwardSegment{}, 2, "platform_forward_id", protoreflect.StringKind, true, ""},
		{&pb.Button{}, 5, "url", protoreflect.StringKind, true, ""},
		{&pb.Event{}, 15, "chat_type", protoreflect.EnumKind, false, "alonabot.v1.ChatType"},
		{&pb.Event{}, 16, "chat_title", protoreflect.StringKind, true, ""},
	} {
		f := c.message.ProtoReflect().Descriptor().Fields().ByNumber(c.number)
		if f == nil || f.Name() != c.name || f.Kind() != c.kind || f.HasOptionalKeyword() != c.optional || f.IsList() {
			t.Errorf("%T field %d = %v", c.message, c.number, f)
			continue
		}
		if c.kind == protoreflect.MessageKind && f.Message().FullName() != c.typeName || c.kind == protoreflect.EnumKind && f.Enum().FullName() != c.typeName {
			t.Errorf("field type = %v", f)
		}
		if c.name == "voice" || c.name == "markdown" {
			if f.ContainingOneof() == nil || f.ContainingOneof().Name() != "data" {
				t.Errorf("%s oneof = %v", c.name, f.ContainingOneof())
			}
		} else if f.ContainingOneof() != nil && !f.ContainingOneof().IsSynthetic() {
			t.Errorf("unexpected oneof = %v", f)
		}
		if f.HasPresence() != (c.kind == protoreflect.MessageKind || c.optional) {
			t.Errorf("presence = %v", f)
		}
	}
}

// TestTaskFieldNumbers 固定动态任务的编号、分支、类型和 optional presence。
func TestTaskFieldNumbers(t *testing.T) {
	for _, c := range []struct {
		message  proto.Message
		names    []string
		kinds    []protoreflect.Kind
		optional map[int]bool
	}{
		{&pb.TaskSpec{}, []string{"name"}, []protoreflect.Kind{protoreflect.StringKind}, nil},
		{&pb.TaskTrigger{}, []string{"at_unix_ms", "interval_ms", "cron", "timezone"}, []protoreflect.Kind{protoreflect.Int64Kind, protoreflect.Uint64Kind, protoreflect.StringKind, protoreflect.StringKind}, nil},
		{&pb.TaskSetRequest{}, []string{"task_name", "key", "trigger", "payload_json"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.MessageKind, protoreflect.StringKind}, nil},
		{&pb.TaskSetResponse{}, []string{"next_at_unix_ms"}, []protoreflect.Kind{protoreflect.Int64Kind}, nil},
		{&pb.TaskCancelRequest{}, []string{"task_name", "key"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind}, nil},
		{&pb.TaskCancelResponse{}, nil, nil, nil},
		{&pb.TaskListRequest{}, []string{"task_name", "after_key"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind}, map[int]bool{2: true}},
		{&pb.TaskInstance{}, []string{"key", "trigger", "payload_json", "next_at_unix_ms"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.MessageKind, protoreflect.StringKind, protoreflect.Int64Kind}, map[int]bool{4: true}},
		{&pb.TaskListResponse{}, []string{"instances", "next_after_key"}, []protoreflect.Kind{protoreflect.MessageKind, protoreflect.StringKind}, map[int]bool{2: true}},
		{&pb.JobPauseRequest{}, []string{"job_id"}, []protoreflect.Kind{protoreflect.StringKind}, nil},
		{&pb.JobPauseResponse{}, nil, nil, nil},
		{&pb.JobResumeRequest{}, []string{"job_id"}, []protoreflect.Kind{protoreflect.StringKind}, nil},
		{&pb.JobResumeResponse{}, nil, nil, nil},
		{&pb.JobStatusRequest{}, []string{"job_id"}, []protoreflect.Kind{protoreflect.StringKind}, nil},
		{&pb.JobStatusResponse{}, []string{"paused", "last_at_unix_ms", "next_at_unix_ms"}, []protoreflect.Kind{protoreflect.BoolKind, protoreflect.Int64Kind, protoreflect.Int64Kind}, map[int]bool{2: true, 3: true}},
		{&pb.ScheduledPayload{}, []string{"job_id", "run_id", "scheduled_at_unix_ms", "task_name", "task_key", "task_payload_json"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.Int64Kind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind}, nil},
	} {
		fields := c.message.ProtoReflect().Descriptor().Fields()
		if fields.Len() != len(c.names) {
			t.Fatalf("%T fields = %d, want %d", c.message, fields.Len(), len(c.names))
		}
		for i, name := range c.names {
			f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
			if f == nil || string(f.Name()) != name || f.Kind() != c.kinds[i] || f.HasOptionalKeyword() != c.optional[i+1] {
				t.Fatalf("%T field %d = %v", c.message, i+1, f)
			}
			list := false
			if _, ok := c.message.(*pb.TaskListResponse); ok && i == 0 {
				list = true
			}
			oneof := false
			if _, ok := c.message.(*pb.TaskTrigger); ok && i < 3 {
				oneof = true
				if f.ContainingOneof() == nil || f.ContainingOneof().Name() != "trigger" {
					t.Fatalf("TaskTrigger oneof = %v", f)
				}
			}
			if f.IsList() != list || f.HasPresence() != (c.optional[i+1] || oneof || (c.kinds[i] == protoreflect.MessageKind && !list)) {
				t.Errorf("%T field %s presence/cardinality = %v", c.message, name, f)
			}
		}
	}
	f := (&pb.RouteDescriptor{}).ProtoReflect().Descriptor().Fields().ByNumber(18)
	if f == nil || f.Name() != "task" || f.Message().FullName() != "alonabot.v1.TaskSpec" || f.ContainingOneof().Name() != "spec" {
		t.Fatalf("RouteDescriptor task = %v", f)
	}
}

// TestPageTitleFieldNumber 固定 HTTP 页面标题的字段编号与类型。
func TestPageTitleFieldNumber(t *testing.T) {
	field := (&pb.RouteDescriptor{}).ProtoReflect().Descriptor().Fields().ByNumber(19)
	if field == nil || field.Name() != "page_title" || field.Kind() != protoreflect.StringKind || field.IsList() || field.HasPresence() || field.ContainingOneof() != nil {
		t.Fatalf("RouteDescriptor field 19 should be string page_title, got %v", field)
	}
}

// TestPagePurposeFieldNumber 固定 HTTP 页面用途的字段编号与类型。
func TestPagePurposeFieldNumber(t *testing.T) {
	field := (&pb.RouteDescriptor{}).ProtoReflect().Descriptor().Fields().ByNumber(20)
	if field == nil || field.Name() != "page_purpose" || field.Kind() != protoreflect.StringKind || field.IsList() || field.HasPresence() || field.ContainingOneof() != nil {
		t.Fatalf("RouteDescriptor field 20 should be string page_purpose, got %v", field)
	}
}

// TestCommandListFieldNumbers 固定命令列表及其复用字段的编号、类型、列表与 presence。
func TestCommandListFieldNumbers(t *testing.T) {
	for _, tc := range []struct {
		message  proto.Message
		names    []protoreflect.Name
		kinds    []protoreflect.Kind
		lists    map[int]bool
		optional map[int]bool
		messages map[int]protoreflect.FullName
	}{
		{message: &pb.CommandListRequest{}},
		{message: &pb.CommandAvailabilityRequest{}, names: []protoreflect.Name{"context", "route_ids"}, kinds: []protoreflect.Kind{protoreflect.MessageKind, protoreflect.StringKind}, lists: map[int]bool{2: true}, messages: map[int]protoreflect.FullName{1: "alonabot.v1.InvocationContext"}},
		{message: &pb.ToolVisibilityRequest{}, names: []protoreflect.Name{"context", "route_ids"}, kinds: []protoreflect.Kind{protoreflect.MessageKind, protoreflect.StringKind}, lists: map[int]bool{2: true}, messages: map[int]protoreflect.FullName{1: "alonabot.v1.InvocationContext"}},
		{message: &pb.CommandAvailabilityResponse{}, names: []protoreflect.Name{"available"}, kinds: []protoreflect.Kind{protoreflect.BoolKind}, lists: map[int]bool{1: true}},
		{message: &pb.ToolVisibilityResponse{}, names: []protoreflect.Name{"always_visible"}, kinds: []protoreflect.Kind{protoreflect.BoolKind}, lists: map[int]bool{1: true}},
		{message: &pb.CommandListResponse{}, names: []protoreflect.Name{"commands"}, kinds: []protoreflect.Kind{protoreflect.MessageKind}, lists: map[int]bool{1: true}, messages: map[int]protoreflect.FullName{1: "alonabot.v1.CommandInfo"}},
		{message: &pb.CommandInfo{}, names: []protoreflect.Name{"plugin_id", "route_id", "path", "aliases", "description", "plugin_name", "plugin_description", "params"}, kinds: []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.MessageKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.MessageKind}, lists: map[int]bool{3: true, 4: true, 8: true}, optional: map[int]bool{5: true, 6: true, 7: true}, messages: map[int]protoreflect.FullName{4: "alonabot.v1.CommandAlias", 8: "alonabot.v1.CommandInfo.CommandParam"}},
		{message: &pb.CommandInfo_CommandParam{}, names: []protoreflect.Name{"name", "optional", "variadic"}, kinds: []protoreflect.Kind{protoreflect.StringKind, protoreflect.BoolKind, protoreflect.BoolKind}},
		{message: &pb.CommandAlias{}, names: []protoreflect.Name{"path"}, kinds: []protoreflect.Kind{protoreflect.StringKind}, lists: map[int]bool{1: true}},
	} {
		fields := tc.message.ProtoReflect().Descriptor().Fields()
		if fields.Len() != len(tc.names) {
			t.Fatalf("%T field count = %d, want %d", tc.message, fields.Len(), len(tc.names))
		}
		for i, name := range tc.names {
			number := i + 1
			f := fields.ByNumber(protoreflect.FieldNumber(number))
			cardinality := protoreflect.Optional
			if tc.lists[number] {
				cardinality = protoreflect.Repeated
			}
			presence := tc.optional[number] || tc.kinds[i] == protoreflect.MessageKind && !tc.lists[number]
			if f == nil || f.Name() != name || f.Kind() != tc.kinds[i] || f.Cardinality() != cardinality || f.HasOptionalKeyword() != tc.optional[number] || f.HasPresence() != presence {
				t.Fatalf("%T field %d = %v", tc.message, number, f)
			}
			if want := tc.messages[number]; want != "" && f.Message().FullName() != want {
				t.Errorf("%T.%s message = %s, want %s", tc.message, name, f.Message().FullName(), want)
			}
			if f.ContainingOneof() != nil && !f.ContainingOneof().IsSynthetic() {
				t.Errorf("%T.%s unexpected oneof = %v", tc.message, name, f)
			}
		}
	}
	f := (&pb.CommandSpec{}).ProtoReflect().Descriptor().Fields().ByNumber(13)
	if f == nil || f.Name() != "description" || f.Kind() != protoreflect.StringKind || f.Cardinality() != protoreflect.Optional || !f.HasOptionalKeyword() || !f.HasPresence() {
		t.Fatalf("CommandSpec field 13 should be optional string description, got %v", f)
	}
}

// TestPackageServiceFieldNumbers 固定包服务及包目录的协议字段编号。
func TestPackageServiceFieldNumbers(t *testing.T) {
	for _, c := range []struct {
		message  proto.Message
		names    []protoreflect.Name
		kinds    []protoreflect.Kind
		lists    map[int]bool
		messages map[int]protoreflect.FullName
	}{
		{message: &pb.PackageListRequest{}},
		{message: &pb.PackageInfo{}, names: []protoreflect.Name{"id", "name", "version", "role", "enabled", "source"}, kinds: []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.BoolKind, protoreflect.StringKind}},
		{message: &pb.PackageListResponse{}, names: []protoreflect.Name{"packages"}, kinds: []protoreflect.Kind{protoreflect.MessageKind}, lists: map[int]bool{1: true}, messages: map[int]protoreflect.FullName{1: "alonabot.v1.PackageInfo"}},
		{message: &pb.PackageInstallRequest{}, names: []protoreflect.Name{"source"}, kinds: []protoreflect.Kind{protoreflect.StringKind}},
		{message: &pb.PackageInstallResponse{}, names: []protoreflect.Name{"package", "affected"}, kinds: []protoreflect.Kind{protoreflect.MessageKind, protoreflect.StringKind}, lists: map[int]bool{2: true}, messages: map[int]protoreflect.FullName{1: "alonabot.v1.PackageInfo"}},
	} {
		fields := c.message.ProtoReflect().Descriptor().Fields()
		if fields.Len() != len(c.names) {
			t.Fatalf("%T fields=%d want %d", c.message, fields.Len(), len(c.names))
		}
		for index, name := range c.names {
			number := index + 1
			field := fields.ByNumber(protoreflect.FieldNumber(number))
			if field == nil || field.Name() != name || field.Kind() != c.kinds[index] || field.IsList() != c.lists[number] {
				t.Fatalf("%T field %d=%v", c.message, number, field)
			}
			if want := c.messages[number]; want != "" && field.Message().FullName() != want {
				t.Fatalf("%T field %d message=%v", c.message, number, field.Message().FullName())
			}
		}
	}
	field := (&pb.Bootstrap{}).ProtoReflect().Descriptor().Fields().ByNumber(15)
	if field == nil || field.Name() != "package_dir" || field.Kind() != protoreflect.StringKind || field.HasPresence() || field.IsList() {
		t.Fatalf("Bootstrap field 15=%v", field)
	}
}

// TestProfileFieldNumbers 固定配置文件服务载荷和可信上下文的追加编号。
func TestProfileFieldNumbers(t *testing.T) {
	for _, c := range []struct {
		message proto.Message
		names   []protoreflect.Name
		kinds   []protoreflect.Kind
	}{
		{&pb.InvocationContext{}, []protoreflect.Name{"actor", "default_target", "scopes", "plugin_chain", "send_forbidden", "command_consumed", "profile_id", "chat_type"}, []protoreflect.Kind{protoreflect.MessageKind, protoreflect.MessageKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.BoolKind, protoreflect.BoolKind, protoreflect.StringKind, protoreflect.EnumKind}},
		{&pb.ProfileSummary{}, []protoreflect.Name{"id", "name", "sessions"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.Uint64Kind}},
		{&pb.ProfileListRequest{}, nil, nil},
		{&pb.ProfileListResponse{}, []protoreflect.Name{"profiles"}, []protoreflect.Kind{protoreflect.MessageKind}},
		{&pb.ProfileCurrentRequest{}, nil, nil},
		{&pb.ProfileCurrentResponse{}, []protoreflect.Name{"profile"}, []protoreflect.Kind{protoreflect.MessageKind}},
		{&pb.ProfileAssignRequest{}, []protoreflect.Name{"profile_id"}, []protoreflect.Kind{protoreflect.StringKind}},
		{&pb.ProfileAssignResponse{}, nil, nil},
		{&pb.ProfileSetRequest{}, []protoreflect.Name{"path", "value_json"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind}},
		{&pb.ProfileSetResponse{}, []protoreflect.Name{"profile", "reloading"}, []protoreflect.Kind{protoreflect.MessageKind, protoreflect.BoolKind}},
		{&pb.ProfileSetOverridesRequest{}, []protoreflect.Name{"profile_overrides_json"}, []protoreflect.Kind{protoreflect.StringKind}},
		{&pb.ProfileSetOverridesResponse{}, nil, nil},
		{&pb.ProfileReplaceFieldRequest{}, []protoreflect.Name{"path", "old_value_json", "new_value_json", "admin_grant"}, []protoreflect.Kind{protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind, protoreflect.StringKind}},
		{&pb.ProfileReplaceFieldResponse{}, []protoreflect.Name{"updated_profiles", "updated_base", "updated_pending"}, []protoreflect.Kind{protoreflect.MessageKind, protoreflect.BoolKind, protoreflect.BoolKind}},
	} {
		fields := c.message.ProtoReflect().Descriptor().Fields()
		if fields.Len() != len(c.names) {
			t.Fatalf("%T fields = %d, want %d", c.message, fields.Len(), len(c.names))
		}
		for i, name := range c.names {
			field := fields.ByNumber(protoreflect.FieldNumber(i + 1))
			if field == nil || field.Name() != name || field.Kind() != c.kinds[i] {
				t.Fatalf("%T field %d = %v", c.message, i+1, field)
			}
		}
	}
	field := (&pb.InvocationContext{}).ProtoReflect().Descriptor().Fields().ByNumber(8)
	if field.Enum().FullName() != "alonabot.v1.ChatType" || field.HasPresence() || field.IsList() || field.ContainingOneof() != nil {
		t.Fatalf("InvocationContext field 8 should be singular ChatType chat_type, got %v", field)
	}
	field = (&pb.Bootstrap{}).ProtoReflect().Descriptor().Fields().ByNumber(14)
	if field == nil || field.Name() != "profile_overrides_json" || field.Kind() != protoreflect.StringKind || field.HasPresence() || field.IsList() {
		t.Fatalf("Bootstrap field 14 = %v", field)
	}
	field = (&pb.ProfileListResponse{}).ProtoReflect().Descriptor().Fields().ByNumber(1)
	if !field.IsList() || field.Message().FullName() != "alonabot.v1.ProfileSummary" {
		t.Fatalf("profiles = %v", field)
	}
}

// TestConfigCorrectionFieldNumbers 固定校正记录编号并保留已删除配置版本的编号和名称。
func TestConfigCorrectionFieldNumbers(t *testing.T) {
	bootstrap := (&pb.Bootstrap{}).ProtoReflect().Descriptor()
	register := (&pb.Register{}).ProtoReflect().Descriptor()
	for _, check := range []struct {
		descriptor protoreflect.MessageDescriptor
		number     protoreflect.FieldNumber
		name       protoreflect.Name
	}{
		{bootstrap, 4, "previous_config_version"},
		{bootstrap, 5, "target_config_version"},
		{register, 4, "candidate_config_version"},
	} {
		if !check.descriptor.ReservedRanges().Has(check.number) || !check.descriptor.ReservedNames().Has(check.name) {
			t.Errorf("%s must reserve %d and %s", check.descriptor.Name(), check.number, check.name)
		}
	}
	field := register.Fields().ByNumber(8)
	if field == nil || field.Name() != "config_corrections" || !field.IsList() || field.Message().Name() != "ConfigCorrection" {
		t.Fatalf("Register field 8 should be repeated ConfigCorrection config_corrections, got %v", field)
	}
	for i, name := range []protoreflect.Name{"path", "reason", "original_json"} {
		field := (&pb.ConfigCorrection{}).ProtoReflect().Descriptor().Fields().ByNumber(protoreflect.FieldNumber(i + 1))
		if field == nil || field.Name() != name || field.Kind() != protoreflect.StringKind {
			t.Errorf("ConfigCorrection field %d should be string %s, got %v", i+1, name, field)
		}
	}
}

// TestReadNodesResponseFieldNumbers 固定节点响应的字段编号、类型和 repeated 语义。
func TestReadNodesResponseFieldNumbers(t *testing.T) {
	fields := (&pb.ReadNodesResponse{}).ProtoReflect().Descriptor().Fields()
	field := fields.ByNumber(1)
	if fields.Len() != 1 || field == nil || field.Name() != "items" || field.Kind() != protoreflect.MessageKind || !field.IsList() || field.Message().FullName() != "alonabot.v1.ForwardItem" {
		t.Fatalf("ReadNodesResponse.items = %v", field)
	}
}

// TestServiceTransportFieldNumbers 固定发现、流式关联及增量消息的线上字段号。
func TestServiceTransportFieldNumbers(t *testing.T) {
	for _, c := range []struct {
		message proto.Message
		names   []protoreflect.Name
	}{
		{&pb.ServiceDiscoverRequest{}, []protoreflect.Name{"input_schema_id", "input_schema_version", "output_schema_id", "output_schema_version"}},
		{&pb.ServiceDescriptor{}, []protoreflect.Name{"target", "plugin_id", "route"}},
		{&pb.ServiceDiscoverResponse{}, []protoreflect.Name{"services"}},
		{&pb.ServiceStreamCallRequest{}, []protoreflect.Name{"target", "stream_id", "encoding", "schema_id", "schema_version", "payload"}},
		{&pb.ServiceStreamDeltaRequest{}, []protoreflect.Name{"stream_id", "sequence", "encoding", "schema_id", "schema_version", "payload"}},
		{&pb.ServiceStreamDeltaResponse{}, nil},
	} {
		fields := c.message.ProtoReflect().Descriptor().Fields()
		if fields.Len() != len(c.names) {
			t.Fatalf("%T fields = %d", c.message, fields.Len())
		}
		for i, name := range c.names {
			f := fields.ByNumber(protoreflect.FieldNumber(i + 1))
			kind := protoreflect.StringKind
			switch name {
			case "input_schema_version", "output_schema_version", "schema_version":
				kind = protoreflect.Uint32Kind
			case "sequence":
				kind = protoreflect.Uint64Kind
			case "encoding":
				kind = protoreflect.EnumKind
			case "payload":
				kind = protoreflect.BytesKind
			case "route", "services":
				kind = protoreflect.MessageKind
			}
			if f == nil || f.Name() != name || f.Kind() != kind || f.IsList() != (name == "services") {
				t.Errorf("%T field %d = %v", c.message, i+1, f)
			}
		}
	}
	f := (&pb.ServiceInvocation{}).ProtoReflect().Descriptor().Fields().ByNumber(7)
	if f == nil || f.Name() != "stream_id" || f.Kind() != protoreflect.StringKind {
		t.Errorf("ServiceInvocation stream_id = %v", f)
	}
}

// TestAdapterOperationCatalogFieldNumber 固定目录重复操作字段的编号与类型。
func TestAdapterOperationCatalogFieldNumber(t *testing.T) {
	field := (&pb.AdapterOperationsResponse{}).ProtoReflect().Descriptor().Fields().ByNumber(1)
	if field == nil || field.Name() != "operations" || !field.IsList() || field.Kind() != protoreflect.MessageKind || field.Message().FullName() != "alonabot.v1.ActionDeclaration" {
		t.Fatalf("unexpected operation catalog field: %v", field)
	}
}

// TestKeepSegmentIndexesFieldNumber 固定严格原片段回执请求的字段号、类型和零值兼容性。
func TestKeepSegmentIndexesFieldNumber(t *testing.T) {
	field := (&pb.SendRequest{}).ProtoReflect().Descriptor().Fields().ByNumber(3)
	if field == nil || field.Name() != "keep_segment_indexes" || field.Kind() != protoreflect.BoolKind || field.HasPresence() || field.IsList() {
		t.Fatalf("SendRequest field 3 = %v", field)
	}
}

// TestAdapterDeliveryWire 保留旧字段编号并验证空游标不等同于省略游标。
func TestAdapterDeliveryWire(t *testing.T) {
	request := (&pb.AdapterDeliverRequest{}).ProtoReflect().Descriptor()
	for i, name := range []string{"event", "cursor"} {
		if !request.ReservedRanges().Has(2+protoreflect.FieldNumber(i)) || !request.ReservedNames().Has(protoreflect.Name(name)) {
			t.Errorf("old adapter delivery field %s is not reserved", name)
		}
	}
	if fields := request.Fields(); fields.ByNumber(4).Name() != "events" || !fields.ByNumber(4).IsList() ||
		fields.ByNumber(5).Name() != "update_cursor" || !fields.ByNumber(5).HasPresence() ||
		fields.ByNumber(6).Name() != "instance_generation" {
		t.Fatal("unexpected batch fields")
	}
	response := (&pb.AdapterDeliverResponse{}).ProtoReflect().Descriptor()
	if !response.ReservedRanges().Has(1) || !response.ReservedNames().Has("accepted") ||
		response.Fields().ByNumber(2).Name() != "admissions" || !response.Fields().ByNumber(2).IsList() {
		t.Fatal("unexpected admission fields")
	}
	for _, cursor := range [][]byte{nil, {}, {0}} {
		raw, err := proto.Marshal(&pb.AdapterDeliverRequest{UpdateCursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		var decoded pb.AdapterDeliverRequest
		if err := proto.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if (decoded.UpdateCursor == nil) != (cursor == nil) || !bytes.Equal(decoded.UpdateCursor, cursor) {
			t.Fatalf("cursor changed after encoding: got %#v, want %#v", decoded.UpdateCursor, cursor)
		}
	}
}
