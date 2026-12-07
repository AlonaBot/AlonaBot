package message

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
)

const (
	voiceCapability   = "message.voice"
	forwardCapability = "message.forward"
)

// checkExtensions 核对当前这一层的片段能力与扩展归属；内层链由资源遍历分别校验。
func checkExtensions(instance adapter.Instance, chain *pb.MessageChain) *pb.ErrorInfo {
	for _, segment := range chain.GetSegments() {
		var required string
		switch segment.GetData().(type) {
		case *pb.Segment_Voice:
			required = voiceCapability
		case *pb.Segment_Forward:
			required = forwardCapability
		}
		if required != "" {
			supported := false
			for _, capability := range instance.Capabilities() {
				if capability.GetName() == required && capability.GetSupported() {
					supported = true
					break
				}
			}
			if !supported {
				return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter instance does not support " + required}
			}
		}

		if extension := segment.GetExtension(); extension != nil {
			if adapter.InstanceDefinitions(instance) != nil {
				// 归属和 Schema 已由冻结资源定义检查。
				continue
			}
			checker, ok := instance.(adapter.ExtensionChecker)
			if extension.GetAdapterId() != instance.AdapterID() || !ok {
				return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter instance does not support the extension"}
			}
			if err := checker.CheckExtension(extension.GetName(), extension.GetVersion(), extension.GetPayloadJson()); err != nil {
				return err
			}
		}
	}
	return nil
}
