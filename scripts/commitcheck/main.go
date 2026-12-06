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

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const (
	breakingPrefix   = "BREAKING CHANGE:"
	stripFencedFlag  = "--strip-fenced-code"
	scissorsLine     = "------------------------ >8 ------------------------\n"
	defaultComment   = "#"
	autoCommentChars = "#;@!$%^&|:"
)

var subjectPattern = regexp.MustCompile(`^(feat|fix|docs|refactor|test|ci|build|chore|perf|revert|style)\([a-z0-9]+(-[a-z0-9]+)*\)(!)?: (.+)$`)

// main 根据输入方式校验单条消息或 Git 提交范围，失败时退出。
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 过滤 PR 正文围栏，或校验标准输入、消息文件、钩子输入和提交范围。
func run(args []string) error {
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == stripFencedFlag:
		message, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("read message: %w", err)
		}

		if len(args) == 1 {
			if _, err := os.Stdout.Write(stripFencedCode(message)); err != nil {
				return fmt.Errorf("write filtered PR body: %w", err)
			}

			return nil
		}

		return validate(string(message))
	case len(args) == 1:
		message, err := os.ReadFile(args[0])
		if err != nil {
			return fmt.Errorf("read commit message: %w", err)
		}

		return validate(string(message))
	case len(args) == 2 && args[0] == "--commit-msg":
		return validateCommitMessage(args[1])
	case len(args) == 3 && args[0] == "--range":
		return validateRange(args[1], args[2])
	default:
		return fmt.Errorf("usage: commitcheck [message-file | %s | --commit-msg message-file | --range base head]", stripFencedFlag)
	}
}

// validateCommitMessage 校验钩子收到的编辑稿，按 Git 的默认行为和仓库配置清理输入，不改写文件。
func validateCommitMessage(path string) error {
	// 1. 读取编辑稿和清理模式，区分 Git 是否调用编辑器。
	message, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read commit message: %w", err)
	}

	config := exec.Command("git", "config", "--default", "default", "--get", "commit.cleanup")
	config.Stderr = os.Stderr
	output, err := config.Output()
	if err != nil {
		return fmt.Errorf("read commit cleanup mode: %w", err)
	}

	// shortcut: 清理模式来自仓库配置，待 Git 向钩子提供本次 --cleanup 时采用传入值。
	mode := strings.TrimSpace(string(output))
	edited := os.Getenv("GIT_EDITOR") != ":"
	stripComments := mode == "strip" || mode == "default" && edited

	// 2. 先剪掉 Git 附加的差异区，再清除注释和空白。
	var autoPrefix string
	if edited || stripComments {
		prefix, err := configuredCommentPrefix()
		if err != nil {
			return err
		}
		if strings.EqualFold(prefix, "auto") {
			prefix = ""
			if edited {
				prefix = findAutoCommentPrefix(message)
			}

			// shortcut: 编辑提示被删除后只能按当前稿件推算，待 Git 传入实际前缀时采用传入值。
			if prefix == "" && stripComments {
				prefix, err = selectAutoCommentPrefix(message)
				if err != nil {
					return err
				}
			}

			autoPrefix = prefix
		}

		if edited && prefix != "" {
			message = message[:scissorsOffset(message, prefix)]
		}
	}

	if mode != "verbatim" {
		var args []string
		if autoPrefix != "" {
			args = append(args, "-c", "core.commentChar="+autoPrefix)
		}

		args = append(args, "stripspace")
		if stripComments {
			args = append(args, "--strip-comments")
		}
		cleanup := exec.Command("git", args...)

		cleanup.Stdin = bytes.NewReader(message)
		cleanup.Stderr = os.Stderr
		message, err = cleanup.Output()
		if err != nil {
			return fmt.Errorf("clean commit message: %w", err)
		}
	}

	// 3. 使用与 CI 范围校验相同的标题和正文规则。
	return validate(string(message))
}

// configuredCommentPrefix 读取 Git 配置中最后生效的注释前缀，缺省时返回 #。
func configuredCommentPrefix() (string, error) {
	command := exec.Command("git", "config", "--null", "--get-regexp", `^core\.comment(char|string)$`)
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
			return defaultComment, nil
		}

		return "", fmt.Errorf("read commit comment prefix: %w", err)
	}

	entries := strings.TrimSuffix(string(output), "\x00")
	_, prefix, _ := strings.Cut(entries[strings.LastIndexByte(entries, 0)+1:], "\n")
	return prefix, nil
}

// scissorsOffset 返回剪切线的起始偏移，找不到时返回消息长度。
func scissorsOffset(message []byte, prefix string) int {
	scissors := []byte(prefix + " " + scissorsLine)
	if bytes.HasPrefix(message, scissors) {
		return 0
	}
	if offset := bytes.Index(message, append([]byte{'\n'}, scissors...)); offset >= 0 {
		return offset + 1
	}

	return len(message)
}

