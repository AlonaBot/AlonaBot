package convert

import (
	"errors"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ValidateDescriptor 汇总定义推导、身份、重复、Schema 和示例错误。
func ValidateDescriptor(d *Descriptor) error {
	var failures []error

	// 1. 按平台标识规则检查 Adapter ID，与安装清单使用同一契约。
	if err := manifest.CheckAdapterID(d.AdapterID); err != nil {
		failures = append(failures, fmt.Errorf("invalid adapter id: %w", err))
	}

	// 2. 独立编码与校验定义，保留来自不同声明的错误。
	check := func(single *Descriptor) {
		encoded, err := DescriptorToProto(single)
		if err != nil {
			failures = append(failures, err)
			return
		}
		failures = append(failures, validate.AdapterRegister(&pb.Register{Adapter: encoded, CandidateConfigJson: "{}", Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}, d.AdapterID))
	}

	seen := make(map[string]bool)

	// 名称级判重以 0 作为内部键；versioned 只决定诊断是否展示真实版本。
	unique := func(category, name string, version uint32, versioned bool) {
		key := fmt.Sprintf("%s:%s:%d", category, name, version)
		if seen[key] {
			message := fmt.Sprintf("duplicate adapter %s %q", category, name)
			if versioned {
				message += fmt.Sprintf(" version %d", version)
			}
			failures = append(failures, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: message})
		}
		seen[key] = true
	}

	for _, extension := range d.Extensions {
		unique("extension", extension.name, extension.version, true)
		check(&Descriptor{AdapterID: d.AdapterID, Extensions: []ExtensionDeclaration{extension}})
	}

	for _, event := range d.Events {
		// Core 每个事件名称只保存一个版本。
		unique("event", event.name, 0, false)
		check(&Descriptor{AdapterID: d.AdapterID, Events: []EventDeclaration{event}})
	}

	for _, action := range d.Actions {
		unique("action", action.params.name, action.params.version, true)
		check(&Descriptor{AdapterID: d.AdapterID, Actions: []ActionDeclaration{action}})
	}

	for _, capability := range d.Capabilities {
		unique("capability", capability.Name, 0, false)
		check(&Descriptor{AdapterID: d.AdapterID, Capabilities: []message.Capability{capability}})
	}

	for _, format := range d.Formats {
		unique("format", format.Name, format.Version, true)
		check(&Descriptor{AdapterID: d.AdapterID, Formats: []message.MessageFormat{format}})
	}

	// 3. 用完整名称集合独立检查权限和组合，扩展仅投影身份。
	references := &pb.AdapterDescriptor{AdapterId: d.AdapterID, MessageCombinations: CombinationsToProto(d.Combinations)}
	for _, permission := range d.Permissions {
		references.Permissions = append(references.Permissions, &pb.PermissionDeclaration{Name: permission.Name, LabelKey: permission.LabelKey, Implies: permission.Implies})
	}
	for _, extension := range d.Extensions {
		references.Extensions = append(references.Extensions, &pb.ExtensionDeclaration{Name: extension.name, Version: extension.version})
	}
	failures = append(failures, validate.AdapterPermissions(references), validate.MessageCombinations(references))
	return errors.Join(failures...)
}
