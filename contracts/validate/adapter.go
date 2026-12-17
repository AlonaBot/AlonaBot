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
// 消息格式要写明可收还是可发，事件要写明属于会话还是账号。
// 校验失败时拒绝整份声明；校验成功也不会授予账号执行动作的权限。
func AdapterRegister(r *pb.Register, adapterID string) error {
	// 1. 核对安装身份以及角色互斥的注册字段。
	descriptor := r.GetAdapter()
	if descriptor == nil || descriptor.GetAdapterId() != adapterID {
		return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter descriptor does not match installation")
	}
	if r.GetMigration().GetMode() != pb.MigrationMode_MIGRATION_MODE_NONE || len(r.GetMigration().GetCompletedMigrationIds()) != 0 || r.GetMigration().GetSelfMigrateCompleted() {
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

	// 2. 校验能力及名称唯一性，并在接纳 extension 声明前解析 Schema 的引用。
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

	// 3. 权限先建立完整名称表，再校验引用与无环关系，允许声明顺序任意。
	if err := AdapterPermissions(descriptor); err != nil {
		return err
	}

	// 4. 扩展事件按名称唯一注册，并在接纳前解析 Schema 的引用。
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

	// 5. 动作按名称与版本唯一注册，参数和结果的引用都须在注册时解析。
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

	// 6. 扩展名称已齐备，再校验标准格式及组合中的名称引用。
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
			if implied == permission.GetName() || (implied != "chat_admin" && !permissions[implied]) {
				failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter permission %q implies invalid permission %q", permission.GetName(), implied))
				continue
			}
			if implied != "chat_admin" {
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
