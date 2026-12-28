// Package diagnose 定义 `alonabot diagnose` 命令。
package diagnose

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

const winsockConnectionRefused syscall.Errno = 10061 // Windows 的 WSAECONNREFUSED。

// New 构造收集并导出 Core 诊断包的根命令。
func New() *cobra.Command {
	options := &adminclient.Options{}
	var since time.Duration
	var noLogs, noSettings, noComponents, noRedact bool
	var output string

	command := &cobra.Command{
		Use:     "diagnose",
		Short:   "Write a diagnostic zip from Core or a stopped Core data directory",
		GroupID: "core",
		Args:    cobra.NoArgs,
	}
	options.BindFlags(command)
	flags := command.Flags()
	flags.DurationVar(&since, "since", 24*time.Hour, "include logs from this positive duration")
	flags.BoolVar(&noLogs, "no-logs", false, "exclude logs")
	flags.BoolVar(&noSettings, "no-settings", false, "exclude settings and plugin configurations")
	flags.BoolVar(&noComponents, "no-components", false, "exclude component and environment details")
	flags.BoolVar(&noRedact, "no-redact", false, "include credentials without redaction")
	flags.StringVarP(&output, "output", "o", "", "output zip file")

	command.RunE = func(cmd *cobra.Command, _ []string) error {
		// 1. 先核对时间范围与采集项目，避免生成无效诊断包。
		if since <= 0 {
			return errors.New("since must be a positive duration")
		}
		if noLogs && noSettings && noComponents {
			return errors.New("select at least one diagnostic group")
		}

		// 2. 确定归档路径与诊断来源。离线版本缺失时记为 (devel)。
		if output == "" {
			output = "alonabot-diagnostics-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".zip"
		}
		client, err := options.Connect(false)
		if err != nil {
			return exit.Fail(err)
		}
		opts := diagnostics.Options{Since: since, Logs: !noLogs, Settings: !noSettings, Components: !noComponents, Redact: !noRedact}
		version := "(devel)"
		if build, ok := debug.ReadBuildInfo(); ok && build.Main.Version != "" {
			version = build.Main.Version
		}
		source := diagnostics.Directory{DataDir: options.DataDir, Version: version}

		// 3. 归档写完后才输出路径。
		if err := writeDiagnosticFile(cmd.Context(), output, client, source, opts); err != nil {
			return exit.Fail(err)
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), output)
		return exit.Fail(err)
	}
	return command
}

// writeDiagnosticFile 验证完整的诊断 ZIP 后替换目标，失败时保留已有文件。
func writeDiagnosticFile(ctx context.Context, name string, client *adminclient.Client, source diagnostics.Directory, opts diagnostics.Options) (err error) {
	// 1. 临时文件与目标位于同一目录，失败时保留已有目标。
	f, err := os.CreateTemp(filepath.Dir(name), ".alonabot-diagnostics-*.zip")
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	request := struct {
		Since      string `json:"since"`
		Logs       bool   `json:"logs"`
		Settings   bool   `json:"settings"`
		Components bool   `json:"components"`
		Redact     bool   `json:"redact"`
	}{opts.Since.String(), opts.Logs, opts.Settings, opts.Components, opts.Redact}
	response, requestErr := client.Open(ctx, http.MethodPost, adminapi.Prefix+"/diagnostics", request)
	if requestErr != nil {
		if !errors.Is(requestErr, syscall.ECONNREFUSED) && (runtime.GOOS != "windows" || !errors.Is(requestErr, winsockConnectionRefused)) {
			return requestErr
		}
		if err := diagnostics.Write(ctx, f, source, opts); err != nil {
			return err
		}
	} else {
		_, copyErr := io.Copy(f, response.Body)
		if err := errors.Join(copyErr, response.Body.Close()); err != nil {
			return err
		}
	}

	// 2. 核对完整 zip 后再持久化并替换目标；截断的 HTTP 下载也不会留下最终文件。
	info, err := f.Stat()
	if err != nil {
		return err
	}
	archive, err := zip.NewReader(f, info.Size())
	if err != nil {
		return fmt.Errorf("invalid diagnostic archive: %w", err)
	}
	for _, entry := range archive.File {
		reader, err := entry.Open()
		if err != nil {
			return err
		}
		_, readErr := io.Copy(io.Discard, reader)
		if err := errors.Join(readErr, reader.Close()); err != nil {
			return err
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	closeErr := f.Close()
	closed = true
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), name)
}
