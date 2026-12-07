package sdk

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

type configSnapshot struct {
	base      config.Values
	raw       []byte
	revision  uint64
	values    map[string]config.Values
	overrides map[string]map[string]json.RawMessage
}

// setProfileOverrides validates and publishes the complete override snapshot.
func (p *Plugin) setProfileOverrides(ctx context.Context, raw string) error {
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
	if len(overrides) != 0 {
		schema, _ := configschema.Parse(p.binding.Resources.ConfigSchema)
		for _, fields := range overrides {
			for path, value := range fields {
				registry.WarnLegacyChatOptions(ctx, schema, path, value)
			}
		}
	}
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

// changeProfileOverrides replaces the profile views with the override snapshot from Core.
func (p *Plugin) changeProfileOverrides(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.ProfileSetOverridesRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if err := p.setProfileOverrides(ctx, request.GetProfileOverridesJson()); err != nil {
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
