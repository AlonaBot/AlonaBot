// Package show 定义 `alonabot admin token show` 命令。
package show

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/spf13/cobra"
)

// New 构造 admin token show 命令并绑定参数。
func New(dataDir *string) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show the persistent admin token file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if *dataDir == "" {
				return errors.New("--data-dir is required")
			}
			token, err := os.ReadFile(filepath.Join(*dataDir, adminauth.FirstTokenFile))
			if err != nil {
				return exit.Fail(fmt.Errorf("read admin token file: %w", err))
			}
			if _, err := cmd.OutOrStdout().Write(token); err != nil {
				return exit.Fail(fmt.Errorf("write admin token: %w", err))
			}
			return nil
		},
	}

}
