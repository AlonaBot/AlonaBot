// Package update 定义 `alonabot update` 命令。
package update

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

	"github.com/AlonaBot/AlonaBot/internal/cli/console"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
	"github.com/spf13/cobra"
)

const coreUpdatePollInterval = 500 * time.Millisecond

// New 构造触发或查询 Core 在线自更新的根命令。
func New() *cobra.Command {
	options := &adminclient.Options{}
	var statusOnly, wait bool
	cmd := &cobra.Command{
		Use:     "update [version]",
		Short:   "Apply or inspect an online AlonaBot Core self-update",
		GroupID: "core",
		Args:    cobra.MaximumNArgs(1),
	}
	options.BindFlags(cmd)
	cmd.Flags().BoolVar(&statusOnly, "status", false, "show current Core self-update status without starting an update")
	cmd.Flags().BoolVar(&wait, "wait", false, "poll self-update status until restart handoff or failure")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if statusOnly && (len(args) > 0 || wait) {
			return errors.New("--status cannot be combined with a target version or --wait")
		}
		if statusOnly {
			return options.Call(cmd, http.MethodGet, httpapi.Prefix+"/core/update/status", nil)
		}

		client, err := options.Connect(true)
		if err != nil {
			return err
		}
		var body any
		if len(args) == 1 {
			body = struct {
				TargetVersion string `json:"target_version"`
			}{TargetVersion: args[0]}
		}
		raw, err := client.Request(cmd.Context(), http.MethodPost, httpapi.Prefix+"/core/update/apply", body)
		if err != nil {
			return exit.Fail(err)
		}
		if !wait {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
			return exit.Fail(err)
		}
		return exit.Fail(waitForCoreUpdate(cmd, client, raw))
	}
	return cmd
}

// waitForCoreUpdate 轮询 Core 自更新进度直至重启交接或失败，TTY 下将阶段进度写到 stderr。
func waitForCoreUpdate(cmd *cobra.Command, client *adminclient.Client, initial json.RawMessage) error {
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	progressWriter := cmd.ErrOrStderr()
	showProgress := isWriterTerminal(progressWriter)
	var last lifecycle.UpdateStatus
	_ = json.Unmarshal(initial, &last)
	lastRaw := initial
	lastReported := ""
	reportProgress(progressWriter, showProgress, last, &lastReported)

	ticker := time.NewTicker(coreUpdatePollInterval)
	defer ticker.Stop()
	for {
		switch last.State {
		case lifecycle.UpdateRestarting:
			_, err := fmt.Fprintln(cmd.OutOrStdout(), string(lastRaw))
			return err
		case lifecycle.UpdateFailed:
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

		raw, err := client.Request(ctx, http.MethodGet, httpapi.Prefix+"/core/update/status", nil)
		if err != nil {
			// Core 进入应用或重启阶段后会立即断开本地 HTTP 连接，此时视为已交接重启。
			if last.State == lifecycle.UpdateApplying || last.State == lifecycle.UpdateRestarting {
				_, writeErr := fmt.Fprintln(cmd.OutOrStdout(), string(lastRaw))
				return writeErr
			}
			return err
		}
		var current lifecycle.UpdateStatus
		if err := json.Unmarshal(raw, &current); err != nil {
			return fmt.Errorf("decode Core update status: %w", err)
		}
		last, lastRaw = current, raw
		reportProgress(progressWriter, showProgress, current, &lastReported)
	}
}

// reportProgress 在交互终端的 stderr 打印阶段变化或下载进度，避免重复刷屏。
func reportProgress(w io.Writer, enabled bool, status lifecycle.UpdateStatus, last *string) {
	if !enabled {
		return
	}
	line := string(status.State)
	if status.TargetVersion != "" {
		line += " " + status.TargetVersion
	}
	if status.State == lifecycle.UpdateDownloading {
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
