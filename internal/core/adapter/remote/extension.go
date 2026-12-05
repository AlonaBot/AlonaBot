package remote

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
)

var _ adapter.ExtensionChecker = (*instance)(nil)

// CheckExtension 使用当前 Session 的只读声明；旧实例不会采用新 Session 的声明。
func (i *instance) CheckExtension(name string, version uint32, payloadJSON string) *pb.ErrorInfo {
	p := i.process
	p.mu.Lock()
	definitions := i.definitions
	current := p.session != nil && p.session.Session == i.session
	p.mu.Unlock()
	if !current {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter extension is not declared"}
	}
	if err := definitions.CheckExtension(name, version, payloadJSON); err != nil {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: err.Error()}
	}
	return nil
}
