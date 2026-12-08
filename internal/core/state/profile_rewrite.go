package state

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"gorm.io/gorm"
)

// RewriteFieldResult 记录一次 Profile 字段引用清理或替换的影响范围。
type RewriteFieldResult struct {
	UpdatedProfileIDs []string
	component.ConfigFieldRewrite
}

// RewriteProfileFieldReferences 在单事务内将指定插件某非秘密 profile 字段的匹配旧值清空或替换为新值，
// 同步改写 Profile 覆盖与 Pending 草稿，校验插件覆盖全集，提交后返回基础配置候选交给管理服务发布。
func (s *Store) RewriteProfileFieldReferences(ctx context.Context, pluginID, path string, oldValueJSON, newValueJSON json.RawMessage, previous *RewriteFieldResult, validate profile.OverrideValidator) (RewriteFieldResult, error) {
	var result RewriteFieldResult
	var oldVal any
	if err := decodeRewriteJSON(oldValueJSON, &oldVal); err != nil {
		return result, fmt.Errorf("decode old value: %w", err)
	}
	trimmedNew := bytes.TrimSpace(newValueJSON)
	remove := len(trimmedNew) == 0 || bytes.Equal(trimmedNew, []byte("null"))
	var newVal any
	var canonicalNew string
	if !remove {
		if err := decodeRewriteJSON(trimmedNew, &newVal); err != nil {
			return result, fmt.Errorf("decode new value: %w", err)
		}
		encoded, err := json.Marshal(newVal)
		if err != nil {
			return result, err
		}
		canonicalNew = string(encoded)
	}

	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 更新匹配旧值的 Profile 字段覆盖。
		updated, err := profile.RewriteOverrides(tx, pluginID, path, oldVal, canonicalNew, remove)
		if err != nil {
			return err
		}
		result.UpdatedProfileIDs = updated

		// 2. 同步计算基础配置候选并改写 Pending 草稿。
		var prior *component.ConfigFieldRewrite
		if previous != nil {
			prior = &previous.ConfigFieldRewrite
		}
		result.ConfigFieldRewrite, err = component.RewriteConfigField(tx, pluginID, path, oldVal, newVal, remove, prior)
		if err != nil {
			return err
		}

		// 3. 校验完整候选，覆盖或草稿的任一写入失败都撤销整次改写。
		return profile.ValidateOverrides(tx, pluginID, validate)
	})
	if err != nil {
		return RewriteFieldResult{}, err
	}
	return result, nil
}

// decodeRewriteJSON 解析引用匹配用的 JSON 并保留数字字面值。
func decodeRewriteJSON(raw []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(value)
}
