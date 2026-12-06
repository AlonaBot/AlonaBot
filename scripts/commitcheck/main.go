// commitcheck 命令校验 AlonaBot 的提交消息和 PR 标题。
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"unicode"
)

const breakingPrefix = "BREAKING CHANGE:"

var subjectPattern = regexp.MustCompile(`^(feat|fix|docs|refactor|test|ci|build|chore|perf|revert|style)\([a-z0-9]+(-[a-z0-9]+)*\)(!)?: (.+)$`)

// main 根据输入方式校验单条消息或 Git 提交范围，失败时退出。
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 校验标准输入、提交消息文件或指定范围的提交记录。
func run(args []string) error {
	switch {
	case len(args) == 0:
		message, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("read message: %w", err)
		}

		return validate(string(message))
	case len(args) == 1:
		message, err := os.ReadFile(args[0])
		if err != nil {
			return fmt.Errorf("read commit message: %w", err)
		}

		return validate(string(message))
	case len(args) == 3 && args[0] == "--range":
		return validateRange(args[1], args[2])
	default:
		return fmt.Errorf("usage: commitcheck [message-file | --range base head]")
	}
}

// validateRange 校验 head 中相对于 base 新增的每条提交，并在失败时报告提交 ID。
func validateRange(base, head string) error {
	// 1. 按 NUL 分隔读取提交 ID 与完整消息，保留多行正文。
	command := exec.Command("git", "log", "-z", "--format=%H%x00%B", base+".."+head, "--")
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("read commit range: %w", err)
	}
	if len(output) == 0 {
		return nil
	}

	records := bytes.Split(bytes.TrimSuffix(output, []byte{0}), []byte{0})

	// 2. 逐条使用相同规则校验提交正文和摘要。
	if len(records)%2 != 0 {
		return fmt.Errorf("invalid commit records")
	}

	var failures []string
	for i := 0; i < len(records); i += 2 {
		if err := validate(string(records[i+1])); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", records[i], err))
		}
	}

	if len(failures) > 0 {
		return fmt.Errorf("invalid commit messages:\n%s", strings.Join(failures, "\n"))
	}
	return nil
}

// validate 校验标题中的类型、模块、中文摘要和正文中的破坏性变更说明。
func validate(message string) error {
	// 1. 检查标题格式及中文摘要。
	subject, body, _ := strings.Cut(strings.ReplaceAll(message, "\r\n", "\n"), "\n")
	parts := subjectPattern.FindStringSubmatch(subject)
	if parts == nil || strings.TrimSpace(parts[4]) != parts[4] {
		return fmt.Errorf("title must use type(scope): Chinese summary or type(scope)!: Chinese summary")
	}

	if !strings.ContainsFunc(parts[4], func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		return fmt.Errorf("summary must contain Chinese characters")
	}

	// 2. 确认破坏性变更标记与实际正文说明一致。
	breaking := parts[3] == "!"
	for _, line := range strings.Split(body, "\n") {
		if explanation, found := strings.CutPrefix(line, breakingPrefix); found {
			if !breaking {
				return fmt.Errorf("breaking change footer requires ! in the title")
			}
			if strings.TrimSpace(explanation) != "" {
				return nil
			}
		}
	}

	if breaking {
		return fmt.Errorf("breaking title requires a nonempty BREAKING CHANGE: explanation")
	}
	return nil
}
