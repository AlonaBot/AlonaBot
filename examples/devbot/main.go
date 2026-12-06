// devbot 在当前进程运行一个插件和回环 Adapter，展示信号驱动的库模式生命周期。
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/AlonaBot/AlonaBot/embedded"
	"github.com/AlonaBot/AlonaBot/examples/devbot/adapter"
	"github.com/AlonaBot/AlonaBot/examples/devbot/plugin"
)

// main 启动内嵌 Adapter 与插件的开发示例，等待退出信号并报告停止错误。
func main() {
	dir := flag.String("data-dir", "data", "Core data directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	core, err := embedded.Start(ctx, embedded.DataDir(*dir), embedded.Plugin(plugin.New()), embedded.Adapter(adapter.New()))
	if err != nil {
		slog.Error("devbot startup failed", "error", err)
		os.Exit(1)
	}
	slog.Info("devbot ready")
	if err := core.Wait(); err != nil {
		slog.Error("devbot stopped with an error", "error", err)
		os.Exit(1)
	}
}
