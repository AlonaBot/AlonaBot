package pluginkit

import (
	"fmt"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/generate"
)

// environmentBuildFlags 按 Go 的引号规则识别文件选项和显式链接选项，空值也算显式指定。
func environmentBuildFlags(goFlags string) (modFile, overlay string, hasLinkFlags bool, err error) {
	const space = " \t\n\r"
	for flags := strings.TrimLeft(goFlags, space); flags != ""; flags = strings.TrimLeft(flags, space) {
		var argument string
		if quote := flags[0]; quote == '\'' || quote == '"' {
			var closed bool
			argument, flags, closed = strings.Cut(flags[1:], string(quote))
			if !closed {
				return "", "", false, fmt.Errorf("parse GOFLAGS: unterminated %c string", quote)
			}
		} else if end := strings.IndexAny(flags, space); end >= 0 {
			argument, flags = flags[:end], flags[end:]
		} else {
			argument, flags = flags, ""
		}
		name, value, _ := strings.Cut(argument, "=")
		switch name {
		case "-modfile", "--modfile":
			modFile = value
		case "-overlay", "--overlay":
			overlay = value
		case "-ldflags", "--ldflags":
			hasLinkFlags = true
		}
	}
	return modFile, overlay, hasLinkFlags, nil
}

// buildFlagFiles 按 GOFLAGS、Options、命令行的优先级确定模块文件和 overlay。
func buildFlagFiles(goFlags string, options generate.Options) (modFile, overlay string, err error) {
	modFile, overlay, _, err = environmentBuildFlags(goFlags)
	if err != nil {
		return "", "", err
	}
	if options.ModFile != "" {
		modFile = options.ModFile
	}

	// Go 的命令行允许把值放在下一项，其他选项的值也可能以连字符开头。
	flags := options.BuildFlags
	for len(flags) > 0 {
		argument := flags[0]
		flags = flags[1:]
		if argument == "--" || !strings.HasPrefix(argument, "-") {
			break
		}
		name, value, assigned := strings.Cut(strings.TrimPrefix(argument, "-"), "=")
		name = strings.TrimPrefix(name, "-")
		switch name {
		case "modfile", "overlay", "asmflags", "buildmode", "compiler", "covermode", "coverpkg",
			"gcflags", "gccgoflags", "installsuffix", "ldflags", "mod", "p", "pgo", "pkgdir", "tags", "toolexec",
			"debug-actiongraph", "debug-runtime-trace", "debug-trace":
			if !assigned {
				if len(flags) == 0 {
					return "", "", fmt.Errorf("missing argument for Go build flag %s", argument)
				}
				value, flags = flags[0], flags[1:]
			}
		}
		switch name {
		case "modfile":
			modFile = value
		case "overlay":
			overlay = value
		}
	}
	return modFile, overlay, nil
}
