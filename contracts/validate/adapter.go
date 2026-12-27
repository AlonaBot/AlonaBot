package validate

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/google/jsonschema-go/jsonschema"
)

// AdapterRegister 校验组件启动时提交的 Adapter 声明。
// 声明必须与已安装的 Adapter 身份一致，不能混入其他组件角色的字段。
// 消息格式按名称和版本查重，事件只按名称查重。
// 消息格式至少要声明接收或发送，允许同时声明两个方向。事件必须选定会话或账号。
// 校验失败时拒绝整份声明；校验成功也不会授予账号执行动作的权限。
func AdapterRegister(r *pb.Register, adapterID string) error {
	// 1. 先确认这份注册确实属于已安装的 Adapter。
	// 不允许插件专用的迁移或事件路由混入，再继续检查平台声明。
	descriptor := r.GetAdapter()
	if descriptor == nil || descriptor.GetAdapterId() != adapterID {
		return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter descriptor does not match installation")
	}
	if r.GetMigration().GetMode() != pb.MigrationMode_MIGRATION_MODE_NONE {
		return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter registration contains migration")
	}
	for _, route := range r.GetRoutes() {
		if route.GetKind() != pb.RouteKind_ROUTE_KIND_HTTP {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter registration contains non-HTTP plugin routes")
		}
	}
	if err := register(r, true); err != nil {
		return err
	}

	// 2. 建立后续消息目录可引用的能力和扩展格式。
	// 扩展必须声明收发方向；先解析 Schema 并检查示例，再接纳这个格式。
	if err := Capabilities(descriptor.GetCapabilities()); err != nil {
		return err
	}
	capabilities := make(map[string]bool)
	for _, capability := range descriptor.GetCapabilities() {
		name := capability.GetName()
		if capabilities[name] {
			return errf(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "duplicate adapter capability %q", name)
		}
		capabilities[name] = true
	}
	type extensionKey struct {
		name    string
		version uint32
	}
	extensions := make(map[extensionKey]bool)
	for _, extension := range descriptor.GetExtensions() {
		key := extensionKey{extension.GetName(), extension.GetVersion()}
		if !strings.HasPrefix(key.name, adapterID+".") || !IsAdapterEventType(key.name) {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter extension name %q", key.name)
		}
		if extensions[key] {
			return errf(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "duplicate adapter extension %q version %d", key.name, key.version)
		}
		if key.version == 0 {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter extension %q has no version", key.name)
		}
		if !extension.Inbound && !extension.Outbound {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter extension %q has no message direction", key.name)
		}
		resolved, err := ResolveExtensionSchema(key.name, extension.GetSchemaJson())
		if err != nil {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "%v", err)
		}
		if example := extension.GetExampleJson(); example != "" {
			if err := ExtensionPayload(resolved, example); err != nil {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "validate adapter extension %q example: %v", key.name, err)
			}
		}
		extensions[key] = true
	}

	// 3. 确认权限声明可以交给 Core 计算权限关系。
	// 权限可以引用后面的条目，但引用必须存在，且不能形成环。
	if err := AdapterPermissions(descriptor); err != nil {
		return err
	}

	// 4. 建立实例上报事件时要用的规则。
	// 同一事件名只登记一次；先确定会话范围并解析载荷 Schema。
	events := make(map[string]bool)
	for _, event := range descriptor.GetEvents() {
		name := event.GetName()
		if !strings.HasPrefix(name, adapterID+".") || !IsAdapterEventType(name) {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter event name %q", name)
		}
		if events[name] {
			return errf(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "duplicate adapter event %q", name)
		}
		events[name] = true
		if event.GetVersion() == 0 {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter event %q has no version", name)
		}
		if event.Scope != pb.EventScope_EVENT_SCOPE_CHAT && event.Scope != pb.EventScope_EVENT_SCOPE_ACCOUNT {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter event %q has no valid scope", name)
		}
		if !IsJSONObject([]byte(event.GetSchemaJson())) {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter event %q schema_json is not a JSON object", name)
		}
		if _, err := ResolveExtensionSchema(name, event.GetSchemaJson()); err != nil {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "resolve adapter event %q schema: %v", name, err)
		}
	}

	// 5. 验证可供客户端发现的动作声明。
	// 名称与版本一起标识动作；参数和结果的 Schema 都必须能解析。
	actions := make(map[extensionKey]bool)
	for _, action := range descriptor.GetActions() {
		key := extensionKey{action.GetName(), action.GetVersion()}
		if !strings.HasPrefix(key.name, adapterID+".") || !IsAdapterEventType(key.name) || key.version == 0 {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter action %q version %d", key.name, key.version)
		}
		if actions[key] {
			return errf(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "duplicate adapter action %q version %d", key.name, key.version)
		}
		actions[key] = true
		if action.GetScope() != pb.ActionScope_ACTION_SCOPE_CHAT && action.GetScope() != pb.ActionScope_ACTION_SCOPE_ACCOUNT {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter action %q scope", key.name)
		}
		if _, known := pb.ToolEffect_name[int32(action.GetEffect())]; !known {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter action %q effect", key.name)
		}
		if permission := action.GetPermission(); permission != nil {
			// 动作权限只接受用户条件；未识别的条件须拒绝，不能当作不限制。
			if valid, _ := permissionNode(permission, false, false); !valid || unknownFields(permission.ProtoReflect()) {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter action %q permission", key.name)
			}
		}
		if allowed := action.GetAllowedChatTypes(); len(allowed) > 0 {
			if action.GetScope() != pb.ActionScope_ACTION_SCOPE_CHAT {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter action %q allowed_chat_types requires chat scope", key.name)
			}
			seenTypes := make(map[pb.ChatType]bool, len(allowed))
			for _, chatType := range allowed {
				switch chatType {
				case pb.ChatType_CHAT_TYPE_PRIVATE, pb.ChatType_CHAT_TYPE_GROUP, pb.ChatType_CHAT_TYPE_CHANNEL:
				default:
					return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter action %q chat type %d", key.name, chatType)
				}
				if seenTypes[chatType] {
					return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "duplicate adapter action %q chat type %d", key.name, chatType)
				}
				seenTypes[chatType] = true
			}
		}
		for _, entry := range []struct{ name, raw string }{{"params", action.GetParamsSchemaJson()}, {"result", action.GetResultSchemaJson()}} {
			if err := DefinitionSchema(entry.raw); err != nil {
				return fmt.Errorf("adapter action %q %s schema: %w", key.name, entry.name, err)
			}
			var schema jsonschema.Schema
			if !IsJSONObject([]byte(entry.raw)) {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter action %q %s schema is not a JSON object", key.name, entry.name)
			}
			if err := json.Unmarshal([]byte(entry.raw), &schema); err != nil {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "parse adapter action %q %s schema: %v", key.name, entry.name, err)
			}
			resolved, err := schema.Resolve(nil)
			if err != nil {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "resolve adapter action %q %s schema: %v", key.name, entry.name, err)
			}
			// 只用参数的 Schema 检查示例，因为示例里的 JSON 是调用者要传的输入。
			if entry.name == "params" && action.ExampleJson != "" {
				var example any
				if err := json.Unmarshal([]byte(action.ExampleJson), &example); err != nil || resolved.Validate(example) != nil {
					return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter action %q example", key.name)
				}
			}
		}
	}

	// 6. 扩展目录齐备后，核对标准格式和消息组合引用的名称。
	// 不让发送目录引用未声明的格式。
	return messageDeclarations(descriptor)
}

