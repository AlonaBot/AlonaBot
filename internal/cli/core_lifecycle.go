package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/console"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/spf13/cobra"
)

const coreUpdatePollInterval = 500 * time.Millisecond

// newStatusCommand 构造查询 Core 运行信息与生命周期能力的根命令。
func newStatusCommand() *cobra.Command {
	options := &managementOptions{}
	cmd := &cobra.Command{
		Use:     "status",
		Short:   "Show Core version, environment and lifecycle capabilities",
		GroupID: groupCore,
		Args:    cobra.NoArgs,
	}
	options.bindFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		client, err := options.client(true)
		if err != nil {
			return err
		}
		coreInfo, err := client.request(cmd.Context(), http.MethodGet, adminapi.Prefix+"/core", nil)
		if err != nil {
			return fail(err)
		}
		lifecycle, err := client.request(cmd.Context(), http.MethodGet, adminapi.Prefix+"/core/lifecycle", nil)
		if err != nil {
			return fail(err)
		}
		return fail(json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
			Core      json.RawMessage `json:"core"`
			Lifecycle json.RawMessage `json:"lifecycle"`
		}{Core: coreInfo, Lifecycle: lifecycle}))
	}
	return cmd
}

// newUpdateCommand 构造触发或查询 Core 在线自更新的根命令。
func newUpdateCommand() *cobra.Command {
	options := &managementOptions{}
	var statusOnly, wait bool
	cmd := &cobra.Command{
		Use:     "update [version]",
		Short:   "Apply or inspect an online AlonaBot Core self-update",
		GroupID: groupCore,
		Args:    cobra.MaximumNArgs(1),
	}
	options.bindFlags(cmd)
	cmd.Flags().BoolVar(&statusOnly, "status", false, "show current Core self-update status without starting an update")
	cmd.Flags().BoolVar(&wait, "wait", false, "poll self-update status until restart handoff or failure")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if statusOnly && (len(args) > 0 || wait) {
			return errors.New("--status cannot be combined with a target version or --wait")
		}
		if statusOnly {
			return options.call(cmd, http.MethodGet, adminapi.Prefix+"/core/update/status", nil)
		}

		client, err := options.client(true)
		if err != nil {
			return err
		}
		var body any
		if len(args) == 1 {
			body = struct {
				TargetVersion string `json:"target_version"`
			}{TargetVersion: args[0]}
		}
		raw, err := client.request(cmd.Context(), http.MethodPost, adminapi.Prefix+"/core/update/apply", body)
		if err != nil {
			return fail(err)
		}
		if !wait {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
			return fail(err)
		}
		return fail(waitForCoreUpdate(cmd, client, raw))
	}
	return cmd
}

// waitForCoreUpdate 轮询 Core 自更新进度直至重启交接或失败，TTY 下将阶段进度写到 stderr。
func waitForCoreUpdate(cmd *cobra.Command, client *managementClient, initial json.RawMessage) error {
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	progressWriter := cmd.ErrOrStderr()
	showProgress := isWriterTerminal(progressWriter)
	var last manage.CoreUpdateStatus
	_ = json.Unmarshal(initial, &last)
	lastRaw := initial
	lastReported := ""
	reportProgress(progressWriter, showProgress, last, &lastReported)

	ticker := time.NewTicker(coreUpdatePollInterval)
	defer ticker.Stop()
	for {
		switch last.State {
		case manage.CoreUpdateRestarting:
			_, err := fmt.Fprintln(cmd.OutOrStdout(), string(lastRaw))
			return err
		case manage.CoreUpdateFailed:
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(lastRaw))
			if last.Error != "" {
				return errors.New(last.Error)
			}
			return errors.New("core self-update failed")
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}

		raw, err := client.request(ctx, http.MethodGet, adminapi.Prefix+"/core/update/status", nil)
		if err != nil {
			// Core 进入应用或重启阶段后会立即断开本地 HTTP 连接，此时视为已交接重启。
			if last.State == manage.CoreUpdateApplying || last.State == manage.CoreUpdateRestarting {
				_, writeErr := fmt.Fprintln(cmd.OutOrStdout(), string(lastRaw))
				return writeErr
			}
			return err
		}
		var current manage.CoreUpdateStatus
		if err := json.Unmarshal(raw, &current); err != nil {
			return fmt.Errorf("decode Core update status: %w", err)
		}
		last, lastRaw = current, raw
		reportProgress(progressWriter, showProgress, current, &lastReported)
	}
}

// reportProgress 在交互终端的 stderr 打印阶段变化或下载进度，避免重复刷屏。
func reportProgress(w io.Writer, enabled bool, status manage.CoreUpdateStatus, last *string) {
	if !enabled {
		return
	}
	line := string(status.State)
	if status.TargetVersion != "" {
		line += " " + status.TargetVersion
	}
	if status.State == manage.CoreUpdateDownloading {
		if status.TotalBytes > 0 {
			pct := (status.DownloadedBytes * 100) / status.TotalBytes
			line = fmt.Sprintf("%s (%d%%, %d/%d bytes)", line, pct, status.DownloadedBytes, status.TotalBytes)
		} else if status.DownloadedBytes > 0 {
			line = fmt.Sprintf("%s (%d bytes)", line, status.DownloadedBytes)
		}
	}
	if line == *last {
		return
	}
	*last = line
	_, _ = fmt.Fprintln(w, "Core update:", line)
}

// isWriterTerminal 判断写入目标是否为交互终端文件。
func isWriterTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && console.IsTerminal(file)
}

// newRestartCommand 构造重启运行中 Core 进程的根命令。
func newRestartCommand() *cobra.Command {
	options := &managementOptions{}
	cmd := &cobra.Command{
		Use:     "restart",
		Short:   "Restart the running AlonaBot Core process",
		GroupID: groupCore,
		Args:    cobra.NoArgs,
	}
	options.bindFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return options.call(cmd, http.MethodPost, adminapi.Prefix+"/core/lifecycle/restart", nil)
	}
	return cmd
}

// newShutdownCommand 构造优雅停止运行中 Core 进程的根命令。
func newShutdownCommand() *cobra.Command {
	options := &managementOptions{}
	var yes bool
	cmd := &cobra.Command{
		Use:     "shutdown",
		Short:   "Shut down the running AlonaBot Core process",
		GroupID: groupCore,
		Args:    cobra.NoArgs,
	}
	options.bindFlags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm shutting down Core")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		if !yes {
			return errors.New("shutdown requires --yes")
		}
		return options.call(cmd, http.MethodPost, adminapi.Prefix+"/core/lifecycle/shutdown", struct {
			Confirm bool `json:"confirm"`
		}{Confirm: true})
	}
	return cmd
}
