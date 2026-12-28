// Package project 解析工程目录和构建参数。
package project

import (
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/spf13/cobra"
)

// Flags 将通用 Go 构建参数绑定到命令。
func Flags(command *cobra.Command, options *generate.Options) {
	flags := command.Flags()
	flags.StringVar(&options.GOOS, "goos", "", "target operating system (default: Go environment)")
	flags.StringVar(&options.GOARCH, "goarch", "", "target architecture (default: Go environment)")
	flags.StringSliceVar(&options.Tags, "tags", nil, "comma-separated build tags")
}

// Directory 返回参数指定的组件目录，省略时使用当前目录。
func Directory(args []string) string {
	if len(args) == 0 {
		return "."
	}
	return args[0]
}