// findAutoCommentPrefix 从剪切线或 Git 编辑提示还原注释前缀，缺少线索时返回空串。
func findAutoCommentPrefix(message []byte) string {
	// 1. 优先使用剪切线，正文里可能先出现其他前缀的示例。
	var prefix string
	var previous, confirmed string
	for line := range bytes.Lines(message) {
		if previous != "" && bytes.HasPrefix(line, []byte(previous+" ")) {
			confirmed = previous
		}

		previous = ""
		if len(line) == len(scissorsLine)+2 && line[1] == ' ' &&
			strings.ContainsRune(autoCommentChars, rune(line[0])) && string(line[2:]) == scissorsLine {
			previous = string(line[:1])
			prefix = previous
		}
	}

	if confirmed != "" {
		return confirmed
	}
	if prefix != "" {
		return prefix
	}

	// 2. Git 的编辑提示会引用自己的注释字符，并用一行空注释分隔状态区。
	var hint byte
	for line := range bytes.Lines(message) {
		line = bytes.TrimRight(line, " \t\r\n")
		if len(line) == 0 || line[0] != hint {
			hint = 0
		}
		if hint != 0 && len(line) == 1 {
			prefix = string(hint)
		}
		if len(line) > 2 && line[1] == ' ' && strings.IndexByte(autoCommentChars, line[0]) >= 0 &&
			bytes.Contains(line[2:], []byte{'\'', line[0], '\''}) {
			hint = line[0]
		}
	}

	return prefix
}

// selectAutoCommentPrefix 按 Git 的候选顺序从未编辑的提交说明选择行首未占用的字符。
func selectAutoCommentPrefix(message []byte) (string, error) {
	// 1. 定位 Git 选前缀时忽略的末尾注释、冲突文件列表和剪切区。
	end := scissorsOffset(message, defaultComment)
	var offset, trailing int
	inConflicts := false
	for line := range bytes.Lines(message[:end]) {
		switch {
		case line[0] == defaultComment[0] || line[0] == '\n':
			if trailing == 0 {
				trailing = offset
			}
		case string(line) == "Conflicts:\n":
			inConflicts = true
			if trailing == 0 {
				trailing = offset
			}
		case inConflicts && line[0] == '\t':
		case trailing != 0:
			trailing = 0
			inConflicts = false
		}

		offset += len(line)
	}
	if trailing != 0 {
		end = trailing
	}

	// 2. Git 在 LF 或 CR 后都按行首排除候选字符。
	var used [256]bool
	if len(message) > 0 {
		used[message[0]] = true
	}
	for i := 1; i < end; i++ {
		if message[i-1] == '\n' || message[i-1] == '\r' {
			used[message[i]] = true
		}
	}
	for i := range len(autoCommentChars) {
		if !used[autoCommentChars[i]] {
			return autoCommentChars[i : i+1], nil
		}
	}

	return "", fmt.Errorf("unable to select an unused git comment character")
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

// fenceSpans 记录 Goldmark 识别的围栏在原文中的范围，包含围栏行。
type fenceSpans struct {
	parser.BlockParser
	spans []text.Segment
}

// Open 在 Goldmark 打开围栏代码块时登记开头的原文范围。
func (f *fenceSpans) Open(parent ast.Node, reader text.Reader, context parser.Context) (ast.Node, parser.State) {
	_, line := reader.PeekLine()
	node, state := f.BlockParser.Open(parent, reader, context)
	if node != nil {
		f.spans = append(f.spans, line)
	}

	return node, state
}

// Continue 将 Goldmark 交给当前围栏的正文行或结束行纳入原文范围。
func (f *fenceSpans) Continue(node ast.Node, reader text.Reader, context parser.Context) parser.State {
	_, line := reader.PeekLine()
	f.spans[len(f.spans)-1].Stop = line.Stop

	return f.BlockParser.Continue(node, reader, context)
}

// stripFencedCode 统一正文换行并将围栏代码块替换为占位符，保留其余 Markdown 原文。
func stripFencedCode(source []byte) []byte {
	// 1. 在默认解析器中记录围栏原文范围，沿用列表和引用的容器边界。
	source = bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
	source = bytes.ReplaceAll(source, []byte("\r"), []byte("\n"))
	recorder := &fenceSpans{BlockParser: parser.NewFencedCodeBlockParser()}
	blocks := parser.DefaultBlockParsers()
	for i, block := range blocks {
		if block.Value == recorder.BlockParser {
			blocks[i].Value = recorder
			break
		}
	}

	markdown := parser.NewParser(
		parser.WithBlockParsers(blocks...),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)
	markdown.Parse(text.NewReader(source))

	// 2. 保留结束行的换行，让后续段落和确认项维持原有边界。
	var filtered bytes.Buffer
	cursor := 0
	for _, span := range recorder.spans {
		filtered.Write(source[cursor:span.Start])
		filtered.WriteString("[code block]")
		if source[span.Stop-1] == '\n' {
			filtered.WriteByte('\n')
		}

		cursor = span.Stop
	}

	filtered.Write(source[cursor:])
	return filtered.Bytes()
}
