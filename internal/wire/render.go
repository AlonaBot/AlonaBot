package wire

import (
	"encoding/json"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

const renderSettingsSchema = "alonabot.render.settings.v1"

// renderSettings 携带经认证 Session 交付的开关、地址和凭据。
// Enabled 为指针：省略时按启用处理，使新 SDK 读取不含该字段的旧 Core 载荷时保持原行为。
type renderSettings struct {
	Enabled  *bool  `json:"enabled,omitempty"`
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
}

// RenderSettingsPayload 编码只经组件 Session 交付的渲染服务设置。
func RenderSettingsPayload(enabled bool, endpoint, token string) Payload {
	body, _ := json.Marshal(renderSettings{Enabled: &enabled, Endpoint: endpoint, Token: token}) // 载荷只含布尔和字符串。
	return Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: renderSettingsSchema, SchemaVersion: validate.SchemaVersion, Bytes: body}
}

// ReadRenderSettings 核对固定服务的载荷契约并读取开关、地址和凭据。
func ReadRenderSettings(payload Payload) (enabled bool, endpoint, token string, err error) {
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || payload.SchemaID != renderSettingsSchema || payload.SchemaVersion != validate.SchemaVersion {
		return false, "", "", errors.New("invalid render settings payload metadata")
	}

	var settings renderSettings
	if err := json.Unmarshal(payload.Bytes, &settings); err != nil {
		return false, "", "", err
	}
	enabled = settings.Enabled == nil || *settings.Enabled
	return enabled, settings.Endpoint, settings.Token, nil
}
