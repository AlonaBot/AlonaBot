package packages

import (
	"fmt"
	"runtime"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// AdminAPIMajor 用于核对 WebUI 清单声明的兼容范围。
const AdminAPIMajor uint32 = 3

// CheckWebUIVersion 要求 WebUI 清单声明的范围覆盖当前 Admin API 主版本。
func CheckWebUIVersion(m *manifest.Manifest) error {
	if m.Role == manifest.RoleWebUI && (AdminAPIMajor < m.AdminAPIMinMajor || AdminAPIMajor > m.AdminAPIMaxMajor) {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, fmt.Sprintf(
			"WebUI %s supports Admin API major versions %d–%d (Core uses %d); update the WebUI to a version compatible with this Core",
			m.ID, m.AdminAPIMinMajor, m.AdminAPIMaxMajor, AdminAPIMajor))
	}
	return nil
}

// CheckProtocol 检查宿主平台，独立进程另检查 Session 协议与能力。
func CheckProtocol(m *manifest.Manifest) error {
	if err := m.CheckPlatform(runtime.GOOS, runtime.GOARCH); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, err.Error())
	}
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
