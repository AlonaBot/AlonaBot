package component

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ConfigFieldRewrite 记录基础配置候选和待生效草稿的改写结果。
type ConfigFieldRewrite struct {
	UpdatedBase    bool
	BaseConfig     string // 基础配置候选，由管理服务发布。
	BaseGeneration string
	UpdatedPending bool
	Pending        *PendingConfig // 供基础配置暂存期间继续改写的草稿。
}

// RewriteConfigField 在调用方的事务中计算基础配置候选并更新匹配的 Pending 草稿。
// previous 为 nil 时读取现有草稿，否则接续上一次改写。
func RewriteConfigField(tx *gorm.DB, pluginID, path string, oldVal, newVal any, remove bool, previous *ConfigFieldRewrite) (ConfigFieldRewrite, error) {
	var result ConfigFieldRewrite

	// 1. 计算当前基础配置的候选，保留发布流程对修订的所有权。
	var head activeConfig
	headErr := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&head).Error
	if headErr != nil && !errors.Is(headErr, gorm.ErrRecordNotFound) {
		return result, headErr
	}
	if headErr == nil {
		var rev ConfigRevision
		if err := tx.Where(&ConfigRevision{PluginID: pluginID, Revision: head.Revision}).Take(&rev).Error; err != nil {
			return result, err
		}
		baseJSON := rev.ConfigJSON
		if previous != nil && previous.BaseConfig != "" {
			baseJSON = previous.BaseConfig
		}
		result.BaseConfig = baseJSON
		result.BaseGeneration = head.GenerationID
		nextJSON, changed, err := rewriteJSONPath(baseJSON, path, oldVal, newVal, remove)
		if err != nil {
			return result, err
		}
		if changed {
			result.BaseConfig = nextJSON
			result.BaseGeneration = head.GenerationID
			result.UpdatedBase = true
		}
	}

	// 2. 在同一事务中改写 Pending 草稿中的匹配引用。
	var pending pendingConfig
	var pendingErr error
	if previous == nil {
		pendingErr = tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&pending).Error
	} else if previous.Pending != nil {
		pending.PendingConfig = *previous.Pending
		pending.UpdatedAtMillis = pending.UpdatedAt.UnixMilli()
	} else {
		pendingErr = gorm.ErrRecordNotFound
	}
	if pendingErr != nil && !errors.Is(pendingErr, gorm.ErrRecordNotFound) {
		return result, pendingErr
	}
	if pendingErr == nil {
		result.Pending = &pending.PendingConfig
		nextJSON, changed, err := rewriteJSONPath(pending.ConfigJSON, path, oldVal, newVal, remove)
		if err != nil {
			return result, err
		}
		if changed {
			pending.ConfigJSON = nextJSON
			result.UpdatedPending = true
			if err := tx.Save(&pending).Error; err != nil {
				return result, err
			}
		}
	}

	return result, nil
}

// rewriteJSONPath 改写配置对象中的匹配字段并报告是否命中；删除时保留父对象。
func rewriteJSONPath(raw, path string, oldVal, newVal any, remove bool) (string, bool, error) {
	// 1. 解码现有配置，空输入或 JSON null 保留原文。
	if strings.TrimSpace(raw) == "" {
		return raw, false, nil
	}
	var root map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&root); err != nil {
		return "", false, err
	}
	if root == nil {
		return raw, false, nil
	}

	// 2. 沿对象路径定位目标字段，仅当现值匹配旧值时继续。
	parts := strings.Split(path, ".")
	current := root
	for i := 0; i < len(parts)-1; i++ {
		next, ok := current[parts[i]].(map[string]any)
		if !ok || next == nil {
			return raw, false, nil
		}
		current = next
	}
	last := parts[len(parts)-1]
	existing, ok := current[last]
	if !ok || !reflect.DeepEqual(existing, oldVal) {
		return raw, false, nil
	}

	// 3. 替换或删除命中的字段，再编码同一个根对象。
	if remove {
		delete(current, last)
	} else {
		current[last] = newVal
	}

	encoded, err := json.Marshal(root)
	if err != nil {
		return "", false, err
	}
	return string(encoded), true, nil
}
