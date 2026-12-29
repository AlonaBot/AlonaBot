// Command doccheck 检查仓库文档里的引用是否仍然有效。
//
// 用法：在仓库根目录运行 doccheck，只读取 Git 已跟踪的文件。规则：
//   - Markdown 的相对链接，以及指向本仓库 main 分支的 GitHub 链接，目标文件或目录必须存在；带锚点时目标页要有对应标题或 id。
//   - Go 注释和 Markdown 行内代码写出的文件路径必须存在，「包路径.符号」的包目录必须存在。
//   - 数据库表结构页每一节列出的表，与该节链接的 SQL 建出的表一致。
//
// 变更记录和升级说明描述旧版本，不检查其中的行内代码路径。发现问题时退出码为 1，读取失败时为 2。
package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	tableast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// schemaPage 是列出全部数据表的页面。
const schemaPage = "docs/architecture/database-schema.md"

// markdownSuffix 标识需要解析链接与标题的文件。
const markdownSuffix = ".md"

var (
	// repositoryURL 匹配指向本仓库 main 分支的 GitHub 地址，剩余部分是仓库内路径。
	repositoryURL = regexp.MustCompile(`^https://github\.com/AlonaBot/AlonaBot/(?:blob|tree)/main/`)
	// repositoryPath 匹配以源码或文档目录开头、末段带点的写法，即文件路径或「包路径.符号」，末段拆成点前和点后两组。
	// 不带点的目录不匹配，因为文档也用同样的写法举例说明组件仓库的目录。
	repositoryPath = regexp.MustCompile(`^((?:\.agents|\.github|changelog|cmd|contracts|docs|embedded|examples|internal|plugintest|scripts|sdk|tests)(?:/[\w.\-]+)*/[\w\-]+)\.([\w.\-]+)$`)
	// fileExtension 匹配文档会引用的文件扩展名，用来区分文件与 Go 符号。
	fileExtension = regexp.MustCompile(`(?:^|\.)(?:go|md|sql|proto|py|json|ya?ml|html|css|js|svg|png|txt|mod|sum)$`)
	// commentPath 在 Go 注释里找出文档路径。
	commentPath = regexp.MustCompile(`\bdocs/[\w.\-/]+\.md\b`)
	// htmlAnchor 匹配页面用 HTML 显式声明的锚点。
	htmlAnchor = regexp.MustCompile(`<a\s+(?:id|name)="([^"]+)"`)
	// tableChange 匹配 SQL 中创建、删除和改名数据表的语句。
	tableChange = regexp.MustCompile(`(?im)^\s*(?:CREATE\s+(?:VIRTUAL\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(\w+)|DROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?(\w+)|ALTER\s+TABLE\s+(\w+)\s+RENAME\s+TO\s+(\w+))`)
)

// page 是解析后的 Markdown 文件。
type page struct {
	source  []byte
	root    ast.Node
	anchors map[string]bool
}

// repository 保存已跟踪的路径和已解析的页面。
type repository struct {
	paths map[string]bool // 文件与它们的各级目录。
	files []string
	pages map[string]*page
}

func main() {
	problems, err := check()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for _, problem := range problems {
		fmt.Println(problem)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
}

// check 返回全部问题，每条以文件路径和行号开头。
func check() ([]string, error) {
	repo, err := load()
	if err != nil {
		return nil, err
	}

	var problems []string
	for _, name := range repo.files {
		switch path.Ext(name) {
		case markdownSuffix:
			problems = append(problems, repo.checkPage(name)...)
		case ".go":
			found, err := repo.checkComments(name)
			if err != nil {
				return nil, err
			}
			problems = append(problems, found...)
		}
	}
	tables, err := repo.checkTables()
	return append(problems, tables...), err
}

// load 列出已跟踪的文件并解析全部 Markdown 页面。
func load() (*repository, error) {
	output, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("list tracked files: %w", err)
	}

	repo := &repository{paths: map[string]bool{".": true}, pages: map[string]*page{}}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(output), "\x00"), "\x00") {
		// 1. 工作区已删除、尚未暂存的文件按不存在处理。
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		repo.files = append(repo.files, name)
		for at := name; at != "."; at = path.Dir(at) {
			repo.paths[at] = true
		}

		// 2. 锚点检查会跨页读取，先解析全部页面。
		if path.Ext(name) != markdownSuffix {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		repo.pages[name] = parsePage(source)
	}
	return repo, nil
}

