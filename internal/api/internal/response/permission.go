package response

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/encoding/protojson"
)

// PermissionTree 用协议字段名保留条件分组。
type PermissionTree struct{ Root *pb.Permission }

// MarshalJSON 将 oneof 编为对应的单键对象。
func (p PermissionTree) MarshalJSON() ([]byte, error) { return protojson.Marshal(p.Root) }
