package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/spf13/cobra"
)

// newAdminCommand 构造 Core 管理员与离线管理凭据命令组。
func newAdminCommand() *cobra.Command {
	options := &managementOptions{}
	admin := &cobra.Command{
		Use:     "admin",
		Short:   "Manage Core administrators and admin tokens",
		GroupID: groupCore,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	admin.PersistentFlags().StringVar(&options.dataDir, "data-dir", "data", "Core data directory (settings and persistent credentials)")

	for _, action := range []string{"add", "remove"} {
		command := &cobra.Command{
			Use:   action + " <adapter_id>:<external_user_id>",
			Short: "Update Core administrators",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return options.call(cmd, http.MethodPost, adminapi.Prefix+"/admins/"+action, struct {
					User string `json:"user"`
				}{args[0]})
			},
		}
		command.Flags().StringVar(&options.adminURL, "admin-url", "", "Local Core connection URL (default: listen in core_config.json)")
		admin.AddCommand(command)
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List Core administrators",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return options.call(cmd, http.MethodGet, adminapi.Prefix+"/admins", nil)
		},
	}
	list.Flags().StringVar(&options.adminURL, "admin-url", "", "Local Core connection URL (default: listen in core_config.json)")
	admin.AddCommand(list, newAdminTokenCommand(&options.dataDir))
	return admin
}

// newAdminTokenCommand 构造离线查看、初始化或重置管理凭据的子命令组。
func newAdminTokenCommand(dataDir *string) *cobra.Command {
	group := &cobra.Command{
		Use:   "token",
		Short: "Show, initialize or reset the admin token",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}

	for _, action := range []string{"init", "reset"} {
		var ifMissing bool
		command := &cobra.Command{
			Use:   action,
			Short: action + " the offline admin token (Core must be stopped)",
			Args:  cobra.NoArgs,
		}
		if action == "init" {
			command.Flags().BoolVar(&ifMissing, "if-missing", false, "Initialize only if no admin credential exists")
		}
		command.RunE = func(cmd *cobra.Command, _ []string) error {
			if *dataDir == "" {
				return errors.New("--data-dir is required")
			}
			return fail(writeAdminToken(cmd.Context(), *dataDir, action == "reset", ifMissing, cmd.ErrOrStderr()))
		}
		group.AddCommand(command)
	}

	group.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Show the persistent admin token file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if *dataDir == "" {
				return errors.New("--data-dir is required")
			}
			token, err := os.ReadFile(filepath.Join(*dataDir, adminauth.FirstTokenFile))
			if err != nil {
				return fail(fmt.Errorf("read admin token file: %w", err))
			}
			if _, err := cmd.OutOrStdout().Write(token); err != nil {
				return fail(fmt.Errorf("write admin token: %w", err))
			}
			return nil
		},
	})
	return group
}

// writeAdminToken 持实例锁写入管理凭据，成功时将凭据文件位置写到 diagnostic。
func writeAdminToken(ctx context.Context, dataDir string, reset, ifMissing bool, diagnostic io.Writer) (err error) {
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
