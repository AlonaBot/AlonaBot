// Package console 装配主程序的终端 Adapter，并协调交互提示符、富文本消息排版与 stderr 日志输出。
//
// 包的组成：
//   - [Configure] 登记内置终端账号与缺省管理员，并返回在 Core 启动后输出欢迎头并读取 stdin 的入口。
//   - [IsTerminal]、[TerminalWidth] 与 [EnableVirtualTerminal] 检测交互终端属性并启用 ANSI 渲染。
//   - 消息与富文本排版见 render.go，适配器生命周期与输入分发见 console.go。
package console

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"

	"github.com/AlonaBot/AlonaBot/internal/cli/development"
	"github.com/AlonaBot/AlonaBot/internal/core/app"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Configure 登记终端账号和缺省管理员，返回 Core 激活后输出就绪摘要并开始读取 stdin 的入口。
func Configure(options *app.Options) func(context.Context, *app.Core) {
	level := slog.LevelWarn
	options.DefaultStderrLevel = &level
	options.RuntimeAdapters = map[string]settings.AdapterSettings{consoleAdapterID: {
		Package: consoleComponentID, Instances: map[string]json.RawMessage{consoleInstanceID: json.RawMessage(`{}`)},
	}}
	options.RuntimeAdmins = append(options.RuntimeAdmins, settings.Admin{AdapterID: consoleAdapterID, UserID: consoleUserID})
	stdoutTerminal := IsTerminal(os.Stdout)
	vt := stdoutTerminal && EnableVirtualTerminal(os.Stdout)
	color := vt && os.Getenv("NO_COLOR") == ""
	terminal := &consoleAdapter{
		input:         os.Stdin,
		output:        os.Stdout,
		outputFile:    os.Stdout,
		terminal:      stdoutTerminal,
		inputTerminal: IsTerminal(os.Stdin),
		vt:            vt,
		color:         color,
	}
	options.Components = append(options.Components, development.BuiltinAdapter(terminal, consoleComponentID))
	options.ConsoleOutput = consoleLogWriter{terminal, os.Stderr}
	return func(ctx context.Context, core *app.Core) {
		if terminal.terminal {
			var listenAddr string
			var activeCount int
			stderrLevel := slog.LevelWarn
			if core != nil {
				listenAddr = core.ListenAddr()
				activeCount = core.ActiveComponentCount(consoleComponentID)
				stderrLevel = core.StderrLevel()
			}
			terminal.mu.Lock()
			_ = terminal.writeRaw(terminal.output, renderBanner(terminal.color, listenAddr, activeCount, stderrLevel))
			terminal.trailingBlank = true
			terminal.mu.Unlock()
		}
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
