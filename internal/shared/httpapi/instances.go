package httpapi

import "encoding/json"

// CreateInstance 指定 Adapter 安装包和实例配置。Confirm 授权替换原组件的实例。
type CreateInstance struct {
	PackageID  string          `json:"package_id"`
	InstanceID string          `json:"instance_id"`
	Config     json.RawMessage `json:"config"`
	Confirm    bool            `json:"confirm"`
}
