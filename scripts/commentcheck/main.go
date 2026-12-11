// Command commentcheck 检查 Go 源码的注释格式：step 注释的编号与空行，以及文档注释的写法。
//
// 用法：commentcheck [-fix] [file|dir]...，不给路径时检查当前目录；目录可带 /... 后缀。
//
// step 注释指函数体内独占一行、以 `// N. ` 开头的注释，其后紧接的整行注释算作它的续行。规则：
//   - step 注释前空一行；上一行以 `{`、`(` 或标签冒号（case、default、goto 标签）结尾时不空。
//   - step 注释与它介绍的代码之间不空行。
//   - 同一函数内编号从 1 起逐一递增，写 1 时开始新的一组；函数字面量在外层已有 step 时可从 1 另起一组，
//     否则与外层共用编号，例如流回调里的前几步或事务回调里的后续步骤。
//
// 函数和方法的文档注释写行为，不写「X 是……」定义句；类型、常量和变量可以写定义句。文档注释不以「用于」「该函数」
// 「此方法」开头，导出声明的文档注释以标识符开头。
// 生成的文件不检查，_test.go 只检查 step 注释。-fix 自动修正 step 注释的空行并重新格式化被修改的文件，
// 其余问题只报告。发现问题时退出码为 1，读取或解析失败时为 2。
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	stepPattern = regexp.MustCompile(`^// (\d+)\. `)
	bannedLeads = []string{"用于", "该函数", "此方法", "这个函数"}
)

type finding struct {
	file string
	line int
	text string
}

// main 解析检查选项并报告源码注释问题，以退出码表示结果。
func main() {
	fix := flag.Bool("fix", false, "fix blank lines around step comments and reformat changed files")
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		args = []string{"."}
	}
	files, err := goFiles(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	var findings []finding
	for _, file := range files {
		result, err := checkFile(file, *fix)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		findings = append(findings, result...)
	}

	for _, f := range findings {
		fmt.Printf("%s:%d: %s\n", f.file, f.line, f.text)
	}
	if len(findings) > 0 {
		os.Exit(1)
	}
}

