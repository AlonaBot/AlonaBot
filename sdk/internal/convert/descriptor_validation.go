package convert

import (
	"errors"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ValidateDescriptor 汇总定义推导、身份、重复、Schema 和示例错误。
func ValidateDescriptor(d *Descriptor) error {
	// 1. 每个定义独立编码与校验，避免一个错误遮住其余定义。
	var failures []error
	if _, err := validate.PluginID(d.AdapterID); err != nil {
		failures = append(failures, fmt.Errorf("invalid adapter id: %w", err))
	}
	check := func(single *Descriptor) {
		encoded, err := DescriptorToProto(single)
		if err != nil {
			failures = append(failures, err)
			return
		}
		failures = append(failures, validate.AdapterRegister(&pb.Register{Adapter: encoded, CandidateConfigJson: "{}", Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}, d.AdapterID))
	}
	seen := make(map[string]bool)
	unique := func(category, name string, version uint32) {
		key := fmt.Sprintf("%s:%s:%d", category, name, version)
		if seen[key] {
			failures = append(failures, fmt.Errorf("duplicate adapter %s %q version %d", category, name, version))
		}
		seen[key] = true
	}
	for _, extension := range d.Extensions {
		unique("extension", extension.name, extension.version)
		check(&Descriptor{AdapterID: d.AdapterID, Extensions: []ExtensionDeclaration{extension}})
	}
	for _, event := range d.Events {
		// Core 每个事件名称只保存一个版本。
		unique("event", event.name, 0)
		check(&Descriptor{AdapterID: d.AdapterID, Events: []EventDeclaration{event}})
	}
	for _, action := range d.Actions {
		unique("action", action.params.name, action.params.version)
		check(&Descriptor{AdapterID: d.AdapterID, Actions: []ActionDeclaration{action}})
	}

	// 2. 权限引用与组合规则需要完整名称集合，按集合校验。
	if len(d.Permissions) > 0 {
		check(&Descriptor{AdapterID: d.AdapterID, Permissions: d.Permissions})
	}
	for _, permission := range d.Permissions {
		unique("permission", permission.Name, 0)
	}
	for _, capability := range d.Capabilities {
		unique("capability", capability.Name, 0)
		check(&Descriptor{AdapterID: d.AdapterID, Capabilities: []message.Capability{capability}})
	}
	for _, format := range d.Formats {
		unique("format", format.Name, format.Version)
		check(&Descriptor{AdapterID: d.AdapterID, Formats: []message.MessageFormat{format}})
	}
	// 组合校验复用已生成的扩展身份；推导错误已在逐定义校验中报告。
	extensions := make([]ExtensionDeclaration, 0, len(d.Extensions))
	for _, extension := range d.Extensions {
		if extension.err == nil {
			extensions = append(extensions, extension)
		}
	}
	if len(d.Combinations) > 0 {
		check(&Descriptor{AdapterID: d.AdapterID, Extensions: extensions, Combinations: d.Combinations})
	}
	return errors.Join(failures...)
}
