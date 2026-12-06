package sdk

import (
	"context"
	"encoding/json"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

type configSnapshot struct {
	base      config.Values
	raw       []byte
	revision  uint64
	values    map[string]config.Values
	overrides map[string]map[string]json.RawMessage
}

// setProfileOverrides 校验覆盖全集并原子发布，失败时继续使用原配置快照。
func (p *Plugin) setProfileOverrides(raw string) error {
	var overrides map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
		return fmt.Errorf("decode profile overrides: %w", err)
	}
	if overrides == nil {
		return fmt.Errorf("profile overrides must be a JSON object")
	}
	p.configMu.Lock()
	defer p.configMu.Unlock()
	current := p.configState.Load()
	views, err := current.withOverrides(overrides)
	if err != nil {
		return err
	}
	p.configState.Store(views)
	return nil
}

// withOverrides 依据输入覆盖构造独立视图，沿用基础配置、原始 JSON 和修订号。
func (current *configSnapshot) withOverrides(overrides map[string]map[string]json.RawMessage) (*configSnapshot, error) {
	views := &configSnapshot{base: current.base, raw: current.raw, revision: current.revision,
		overrides: overrides, values: make(map[string]config.Values, len(overrides))}
	for id, fields := range overrides {
		if id == "" || id == "default" {
			return nil, fmt.Errorf("profile %q cannot have overrides", id)
		}
		if fields == nil {
			return nil, fmt.Errorf("profile %q overrides must be a JSON object", id)
		}
		values, err := current.base.WithOverrides(fields)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", id, err)
		}
		views.values[id] = values
	}
	// 全部视图构造成功后一次发布，读取方始终只观察到一个完整集合。
	return views, nil
}

// changeProfileOverrides 解码 Core 发来的覆盖全集并尝试替换当前 Profile 视图。
func (p *Plugin) changeProfileOverrides(in *wire.Inbound) wire.Response {
	request := &pb.ProfileSetOverridesRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if err := p.setProfileOverrides(request.GetProfileOverridesJson()); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return adapterResponse(&pb.ProfileSetOverridesResponse{}, nil)
}

// freezeProfile 固定本次调用的 profileID、config 与 configRevision，后续更新只影响新调用。
func (c *invocation) freezeProfile(invocation *pb.InvocationContext) {
	c.profileID = invocation.GetProfileId()
	views := c.plugin.configState.Load()
	c.config, c.configRevision = views.base, views.revision
	// 只在建立 invocation 时读取一次；后续更新不会改变本次调用。
	if values, ok := views.values[c.profileID]; ok {
		c.config = values
	}
}

// ProfileOverrides 返回调用插件各配置文件的有效覆盖副本；后续通知只影响下一次读取。
//
// Deprecated: 使用 config.ProfileOverrides。
func ProfileOverrides(ctx context.Context) (map[string]map[string]json.RawMessage, error) {
	return config.ProfileOverrides(ctx)
}

// profileOverrides 从配置快照深拷贝各 Profile 的覆盖值，缺少快照时返回空 map。
func profileOverrides(ctx context.Context) (map[string]map[string]json.RawMessage, error) {
	session := componentFor(ctx)
	if session == nil || session.plugin == nil {
		return nil, errcode.FailedPrecondition.New("plugin session is not ready")
	}

	result := make(map[string]map[string]json.RawMessage)
	if views := session.plugin.configState.Load(); views != nil {
		for id, fields := range views.overrides {
			result[id] = make(map[string]json.RawMessage, len(fields))
			for key, value := range fields {
				result[id][key] = append(json.RawMessage(nil), value...)
			}
		}
	}
	return result, nil
}
