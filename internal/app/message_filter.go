package app

import (
	"context"
	"encoding/json"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// profileMessageConfig 按同一会话解析有效覆盖，仅以 Active 基础配置构造本次匹配视图。
func (a *assembly) profileMessageConfig(ctx context.Context, pluginID string, event *pb.Event) (json.RawMessage, error) {
	view, err := a.profileView(ctx, pluginID, event.GetTarget())
	return view.Config, err
}