// parsePage 解析页面并按 GitHub 的规则收集锚点，重复标题依次加 -1、-2 后缀。
func parsePage(source []byte) *page {
	markdown := goldmark.New(goldmark.WithExtensions(extension.GFM))
	result := &page{source: source, root: markdown.Parser().Parse(text.NewReader(source)), anchors: map[string]bool{}}
	for _, match := range htmlAnchor.FindAllSubmatch(source, -1) {
		result.anchors[string(match[1])] = true
	}

	seen := map[string]int{}
	walk(result.root, func(node ast.Node) {
		if node.Kind() != ast.KindHeading {
			return
		}
		anchor := headingAnchor(plainText(node, source))
		if count := seen[anchor]; count > 0 {
			result.anchors[fmt.Sprintf("%s-%d", anchor, count)] = true
		} else {
			result.anchors[anchor] = true
		}
		seen[anchor]++
	})
	return result
}

// walk 按文档顺序访问每个节点一次。
func walk(root ast.Node, visit func(ast.Node)) {
	// 访问函数不返回错误，遍历也就不会失败。
	_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			visit(node)
		}
		return ast.WalkContinue, nil
	})
}

// plainText 拼接节点内的文字，去掉强调、链接和行内代码的标记。
func plainText(node ast.Node, source []byte) string {
	var out strings.Builder
	walk(node, func(child ast.Node) {
		switch child := child.(type) {
		case *ast.Text:
			out.Write(child.Segment.Value(source))
		case *ast.String:
			out.Write(child.Value)
		}
	})
	return out.String()
}

// headingAnchor 将标题转为 GitHub 锚点：转小写，空格换成连字符，只保留文字、数字、连字符和下划线。
func headingAnchor(title string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-', r == '_', unicode.IsLetter(r), unicode.IsMark(r), unicode.IsNumber(r):
			return unicode.ToLower(r)
		default:
			return -1
		}
	}, title)
}

// checkPage 检查一页的链接和行内代码路径。
func (r *repository) checkPage(name string) []string {
	current := r.pages[name]
	historical := strings.HasPrefix(name, "changelog/") || strings.HasPrefix(name, "docs/upgrading/")

	var problems []string
	line := 1
	report := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s:%d: ", name, line)+fmt.Sprintf(format, args...))
	}
	walk(current.root, func(node ast.Node) {
		if node.Type() == ast.TypeBlock && node.Lines().Len() > 0 {
			line = lineAt(current.source, node.Lines().At(0).Start)
		}
		switch node := node.(type) {
		case *ast.Text:
			line = lineAt(current.source, node.Segment.Start)
		case *ast.Link:
			if problem := r.checkLink(name, string(node.Destination)); problem != "" {
				report("%s", problem)
			}
		case *ast.Image:
			if problem := r.checkLink(name, string(node.Destination)); problem != "" {
				report("%s", problem)
			}
		case *ast.CodeSpan:
			written := plainText(node, current.source)
			if !historical && !r.codePathExists(written) {
				report("path %s does not exist", written)
			}
		}
	})
	return problems
}

// codePathExists 判断行内代码写出的仓库路径是否存在，不是仓库路径时返回 true。「包路径.符号」只核对包目录。
func (r *repository) codePathExists(written string) bool {
	match := repositoryPath.FindStringSubmatch(written)
	if match == nil || r.paths[written] {
		return true
	}
	return !fileExtension.MatchString(match[2]) && r.paths[match[1]]
}

// lineAt 返回字节偏移所在的行号，从 1 开始。
func lineAt(source []byte, offset int) int {
	return bytes.Count(source[:offset], []byte{'\n'}) + 1
}

// checkLink 返回链接失效的说明；链接有效或指向其他网站时返回空字符串。
func (r *repository) checkLink(from, destination string) string {
	target, anchor, ok := resolve(from, destination)
	if !ok {
		return ""
	}
	if !r.paths[target] {
		return fmt.Sprintf("link target %s does not exist", destination)
	}
	if destinationPage := r.pages[target]; destinationPage != nil && anchor != "" && !destinationPage.anchors[anchor] {
		return fmt.Sprintf("link anchor %s does not exist", destination)
	}
	return ""
}

