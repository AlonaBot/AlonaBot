package message

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
)

const standardFormatVersion uint32 = 1

// FormatKey 标识标准或扩展格式的名称与版本。
type FormatKey struct {
	Name    string
	Version uint32
}

// StandardFormat 标识 SDK 的标准消息格式。
type StandardFormat string

const (
	// StandardText 标识普通文本。
	StandardText StandardFormat = "text"
	// StandardMarkdown 标识 Markdown 文本。
	StandardMarkdown StandardFormat = "markdown"
	// StandardMention 标识用户提及。
	StandardMention StandardFormat = "mention"
	// StandardImage 标识图片。
	StandardImage StandardFormat = "image"
	// StandardVideo 标识视频。
	StandardVideo StandardFormat = "video"
	// StandardVoice 标识语音。
	StandardVoice StandardFormat = "voice"
	// StandardFile 标识文件。
	StandardFile StandardFormat = "file"
	// StandardQuote 标识引用。
	StandardQuote StandardFormat = "quote"
	// StandardForward 标识转发。
	StandardForward StandardFormat = "forward"
	// StandardButtons 标识按钮。
	StandardButtons StandardFormat = "buttons"
)

// Key 返回标准格式的版本身份。
func (f StandardFormat) Key() FormatKey {
	return FormatKey{Name: string(f), Version: standardFormatVersion}
}

// ExtensionDefinition 绑定扩展格式身份、载荷类型与展示元数据。
type ExtensionDefinition[T any] struct {
	key          FormatKey
	description  string
	example      json.RawMessage // Describe 编码的只读快照；nil 表示未提供或编码失败。
	exampleError error           // 保留 Describe 时的原始编码错误。
}

// ExtensionFormat declares a platform-prefixed message format and its schema version.
//
//	receipt := message.ExtensionFormat[Receipt]("shop.receipt", 1)
//
// T must be a struct.
func ExtensionFormat[T any](name string, version uint32) ExtensionDefinition[T] {
	return ExtensionDefinition[T]{key: FormatKey{Name: name, Version: version}}
}

// Key 返回格式的名称与版本。
func (d ExtensionDefinition[T]) Key() FormatKey { return d.key }

// Describe 返回附带用途说明和示例 JSON 快照的定义副本；输入后续修改不影响快照。
// 编码错误保留到 Descriptor 和注册转换时报告，再次 Describe 会替换快照及错误。
func (d ExtensionDefinition[T]) Describe(description string, example T) ExtensionDefinition[T] {
	d.description = description
	d.example, d.exampleError = json.Marshal(example)
	if d.exampleError != nil {
		d.exampleError = fmt.Errorf("extension %q example: %w", d.key.Name, d.exampleError)
	}
	return d
}

// Descriptor 推导扩展载荷 Schema 并返回独立的示例字节；失败时保留已知身份、说明和原始错误。
func (d ExtensionDefinition[T]) Descriptor() (format MessageFormat, err error) {
	// 1. 复制元数据与示例快照，任何推导结果都保留 Describe 时的编码错误。
	format = MessageFormat{Name: d.key.Name, Version: d.key.Version, AdapterID: d.adapterID(), Status: SupportSupported, Description: d.description, ExampleJSON: bytes.Clone(d.example)}
	defer func() { err = errors.Join(err, d.exampleError) }()

	// 2. 核对载荷类别并从同一类型生成 Schema。
	if reflect.TypeFor[T]().Kind() != reflect.Struct {
		return format, fmt.Errorf("extension %q payload must be a struct", d.key.Name)
	}

	schema, err := messagecodec.Schema[T]()
	if err != nil {
		return format, fmt.Errorf("extension %q schema: %w", d.key.Name, err)
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return format, fmt.Errorf("extension %q schema: %w", d.key.Name, err)
	}
	format.SchemaJSON = raw
	return format, nil
}

// adapterID 取完整扩展名最后一个点前的平台标识；缺少分隔符时返回空串。
func (d ExtensionDefinition[T]) adapterID() string {
	index := strings.LastIndexByte(d.key.Name, '.')
	if index < 0 {
		return ""
	}
	return d.key.Name[:index]
}

// Segment 编码扩展载荷，编码错误随片段保留到发送入口。
func (d ExtensionDefinition[T]) Segment(payload T) Segment {
	return Extension(d.adapterID(), d.key.Name, d.key.Version, payload)
}

// Decode 核对扩展身份并解码载荷。
func (d ExtensionDefinition[T]) Decode(segment Segment) (T, error) {
	// 1. 核对片段身份及构造时保存的编码错误。
	var value T
	extension, ok := segment.(ExtensionSegment)
	if !ok || extension.Name != d.key.Name || extension.Version != d.key.Version || extension.AdapterID != d.adapterID() {
		return value, fmt.Errorf("extension does not match %q version %d", d.key.Name, d.key.Version)
	}
	if err := messagecodec.Error(extension); err != nil {
		return value, err
	}

	// 2. 按定义类型读取载荷。
	if err := json.Unmarshal([]byte(extension.PayloadJSON), &value); err != nil {
		return value, fmt.Errorf("decode extension %q: %w", d.key.Name, err)
	}
	return value, nil
}
