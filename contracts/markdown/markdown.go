// Package markdown 将 CommonMark 与删除线转换成普通文本或平台无关的 UTF-16 富文本实体。
package markdown

import (
	"fmt"
	"html"
	"strings"
	"unicode/utf16"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// PlainText 转换正文，保留块结构及链接、图片的说明和 URL；HTML 原文保留。
func PlainText(content string) string {
	result, _ := render(content, true)
	return result.Text
}

// RichText 转换正文及实体；图片和 HTML 返回显式错误。
func RichText(content string) (*pb.TextSegment, error) { return render(content, false) }

type renderer struct {
	source   []byte
	plain    bool
	prefix   string
	out      strings.Builder
	units    uint32
	entities []*pb.TextEntity
}

// write 写入可见文本，在新行插入当前前缀，并同步 UTF-16 偏移。
func (r *renderer) write(s string) {
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		chunk := s
		if i >= 0 {
			chunk = s[:i+1]
		}
		if chunk != "\n" && (r.out.Len() == 0 || strings.HasSuffix(r.out.String(), "\n")) {
			r.out.WriteString(r.prefix)
			r.units += uint32(len(utf16.Encode([]rune(r.prefix))))
		}
		r.out.WriteString(chunk)
		r.units += uint32(len(utf16.Encode([]rune(chunk))))
		s = s[len(chunk):]
	}
}

// newline 在需要换行时结束当前行。
func (r *renderer) newline() {
	if r.out.Len() > 0 && !strings.HasSuffix(r.out.String(), "\n") {
		r.write("\n")
	}
}

// paragraphBreak 让纯文本块之间至少留一个空行，避免重复写入段落已有的间隔。
func (r *renderer) paragraphBreak() {
	r.newline()
	if r.out.Len() > 0 && !strings.HasSuffix(r.out.String(), "\n\n") {
		r.write("\n")
	}
}

// children 按原有节点顺序渲染子节点，返回遍历错误。
func (r *renderer) children(n ast.Node) error {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if err := r.node(c); err != nil {
			return err
		}
	}
	return nil
}

// node 将 Markdown 节点转换为平台可发送的文本和样式。
func (r *renderer) node(n ast.Node) error {
	// 1. 渲染能直接输出的节点，为内联样式记录子节点的起点。
	start := r.units
	var entity *pb.TextEntity
	switch v := n.(type) {
	case *ast.Text:
		s := v.Segment.Value(r.source)
		if !v.IsRaw() {
			s = util.UnescapePunctuations(s)
			r.write(html.UnescapeString(string(s)))
		} else {
			r.write(string(s))
		}
		if v.SoftLineBreak() || v.HardLineBreak() {
			r.write("\n")
		}
		return nil
	case *ast.String:
		r.write(string(v.Value))
		return nil
	case *ast.Image:
		if !r.plain {
			return fmt.Errorf("markdown image cannot be represented by text entities")
		}
		if err := r.children(n); err != nil {
			return err
		}
		r.write(" (" + string(v.Destination) + ")")
		return nil
	case *ast.RawHTML:
		if !r.plain {
			return fmt.Errorf("markdown HTML cannot be represented by text entities")
		}
		for i := 0; i < v.Segments.Len(); i++ {
			s := v.Segments.At(i)
			r.write(string(s.Value(r.source)))
		}
		return nil
	case *ast.HTMLBlock:
		if !r.plain {
			return fmt.Errorf("markdown HTML cannot be represented by text entities")
		}
		for i := 0; i < v.Lines().Len(); i++ {
			s := v.Lines().At(i)
			r.write(string(s.Value(r.source)))
		}
		if v.HasClosure() {
			r.write(string(v.ClosureLine.Value(r.source)))
		}
		return nil
	case *ast.Emphasis:
		typ := pb.EntityType_ENTITY_TYPE_ITALIC
		if v.Level == 2 {
			typ = pb.EntityType_ENTITY_TYPE_BOLD
		}
		entity = &pb.TextEntity{Type: typ}
	case *extast.Strikethrough:
		entity = &pb.TextEntity{Type: pb.EntityType_ENTITY_TYPE_STRIKETHROUGH}
	case *ast.CodeSpan:
		for child := v.FirstChild(); child != nil; child = child.NextSibling() {
			t := child.(*ast.Text)
			r.write(strings.ReplaceAll(string(t.Segment.Value(r.source)), "\n", " "))
		}
		if !r.plain && r.units > start {
			r.entities = append(r.entities, &pb.TextEntity{Type: pb.EntityType_ENTITY_TYPE_CODE, OffsetUtf16: start, LengthUtf16: r.units - start})
		}
		return nil
	case *ast.Link:
		entity = &pb.TextEntity{Type: pb.EntityType_ENTITY_TYPE_TEXT_LINK, Url: protoString(string(v.Destination))}
	case *ast.AutoLink:
		r.write(string(v.Label(r.source)))
		if r.plain {
			r.write(" (" + string(v.URL(r.source)) + ")")
		} else {
			r.entities = append(r.entities, &pb.TextEntity{Type: pb.EntityType_ENTITY_TYPE_TEXT_LINK, OffsetUtf16: start, LengthUtf16: r.units - start, Url: protoString(string(v.URL(r.source)))})
		}
		return nil
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		r.codeBlock(n)
		return nil
	case *ast.Heading:
		if r.plain {
			r.paragraphBreak()
		} else {
			r.newline()
			r.write(strings.Repeat("#", v.Level) + " ")
		}
	case *ast.Blockquote:
		if r.plain {
			r.paragraphBreak()
			err := r.children(n)
			r.paragraphBreak()
			return err
		}
		r.newline()
		old := r.prefix
		r.prefix += "> "
		err := r.children(n)
		r.prefix = old
		r.newline()
		return err
	case *ast.ListItem:
		return r.listItem(v)
	case *ast.ThematicBreak:
		if r.plain {
			r.paragraphBreak()
			return nil
		}
		r.newline()
		r.write("---\n")
		return nil
	}

	// 2. 输出容器的子节点，再按实际写入的 UTF-16 单位记录实体范围。
	if err := r.children(n); err != nil {
		return err
	}
	if entity != nil {
		if r.plain {
			if link, ok := n.(*ast.Link); ok {
				r.write(" (" + string(link.Destination) + ")")
			}
		} else if r.units > start {
			entity.OffsetUtf16 = start
			entity.LengthUtf16 = r.units - start
			r.entities = append(r.entities, entity)
		}
	}

	// 3. 完成实体范围后再写块分隔，使分隔符留在实体之外。
	switch n.(type) {
	case *ast.Paragraph, *ast.Heading:
		r.newline()
		if _, ok := n.Parent().(*ast.ListItem); !ok {
			r.write("\n")
		}
	case *ast.List, *ast.Blockquote:
		r.newline()
	}
	return nil
}

