package wire

import (
	"encoding/json"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

const renderSettingsSchema = "alonabot.render.settings.v1"

// renderSettings 携带经认证 Session 交付的地址和凭据。
type renderSettings struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
}

// RenderSettingsPayload 编码只经组件 Session 交付的渲染服务设置。
func RenderSettingsPayload(endpoint, token string) Payload {
	body, _ := json.Marshal(renderSettings{Endpoint: endpoint, Token: token}) // 载荷只含字符串。
	return Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: renderSettingsSchema, SchemaVersion: validate.SchemaVersion, Bytes: body}
}

// ReadRenderSettings 核对固定服务的载荷契约并读取地址和凭据。
func ReadRenderSettings(payload Payload) (endpoint, token string, err error) {
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || payload.SchemaID != renderSettingsSchema || payload.SchemaVersion != validate.SchemaVersion {
		return "", "", errors.New("invalid render settings payload metadata")
	}

	var settings renderSettings
	if err := json.Unmarshal(payload.Bytes, &settings); err != nil {
		return "", "", err
	}
	return settings.Endpoint, settings.Token, nil
}
