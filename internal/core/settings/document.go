package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Document 保存未展开的 JSON 文档；对象成员的顺序与文件一致。
type Document struct{ root *node }

type member struct {
	key   string
	value *node
}

type node struct {
	delimiter    json.Delim
	value        any
	members      []member
	elements     []*node
	path         string
	line, column int
}

var environmentReference = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)

// parseDocument 解析 Core 配置并要求根节点为 JSON 对象。
func parseDocument(content []byte) (*Document, error) {
	root, err := parseNode(content, "")
	if err != nil {
		return nil, err
	}
	if root.delimiter != '{' {
		return nil, root.fail(errors.New("expected an object"))
	}
	return &Document{root: root}, nil
}

// parseNode 读取一个完整 JSON 值，保留数字原文与位置并拒绝尾随内容。
func parseNode(content []byte, path string) (*node, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	root, err := readNode(decoder, content, path)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			err = errors.New("expected a single JSON value")
		}
		return nil, jsonLocation(content, decoder.InputOffset(), path, err)
	}
	return root, nil
}

// readNode 递归读取带来源位置的 JSON 节点，拒绝重复对象字段。
func readNode(decoder *json.Decoder, content []byte, path string) (*node, error) {
	// 1. 读取当前 token 并保存诊断位置；标量无需继续读取子节点。
	start := nextOffset(content, decoder.InputOffset())
	token, err := decoder.Token()
	if err != nil {
		return nil, jsonLocation(content, start, path, err)
	}

	prefix := content[:start]
	n := &node{value: token, path: path, line: bytes.Count(prefix, []byte{'\n'}) + 1, column: int(start) - bytes.LastIndexByte(prefix, '\n')}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return n, nil
	}

	// 2. 递归读取容器成员，验证对象键唯一性并消费容器结束符。
	n.delimiter = delimiter
	switch delimiter {
	case '{':
		seen := make(map[string]bool)
		for decoder.More() {
			keyOffset := nextOffset(content, decoder.InputOffset())
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, jsonLocation(content, keyOffset, path, err)
			}
			key := keyToken.(string) // Decoder 在对象中只接受字符串键。
			childPath := key
			if path != "" {
				childPath = path + "." + key
			}
			if seen[key] {
				return nil, jsonLocation(content, keyOffset, childPath, errors.New("duplicate key"))
			}
			seen[key] = true

			child, err := readNode(decoder, content, childPath)
			if err != nil {
				return nil, err
			}

			// 对象字段的诊断指向键，数组元素仍指向值。
			prefix := content[:keyOffset]
			child.line = bytes.Count(prefix, []byte{'\n'}) + 1
			child.column = int(keyOffset) - bytes.LastIndexByte(prefix, '\n')
			n.members = append(n.members, member{key: key, value: child})
		}
	case '[':
		for decoder.More() {
			child, err := readNode(decoder, content, path+"["+strconv.Itoa(len(n.elements))+"]")
			if err != nil {
				return nil, err
			}
			n.elements = append(n.elements, child)
		}
	default:
		return nil, n.fail(errors.New("unexpected closing delimiter"))
	}

	if _, err := decoder.Token(); err != nil {
		return nil, jsonLocation(content, decoder.InputOffset(), path, err)
	}
	return n, nil
}

// nextOffset 从上一个 token 末尾跳过 JSON 分隔符与空白，定位下一个键或值。
func nextOffset(content []byte, offset int64) int64 {
	for offset < int64(len(content)) {
		switch content[offset] {
		case ' ', '\n', '\r', '\t', ',', ':':
			offset++
		default:
			return offset
		}
	}
	return offset
}

// jsonLocation 计算解析错误的行列，JSON 语法错误使用解析器提供的字节位置。
func jsonLocation(content []byte, offset int64, path string, err error) error {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		offset = syntax.Offset - 1
	}
	prefix := content[:offset]
	return (&node{path: path, line: bytes.Count(prefix, []byte{'\n'}) + 1, column: int(offset) - bytes.LastIndexByte(prefix, '\n')}).fail(err)
}

// fail 以节点路径和行列补充原始错误。
func (n *node) fail(err error) error {
	path := n.path
	if path == "" {
		path = "settings"
	}
	return fmt.Errorf("%s: line %d, column %d: %w", path, n.line, n.column, err)
}

// object 按原文顺序访问对象成员，遇到类型错误或首个访问错误时返回。
func (n *node) object(visit func(string, *node) error) error {
	if n.delimiter != '{' {
		return n.fail(errors.New("expected an object"))
	}
	for _, field := range n.members {
		if err := visit(field.key, field.value); err != nil {
			return err
		}
	}
	return nil
}

