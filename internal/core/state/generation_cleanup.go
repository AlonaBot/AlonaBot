package state

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/internal/core/state/button"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
)

// DeleteUnreferencedGeneration 复核保护引用后删除代次及 secret 路径；缺记录时成功。
// 调用方持有插件操作锁，并负责随后删除代次目录和收集孤立 secret。
func (s *Store) DeleteUnreferencedGeneration(ctx context.Context, pluginID, generationID string) error {
	if pluginID == "" {
		return database.ErrEmptyPluginID
	}
	if generationID == "" {
		return errors.New("generation_id is required")
	}

	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 在删除事务内复查保留引用与代次归属；已删除的代次直接完成。
		found, err := component.CheckUnreferencedGeneration(tx, pluginID, generationID)
		if err != nil || !found {
			return err
		}

		// 2. 切换代次后按钮永久失效；先删除按钮引用才能删除代次。
		if err := button.DeleteGenerationTokens(tx, generationID); err != nil {
			return err
		}
		return component.DeleteGeneration(tx, generationID)
	})
}