// goFiles 展开参数中的目录，返回其中的 .go 文件，跳过 vendor、testdata 和以点开头的目录。
func goFiles(args []string) ([]string, error) {
	var files []string
	for _, arg := range args {
		arg = strings.TrimSuffix(arg, "/...")
		info, err := os.Stat(arg)
		if err != nil {
			return nil, err
		}

		if !info.IsDir() {
			files = append(files, arg)
			continue
		}

		err = filepath.WalkDir(arg, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() && path != arg && (name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			if !entry.IsDir() && strings.HasSuffix(name, ".go") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// source 保存解析后的一个文件及按行整理的 token 信息。
type source struct {
	path  string
	text  []byte
	fset  *token.FileSet
	file  *ast.File
	lines []string
	// lastToken 记录每行（从 1 计）最后一个非注释 token；没有 token 的行不在表中。
	lastToken map[int]token.Token
	steps     []step
}

// step 记录一条 step 注释：first 是 `// N. ` 所在行，last 是续行的最后一行。
type step struct {
	pos         token.Pos
	number      int
	first, last int
}

// checkFile 检查一个文件；fix 为 true 时先修正 step 注释的空行再检查其余规则。
func checkFile(path string, fix bool) ([]finding, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	src, err := parse(path, text)
	if err != nil || src == nil {
		return nil, err
	}

	if fix {
		fixed, changed, err := fixSpacing(src)
		if err != nil {
			return nil, err
		}
		if changed {
			if err := os.WriteFile(path, fixed, 0o644); err != nil {
				return nil, err
			}
			if src, err = parse(path, fixed); err != nil {
				return nil, err
			}
		}
	}

	var findings []finding
	report := func(pos token.Pos, format string, args ...any) {
		findings = append(findings, finding{file: path, line: src.fset.Position(pos).Line, text: fmt.Sprintf(format, args...)})
	}

	for _, s := range src.steps {
		if src.needsBlankBefore(s.first) {
			report(s.pos, "step comment needs a blank line before it")
		}
		if len(src.extraBlanksBefore(s.first)) > 0 {
			report(s.pos, "step comment at the start of a block must not have a blank line before it")
		}
		if s.last < len(src.lines) && strings.TrimSpace(src.lines[s.last]) == "" && !src.stepAfterBlanks(s.last) {
			report(s.pos, "step comment must be followed directly by code")
		}
	}

	for _, body := range rootBodies(src.file) {
		expected := 1
		src.checkNumbering(body, &expected, report)
	}

	if !strings.HasSuffix(path, "_test.go") {
		for _, doc := range declarationDocs(src.file) {
			if message := docProblem(doc, doc.comment.Text()); message != "" {
				report(doc.comment.Pos(), "%s", message)
			}
		}
	}
	return findings, nil
}

// parse 解析文件并收集 step 注释与每行最后的 token；生成的文件返回 nil。
func parse(path string, text []byte) (*source, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, text, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	if ast.IsGenerated(file) {
		return nil, nil
	}

	src := &source{path: path, text: text, fset: fset, file: file, lines: strings.Split(string(text), "\n"), lastToken: map[int]token.Token{}}

	// 1. 记录每行最后一个非注释 token；多行字面量记在它结束的那一行。
	var s scanner.Scanner
	s.Init(fset.File(file.Pos()), text, nil, 0)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		line := fset.Position(pos).Line + strings.Count(lit, "\n")
		src.lastToken[line] = tok
	}

	// 2. 收集函数体内独占一行的 `// N. ` 注释，紧随其后的整行注释算作续行。
	bodies := allBodies(file)
	for _, group := range file.Comments {
		for i, comment := range group.List {
			position := fset.Position(comment.Pos())
			match := stepPattern.FindStringSubmatch(comment.Text)
			if match == nil || !src.ownLine(position.Line) || !inside(bodies, comment.Pos()) {
				continue
			}
			number, _ := strconv.Atoi(match[1])
			last := position.Line
			for _, next := range group.List[i+1:] {
				line := fset.Position(next.Pos()).Line
				if line != last+1 || !src.ownLine(line) || stepPattern.MatchString(next.Text) {
					break
				}
				last = line
			}
			src.steps = append(src.steps, step{pos: comment.Pos(), number: number, first: position.Line, last: last})
		}
	}
	return src, nil
}

// ownLine 报告第 line 行（从 1 计）是否只有注释，没有代码 token。
func (s *source) ownLine(line int) bool {
	_, hasToken := s.lastToken[line]
	return !hasToken
}

// opensBlock 报告第 line 行是否以 `{`、`(` 或标签冒号结尾，其后第一行不需要空行。
func (s *source) opensBlock(line int) bool {
	switch s.lastToken[line] {
	case token.LBRACE, token.LPAREN, token.COLON:
		return true
	}
	return false
}

// needsBlankBefore 报告第 line 行的 step 注释前缺少空行：上一行不是空行，也不是块开头。
func (s *source) needsBlankBefore(line int) bool {
	if line < 2 {
		return false
	}
	return strings.TrimSpace(s.lines[line-2]) != "" && !s.opensBlock(line-1)
}

// extraBlanksBefore 返回位于块首的 step 注释前多出的空行行号（从 1 计）。
func (s *source) extraBlanksBefore(line int) []int {
	var blanks []int
	for previous := line - 1; previous >= 1; previous-- {
		if strings.TrimSpace(s.lines[previous-1]) != "" {
			if s.opensBlock(previous) {
				return blanks
			}
			return nil
		}
		blanks = append(blanks, previous)
	}
	return nil
}

// stepAfterBlanks 报告第 line 行之后跳过空行的第一行是否为另一条 step 注释；这时空行属于下一条注释。
func (s *source) stepAfterBlanks(line int) bool {
	next := line + 1
	for next <= len(s.lines) && strings.TrimSpace(s.lines[next-1]) == "" {
		next++
	}
	for _, st := range s.steps {
		if st.first == next {
			return true
		}
	}
	return false
}

// fixSpacing 在 step 注释前补空行，删去块首 step 注释前和注释与代码之间的空行；有改动时用 gofmt 格式化结果。
func fixSpacing(s *source) ([]byte, bool, error) {
	insertBefore := map[int]bool{}
	removeLine := map[int]bool{}
	for _, st := range s.steps {
		if s.needsBlankBefore(st.first) {
			insertBefore[st.first] = true
		}
		for _, blank := range s.extraBlanksBefore(st.first) {
			removeLine[blank] = true
		}
		if !s.stepAfterBlanks(st.last) {
			for next := st.last + 1; next <= len(s.lines) && strings.TrimSpace(s.lines[next-1]) == ""; next++ {
				removeLine[next] = true
			}
		}
	}
	if len(insertBefore) == 0 && len(removeLine) == 0 {
		return s.text, false, nil
	}

	var out []string
	for i, line := range s.lines {
		if insertBefore[i+1] {
			out = append(out, "")
		}
		if !removeLine[i+1] {
			out = append(out, line)
		}
	}
	formatted, err := format.Source([]byte(strings.Join(out, "\n")))
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", s.path, err)
	}
	return formatted, !bytes.Equal(formatted, s.text), nil
}

// allBodies 返回文件中所有函数声明与函数字面量的函数体。
func allBodies(file *ast.File) []*ast.BlockStmt {
	var bodies []*ast.BlockStmt
	ast.Inspect(file, func(node ast.Node) bool {
		switch fn := node.(type) {
		case *ast.FuncDecl:
			if fn.Body != nil {
				bodies = append(bodies, fn.Body)
			}
		case *ast.FuncLit:
			bodies = append(bodies, fn.Body)
		}
		return true
	})
	return bodies
}

// rootBodies 返回函数声明的函数体，以及不在任何函数内的函数字面量（例如包级变量）的函数体。
func rootBodies(file *ast.File) []*ast.BlockStmt {
	var bodies []*ast.BlockStmt
	ast.Inspect(file, func(node ast.Node) bool {
		switch fn := node.(type) {
		case *ast.FuncDecl:
			if fn.Body != nil {
				bodies = append(bodies, fn.Body)
			}
			return false
		case *ast.FuncLit:
			bodies = append(bodies, fn.Body)
			return false
		}
		return true
	})
	return bodies
}

// inside 判断源码位置是否落在给出的某个函数体内。
func inside(bodies []*ast.BlockStmt, pos token.Pos) bool {
	for _, body := range bodies {
		if pos > body.Lbrace && pos < body.Rbrace {
			return true
		}
	}
	return false
}

// checkNumbering 按位置检查 body 内的 step 编号：每个编号是 1（开始新的一组）或上一个编号加 1。
// 嵌套函数字面量的编号规则见 checkNested。
func (s *source) checkNumbering(body *ast.BlockStmt, expected *int, report func(token.Pos, string, ...any)) {
	var nested []*ast.FuncLit
	ast.Inspect(body, func(node ast.Node) bool {
		if fn, ok := node.(*ast.FuncLit); ok {
			nested = append(nested, fn)
			return false
		}
		return true
	})

	next := 0
	for _, st := range s.steps {
		if st.pos < body.Lbrace || st.pos > body.Rbrace {
			continue
		}

		// 先处理位于本条注释之前的嵌套函数字面量。
		for next < len(nested) && nested[next].Body.Rbrace < st.pos {
			s.checkNested(nested[next], expected, report)
			next++
		}
		if next < len(nested) && st.pos > nested[next].Body.Lbrace {
			continue
		}
		if st.number != *expected && st.number != 1 {
			report(st.pos, "step comment is numbered %d, want %d", st.number, *expected)
		}
		*expected = st.number + 1
	}
	for ; next < len(nested); next++ {
		s.checkNested(nested[next], expected, report)
	}
}

// checkNested 检查嵌套函数字面量的编号：外层已有 step 且字面量的第一个 step 是 1 时另起一组，
// 否则与外层共用一组，例如事务回调里的后续步骤，或流回调里的前几步。
func (s *source) checkNested(fn *ast.FuncLit, expected *int, report func(token.Pos, string, ...any)) {
	for _, st := range s.steps {
		if st.pos > fn.Body.Lbrace && st.pos < fn.Body.Rbrace {
			if st.number == 1 && *expected != 1 {
				own := 1
				s.checkNumbering(fn.Body, &own, report)
				return
			}
			break
		}
	}
	s.checkNumbering(fn.Body, expected, report)
}

type declarationDoc struct {
	name     string
	exported bool
	function bool
	comment  *ast.CommentGroup
}

// declarationDocs 返回顶层函数、方法、类型以及单独声明的常量和变量的文档注释；分组声明只取各项自己的注释。
func declarationDocs(file *ast.File) []declarationDoc {
	var docs []declarationDoc
	add := func(name *ast.Ident, function bool, comment *ast.CommentGroup) {
		if comment != nil && name.Name != "_" {
			docs = append(docs, declarationDoc{name: name.Name, exported: name.IsExported(), function: function, comment: comment})
		}
	}

	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			add(decl.Name, true, decl.Doc)
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				doc := specDoc(spec)
				if doc == nil && !decl.Lparen.IsValid() {
					doc = decl.Doc
				}
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					add(spec.Name, false, doc)
				case *ast.ValueSpec:
					if len(spec.Names) == 1 {
						add(spec.Names[0], false, doc)
					}
				}
			}
		}
	}
	return docs
}