// AdapterPermissions 汇总权限身份、文案键、重复、隐含引用和环错误，引用按完整名称集合判断。
func AdapterPermissions(descriptor *pb.AdapterDescriptor) error {
	// 1. 建立完整名称集合，同时独立检查每项身份和文案键。
	var failures []error
	permissions := make(map[string]bool)
	for _, permission := range descriptor.GetPermissions() {
		name := permission.GetName()
		if !strings.HasPrefix(name, descriptor.GetAdapterId()+".") || !IsAdapterEventType(name) {
			failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter permission name %q", name))
		}
		if permissions[name] {
			failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "duplicate adapter permission %q", name))
		}
		if permission.GetLabelKey() == "" {
			failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter permission %q has no label_key", name))
		}
		permissions[name] = true
	}

	// 2. 收集所有无效引用；已声明的有效边进入环检查，允许前向引用。
	implies := make(map[string][]string)
	for _, permission := range descriptor.GetPermissions() {
		for _, implied := range permission.GetImplies() {
			builtin := implied == "user" || implied == "admin" || implied == "chat_admin"
			if implied == permission.GetName() || (!builtin && !permissions[implied]) {
				failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter permission %q implies invalid permission %q", permission.GetName(), implied))
				continue
			}
			if !builtin {
				implies[permission.GetName()] = append(implies[permission.GetName()], implied)
			}
		}
	}

	// 3. 遍历全部已声明权限，保留不同连通分量中的环错误。
	visiting := make(map[string]bool)
	visited := make(map[string]bool)
	var visit func(string)
	visit = func(name string) {
		if visiting[name] {
			failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter permission implication cycle at %q", name))
			return
		}
		if visited[name] {
			return
		}

		visiting[name] = true
		for _, implied := range implies[name] {
			visit(implied)
		}
		delete(visiting, name)
		visited[name] = true
	}
	for _, permission := range descriptor.GetPermissions() {
		visit(permission.GetName())
	}
	return errors.Join(failures...)
}

// IsPermissionName 检查 Core 内置权限名或 Adapter 权限完整名。
func IsPermissionName(name string) bool {
	return name == "user" || name == "admin" || name == "chat_admin" || IsAdapterEventType(name)
}

// IsAdapterEventType 检查由本地 Adapter ID 和小写字母、数字、下划线组成的完整扩展事件名。
func IsAdapterEventType(eventType string) bool {
	separator := strings.LastIndexByte(eventType, '.')
	if separator < 0 {
		return false
	}
	adapterID, name := eventType[:separator], eventType[separator+1:]
	if !localID.MatchString(adapterID) || reservedNames[adapterID] || name == "" {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_':
		default:
			return false
		}
	}
	return true
}

// Capabilities 校验 Adapter 在注册和实例启动时声明的文本限额。
func Capabilities(capabilities []*pb.Capability) error {
	for _, capability := range capabilities {
		limit := capability.GetTextLimit()
		if limit == nil {
			continue
		}
		if capability.GetName() != adapterops.SendCapability || !capability.GetSupported() || limit.Max == 0 {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "text_limit requires supported message.send and a positive max")
		}
		switch limit.Unit {
		case pb.TextUnit_TEXT_UNIT_UTF16_CODE_UNITS, pb.TextUnit_TEXT_UNIT_UNICODE_CODE_POINTS, pb.TextUnit_TEXT_UNIT_BYTES:
		default:
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid text_limit unit %d", limit.Unit)
		}
	}
	return nil
}
