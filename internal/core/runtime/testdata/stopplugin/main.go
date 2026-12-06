package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/sdk"
)

// main 启动真实 SDK 插件，按参数保留子进程或记录 OnStop 的执行时间与截止。
func main() {
	const (
		childLifetime = "30" // 秒，超过测试的共同停止截止。
		stopWork      = 20 * time.Millisecond
	)
	plugin := sdk.NewPlugin()
	if len(os.Args) == 1 {
		plugin.OnStart(func(context.Context) error {
			return exec.Command("/bin/sleep", childLifetime).Start()
		})
	} else {
		plugin.OnStop(func(ctx context.Context) error {
			started := time.Now()
			deadline, _ := ctx.Deadline()
			time.Sleep(stopWork)
			if err := ctx.Err(); err != nil {
				return err
			}
			return os.WriteFile(os.Args[1], fmt.Appendf(nil, "%d %d %d\n", started.UnixNano(), time.Now().UnixNano(), deadline.UnixNano()), 0o600)
		})
	}

	if err := inproc.PluginProcess(plugin, componentresources.Binding{Entry: inproc.PluginEntry(plugin)}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
