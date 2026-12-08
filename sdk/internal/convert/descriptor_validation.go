package convert

import (
	"errors"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ValidateDescriptor reports declaration inference, identity, duplicate, schema and example errors together.
func ValidateDescriptor(d *Descriptor) error {
	var failures []error

	// 1. Check the adapter ID using the same rules as the package manifest.
	if err := manifest.CheckAdapterID(d.AdapterID); err != nil {
		failures = append(failures, fmt.Errorf("invalid adapter id: %w", err))
	}

	// 2. Encode and check declarations independently so one failure does not hide another.
	check := func(single *Descriptor) {
		encoded, err := DescriptorToProto(single)
		if err != nil {
			failures = append(failures, err)
			return
		}
		failures = append(failures, validate.AdapterRegister(&pb.Register{Adapter: encoded, CandidateConfigJson: "{}", Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}, d.AdapterID))
	}

	seen := make(map[string]bool)

	// Use zero as the key version for names that can be registered only once. versioned controls whether the diagnostic displays a version.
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
		// Core keeps only one version per event name.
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

	// 3. Check permissions and combinations together against the full name set. Only extension identities are needed here.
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
