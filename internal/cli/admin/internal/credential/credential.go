// Package credential 在 Core 停止时管理凭据。
package credential

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

// Write 持实例锁写入管理凭据，成功时将凭据文件位置写到 diagnostic。
func Write(ctx context.Context, dataDir string, reset, ifMissing bool, diagnostic io.Writer) (err error) {
	// 1. 先持有 core.lock，和 Core 使用相同的状态库入口。
	store, err := state.Open(ctx, dataDir)
	if err != nil {
		if errors.Is(err, database.ErrDataDirLocked) {
			return fmt.Errorf("stop Core before changing the admin token: %w", err)
		}
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()

	if ifMissing {
		// 持锁检查，避免与正在运行的 Core 或另一次初始化交错。
		if _, err := store.Admin.Credential(ctx); err == nil {
			return nil
		} else if !errors.Is(err, database.ErrNotFound) {
			return err
		}
	}

	// 2. 凭据持久化成功后只输出文件位置。
	if reset {
		_, err = adminauth.ResetToken(ctx, store.Admin, dataDir)
	} else {
		_, err = adminauth.InitToken(ctx, store.Admin, dataDir)
	}
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(diagnostic, "Admin token saved:", filepath.Join(dataDir, adminauth.FirstTokenFile)); err != nil {
		return fmt.Errorf("write admin token: %w", err)
	}
	return nil
}
