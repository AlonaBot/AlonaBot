// Package console 装配主程序的终端 Adapter，并协调输入、回复与日志输出。
package console

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"

	"github.com/AlonaBot/AlonaBot/internal/app"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Configure 登记终端账号和缺省管理员，返回 Core 激活后开始读取 stdin 的入口。
func Configure(options *app.Options) func(context.Context) {
	level := slog.LevelWarn
	options.DefaultStderrLevel = &level
	options.RuntimeAdapters = map[string]settings.AdapterSettings{consoleAdapterID: {
		Package: consoleComponentID, Instances: map[string]json.RawMessage{consoleInstanceID: json.RawMessage(`{}`)},
	}}
	options.RuntimeAdmins = append(options.RuntimeAdmins, settings.Admin{AdapterID: consoleAdapterID, UserID: consoleUserID})
	terminal := &consoleAdapter{input: os.Stdin, output: os.Stdout, terminal: IsTerminal(os.Stdout), inputTerminal: IsTerminal(os.Stdin)}
	options.Components = append(options.Components, development.BuiltinAdapter(terminal, consoleComponentID))
	options.ConsoleOutput = consoleLogWriter{terminal, os.Stderr}
	return func(ctx context.Context) {
		go func() {
			if err := terminal.readInput(); err != nil {
				terminal.mu.Lock()
				instance := terminal.current
				terminal.mu.Unlock()
				slog.Error("Failed to read console input", "error", err)
				if reportErr := instance.core.ReportFailure(ctx, errcode.Internal.New(err.Error())); reportErr != nil {
					slog.Error("Failed to report a console failure", "error", reportErr)
				}
			}
		}()
	}
}
