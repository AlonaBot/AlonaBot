// devbot 运行一个插件和回环 Adapter，可选在终端里与插件对话。
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"

	"github.com/AlonaBot/AlonaBot/embedded"
	"github.com/AlonaBot/AlonaBot/examples/devbot/adapter"
	"github.com/AlonaBot/AlonaBot/examples/devbot/plugin"
)

// main 在主程序中运行开发示例，收到退出信号后等待全部组件停止。
func main() {
	dir := flag.String("data-dir", "data", "Core data directory")
	interactive := flag.Bool("console", false, "chat in this terminal")
	flag.Parse()

	plugin := plugin.New()
	plugin.OnActivated(func(ctx context.Context) {
		slog.InfoContext(ctx, "devbot ready")
	})
	bot := embedded.New().DataDir(*dir).Plugin(plugin).Adapter(adapter.New())
	if *interactive {
		bot.Console()
	}
	if err := bot.Run(); err != nil {
		slog.Error("devbot failed", "error", err)
		os.Exit(1)
	}
}