// specDoc 读取类型或值声明单项附带的文档注释。
func specDoc(spec ast.Spec) *ast.CommentGroup {
	switch spec := spec.(type) {
	case *ast.TypeSpec:
		return spec.Doc
	case *ast.ValueSpec:
		return spec.Doc
	}
	return nil
}

// docProblem 返回文档注释不符合规范的原因；符合时返回空串。
func docProblem(doc declarationDoc, text string) string {
	name := doc.name
	text = strings.TrimSpace(text)
	if text == "" || strings.HasPrefix(text, "Deprecated:") {
		return ""
	}
	for _, lead := range bannedLeads {
		if strings.HasPrefix(text, lead) {
			return fmt.Sprintf("doc comment for %s must not start with %q; start with the identifier", name, lead)
		}
	}
	rest, startsWithName := strings.CutPrefix(text, name)
	if startsWithName && (rest == "" || !isIdentifierRune(firstRune(rest))) {
		if doc.function && strings.HasPrefix(strings.TrimLeft(rest, " "), "是") {
			return fmt.Sprintf("doc comment for %s must describe behavior, not define it as \"%s 是…\"", name, name)
		}
		return ""
	}
	if doc.exported {
		return fmt.Sprintf("doc comment for exported %s must start with its name", name)
	}
	return ""
}

// firstRune 返回字符串的首个字符；空串返回零值。
func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

// isIdentifierRune 判断字符是否属于注释检查识别的标识符。
func isIdentifierRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) && r < unicode.MaxASCII || unicode.IsDigit(r)
}
