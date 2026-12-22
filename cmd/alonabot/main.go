// alonabot 命令运行 Core，构建、检查和打包组件工程，并经管理 HTTP API 操作 Core 与组件。
// --version 输出构建版本、可选日期与仓库或 Release 地址。
package main

import (
	"os"

	"github.com/AlonaBot/AlonaBot/internal/cli"
)

// 发布构建通过 -ldflags 的 -X main.version 和 -X main.buildDate 注入版本与日期。
var (
	version   = "dev"
	buildDate string
)

// main 用命令执行结果设置进程退出码。
func main() { os.Exit(cli.Execute(os.Args[1:], cli.Build{Version: version, BuildDate: buildDate})) }
