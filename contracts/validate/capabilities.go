package validate

import pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"

const (
	// CapabilityHTTPListener 标识传递 HTTP Listener 代理材料的协议能力。
	CapabilityHTTPListener = "http_listener"
	// HTTPListenerVersion 指定 HTTP Listener 代理材料的协议版本。
	HTTPListenerVersion = 1
	// HTTPProxyTokenBytes 指定 Bootstrap 下发的代理凭证长度。
	HTTPProxyTokenBytes = 32
)

// ServiceCapabilityVersion 指定四项 Service 扩展能力的版本。
const ServiceCapabilityVersion = 1

const (
	// CapabilityServiceDiscover 标识按调用身份发现服务的协议能力。
	CapabilityServiceDiscover = "service_discover"
	// CapabilityServiceRoleAccess 标识服务 allowlist 的角色授权。
	CapabilityServiceRoleAccess = "service_role_access"
	// CapabilityServiceReentrant 标识显式服务重入。
	CapabilityServiceReentrant = "service_reentrant"
	// CapabilityServiceStream 标识带确认与背压的服务流。
	CapabilityServiceStream = "service_stream"
)

// ServiceCapabilities 返回双方用于协商的独立 Service 扩展能力列表。
func ServiceCapabilities() []*pb.ProtocolCapability {
	return []*pb.ProtocolCapability{
		{Name: CapabilityServiceDiscover, Version: ServiceCapabilityVersion},
		{Name: CapabilityServiceRoleAccess, Version: ServiceCapabilityVersion},
		{Name: CapabilityServiceReentrant, Version: ServiceCapabilityVersion},
		{Name: CapabilityServiceStream, Version: ServiceCapabilityVersion},
	}
}