// resolve 将链接换算为仓库内路径与锚点，指向其他网站或其他分支时 ok 为 false。
func resolve(from, destination string) (target, anchor string, ok bool) {
	base := path.Dir(from)
	if prefix := repositoryURL.FindString(destination); prefix != "" {
		destination, base = strings.TrimPrefix(destination, prefix), "."
	}
	parsed, err := url.Parse(destination)
	if err != nil {
		// 无法解析的地址原样返回，由调用方报告目标不存在。
		return destination, "", true
	}
	if parsed.Scheme != "" || parsed.Host != "" {
		return "", "", false
	}

	if parsed.Path == "" {
		return from, parsed.Fragment, true
	}
	if strings.HasPrefix(parsed.Path, "/") {
		base = "."
	}
	return path.Join(base, parsed.Path), parsed.Fragment, true
}

// checkComments 检查 Go 注释里写出的文档路径。
func (r *repository) checkComments(name string) ([]string, error) {
	source, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	if !commentPath.Match(source) {
		return nil, nil
	}
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, name, source, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	var problems []string
	for _, group := range parsed.Comments {
		for _, comment := range group.List {
			for _, written := range commentPath.FindAllString(comment.Text, -1) {
				if !r.paths[written] {
					problems = append(problems, fmt.Sprintf("%s: path %s does not exist", files.Position(comment.Pos()), written))
				}
			}
		}
	}
	return problems, nil
}

// checkTables 逐节比较数据库表结构页列出的表与该节链接的 SQL 建出的表。
func (r *repository) checkTables() ([]string, error) {
	current := r.pages[schemaPage]
	if current == nil {
		return []string{schemaPage + ": page listing database tables does not exist"}, nil
	}

	// 1. 按二级标题分节，收集表格首列的表名和链接的 SQL 文件。
	type section struct {
		title  string
		listed map[string]bool
		files  []string
	}
	var sections []*section
	walk(current.root, func(node ast.Node) {
		if heading, ok := node.(*ast.Heading); ok && heading.Level == 2 {
			sections = append(sections, &section{title: plainText(node, current.source), listed: map[string]bool{}})
		}
		if len(sections) == 0 {
			return
		}
		latest := sections[len(sections)-1]
		if link, ok := node.(*ast.Link); ok {
			target, _, _ := resolve(schemaPage, string(link.Destination))
			for _, name := range r.files {
				if path.Ext(name) == ".sql" && (name == target || strings.HasPrefix(name, target+"/")) {
					latest.files = append(latest.files, name)
				}
			}
		}
		if node.Kind() == tableast.KindTableRow {
			latest.listed[plainText(node.FirstChild(), current.source)] = true
		}
	})

	// 2. 按文件名顺序应用 SQL，得到最终的表。
	var problems []string
	for _, section := range sections {
		if len(section.files) == 0 {
			if len(section.listed) > 0 {
				problems = append(problems, fmt.Sprintf("%s: section %s links no SQL file", schemaPage, section.title))
			}
			continue
		}
		created := map[string]bool{}
		for _, name := range section.files {
			source, err := os.ReadFile(name)
			if err != nil {
				return nil, err
			}
			applyTables(created, string(source))
		}

		// 3. 两个方向都报告，漏写和多写的表都会让读者找错位置。
		for _, table := range slices.Sorted(maps.Keys(created)) {
			if !section.listed[table] {
				problems = append(problems, fmt.Sprintf("%s: section %s does not list table %s", schemaPage, section.title, table))
			}
		}
		for _, table := range slices.Sorted(maps.Keys(section.listed)) {
			if !created[table] {
				problems = append(problems, fmt.Sprintf("%s: section %s lists unknown table %s", schemaPage, section.title, table))
			}
		}
	}
	return problems, nil
}

// applyTables 按语句顺序更新 tables。
func applyTables(tables map[string]bool, source string) {
	for _, match := range tableChange.FindAllStringSubmatch(source, -1) {
		created, dropped, renamed, renamedTo := match[1], match[2], match[3], match[4]
		delete(tables, dropped)
		delete(tables, renamed)
		if name := created + renamedTo; name != "" {
			tables[name] = true
		}
	}
}