// codeBlock 写出代码行及块分隔；实体模式另外登记非空代码的范围和围栏语言。
func (r *renderer) codeBlock(n ast.Node) {
	// 1. 在块分隔后记录实体起点，随后写入代码行和继承的前缀。
	r.newline()
	start := r.units
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		line := lines.At(i)
		r.write(string(line.Value(r.source)))
	}

	// 2. 在写结尾分隔前记录代码范围；只有非空围栏代码实体才读取语言标记。
	if !r.plain && r.units > start {
		entity := &pb.TextEntity{Type: pb.EntityType_ENTITY_TYPE_PRE, OffsetUtf16: start, LengthUtf16: r.units - start}
		if fence, ok := n.(*ast.FencedCodeBlock); ok {
			if lang := fence.Language(r.source); len(lang) > 0 {
				entity.Language = protoString(string(lang))
			}
		}
		r.entities = append(r.entities, entity)
	}
	r.newline()
}

// listItem 写出列表项目标记，并仅在渲染其子节点期间使用对应缩进。
func (r *renderer) listItem(v *ast.ListItem) error {
	r.newline()
	list := v.Parent().(*ast.List)
	marker := "- "
	if list.IsOrdered() {
		index := list.Start
		for c := v.PreviousSibling(); c != nil; c = c.PreviousSibling() {
			index++
		}
		marker = fmt.Sprintf("%d. ", index)
	}

	r.write(marker)
	old := r.prefix
	r.prefix += strings.Repeat(" ", len(marker))
	err := r.children(v)

	r.prefix = old
	r.newline()
	return err
}

// protoString 返回字符串的地址，供可选 protobuf 字段登记存在性。
func protoString(s string) *string { return &s }

// render 解析 Markdown 并输出渲染文字与对应的样式范围。
func render(content string, plain bool) (*pb.TextSegment, error) {
	source := []byte(content)
	document := goldmark.New(goldmark.WithExtensions(extension.Strikethrough)).Parser().Parse(text.NewReader(source))
	r := &renderer{source: source, plain: plain}
	err := r.children(document)
	// 尾部块分隔保留在实体之外；实体中的代码换行不截断。
	value := r.out.String()
	var lastEntity uint32
	for _, entity := range r.entities {
		if end := entity.OffsetUtf16 + entity.LengthUtf16; end > lastEntity {
			lastEntity = end
		}
	}
	for strings.HasSuffix(value, "\n") && r.units > lastEntity {
		value = strings.TrimSuffix(value, "\n")
		r.units--
	}

	return &pb.TextSegment{Text: value, Entities: r.entities}, err
}
