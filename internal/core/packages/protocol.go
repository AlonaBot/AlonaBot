package packages

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
)

// CheckWebUIVersion 要求 WebUI 清单声明的范围覆盖当前 Admin API 主版本。
func CheckWebUIVersion(m *manifest.Manifest) error {
	if m.Role == manifest.RoleWebUI && (adminapi.Major < m.AdminAPIMinMajor || adminapi.Major > m.AdminAPIMaxMajor) {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, fmt.Sprintf(
			"WebUI %s supports Admin API major versions %d–%d (Core uses %d); update the WebUI to a version compatible with this Core",
			m.ID, m.AdminAPIMinMajor, m.AdminAPIMaxMajor, adminapi.Major))
	}
	return nil
}

// CheckProtocol 校验已解析的进程包能否与本 Core 建立 Session；静态 WebUI 无需协商。
func CheckProtocol(m *manifest.Manifest) error {
	if m.Entrypoint == "" {
		return nil
	}

	major := validate.ProtocolMajor
	minimum, maximum := *m.ProtocolMinMajor, *m.ProtocolMaxMajor
	incompatible := func(reason string) error {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, fmt.Sprintf(
			"component %s supports protocol major versions %d–%d (Core uses %d)%s; install a component version compatible with this Core",
			m.ID, minimum, maximum, major, reason))
	}
	if major < minimum || major > maximum {
		return incompatible("")
	}

	supported := validate.ServiceCapabilities()
	for _, capability := range *m.RequiredCapabilities {
		if capability.Name == validate.CapabilityHTTPListener && capability.Version == validate.HTTPListenerVersion {
			continue
		}
		if !slices.ContainsFunc(supported, func(local *pb.ProtocolCapability) bool {
			return local.GetName() == capability.Name && local.GetVersion() == capability.Version
		}) {
			return incompatible(fmt.Sprintf(" but requires unsupported capability %s@%d", capability.Name, capability.Version))
		}
	}
	return nil
}