// text 读取字符串节点，类型不符时返回带位置的错误。
func (n *node) text() (string, error) {
	value, ok := n.value.(string)
	if !ok {
		return "", n.fail(errors.New("expected a string"))
	}
	return value, nil
}

// integer 将 JSON 数字节点解析为 Go int，保留格式和范围错误的位置。
func (n *node) integer() (int, error) {
	number, ok := n.value.(json.Number)
	if !ok {
		return 0, n.fail(errors.New("expected an integer"))
	}
	value, err := strconv.Atoi(string(number))
	if err != nil {
		return 0, n.fail(err)
	}
	return value, nil
}

// strings 读取字符串数组，任何元素不符时舍弃已读取的部分结果。
func (n *node) strings() ([]string, error) {
	if n.delimiter != '[' {
		return nil, n.fail(errors.New("expected an array of strings"))
	}
	var values []string
	for _, child := range n.elements {
		value, err := child.text()
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

// encode 保留成员顺序和数字原文，将节点编码为紧凑 JSON。
func (n *node) encode() []byte {
	var output bytes.Buffer
	switch n.delimiter {
	case '{':
		output.WriteByte('{')
		for i, field := range n.members {
			if i > 0 {
				output.WriteByte(',')
			}
			key, _ := marshal(field.key) // 字符串总能编码为 JSON。
			output.Write(key)
			output.WriteByte(':')
			output.Write(field.value.encode())
		}
		output.WriteByte('}')
	case '[':
		output.WriteByte('[')
		for i, child := range n.elements {
			if i > 0 {
				output.WriteByte(',')
			}
			output.Write(child.encode())
		}
		output.WriteByte(']')
	default:
		scalar, _ := marshal(n.value) // 标量只来自 Decoder 接受的 JSON token。
		output.Write(scalar)
	}
	return output.Bytes()
}

// Set 设置路径末尾的键；缺失的父对象逐层创建，新键追加在对象末尾。
// path 中的每一项都表示对象键，数组通过设置整个值修改。
func (d *Document) Set(path []string, value any) error {
	content, err := marshal(value)
	if err != nil {
		return fmt.Errorf("%s: encode value: %w", strings.Join(path, "."), err)
	}
	replacement, err := parseNode(content, strings.Join(path, "."))
	if err != nil {
		return err
	}
	parent, err := d.parent(path, true)
	if err != nil {
		return err
	}
	key := path[len(path)-1]
	index := parent.index(key)
	if index < 0 {
		parent.members = append(parent.members, member{key: key, value: replacement})
	} else {
		parent.members[index].value = replacement
	}
	return nil
}

// Delete 删除路径末尾的键；路径缺失时保持原文，经过非对象值时返回错误。
func (d *Document) Delete(path []string) error {
	parent, err := d.parent(path, false)
	if err != nil {
		return err
	}
	if parent == nil {
		return nil
	}
	if index := parent.index(path[len(path)-1]); index >= 0 {
		parent.members = slices.Delete(parent.members, index, index+1)
	}
	return nil
}

// parent 查找键路径的父对象。create 为真时原地创建缺失的中间对象。
func (d *Document) parent(path []string, create bool) (*node, error) {
	if len(path) == 0 {
		return nil, errors.New("settings: path must contain a key")
	}
	parent := d.root
	for i, key := range path[:len(path)-1] {
		if parent.delimiter != '{' {
			return nil, parent.fail(errors.New("expected an object in key path"))
		}
		index := parent.index(key)
		if index < 0 {
			if !create {
				return nil, nil
			}
			parent.members = append(parent.members, member{key: key, value: &node{delimiter: '{', path: strings.Join(path[:i+1], "."), line: parent.line, column: parent.column}})
			index = len(parent.members) - 1
		}
		parent = parent.members[index].value
	}
	if parent.delimiter != '{' {
		return nil, parent.fail(errors.New("expected an object in key path"))
	}
	return parent, nil
}

// index 返回指定键在对象成员中的下标，缺失时返回 -1。
func (n *node) index(key string) int {
	return slices.IndexFunc(n.members, func(field member) bool { return field.key == key })
}

// formatted 返回缩进的配置 JSON，并以换行结尾。
func (d *Document) formatted() ([]byte, error) {
	var content bytes.Buffer
	if err := json.Indent(&content, d.root.encode(), "", "  "); err != nil {
		return nil, err
	}
	content.WriteByte('\n')
	return content.Bytes(), nil
}

// marshal 编码 JSON 值，保留 HTML 字符原文并去除编码器追加的换行。
func marshal(value any) ([]byte, error) {
	var content bytes.Buffer
	encoder := json.NewEncoder(&content)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(content.Bytes(), []byte{'\n'}), nil
}
