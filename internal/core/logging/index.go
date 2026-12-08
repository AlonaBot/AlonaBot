package logging

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/logscope"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// fileIdentity 扩展持久日志，旧管理出口仍按 Record 编码。
type fileIdentity struct {
	RecordID    string `json:"record_id,omitempty"`
	SpanID      string `json:"span_id,omitempty"`
	CoreTraceID string `json:"core_trace_id,omitempty"`
	TraceEpoch  string `json:"trace_epoch,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	CallID      string `json:"call_id,omitempty"`
}

// fileJSON 保存稳定身份和可信来源字段，旧 Record 编码不携带这些字段。
func (r Record) fileJSON(ctx context.Context, coreCall bool, session string, attrs map[string]any) ([]byte, error) {
	// 1. 分配稳定记录 ID，并按 Core 或组件 Session 补入关联身份。
	var id [16]byte
	rand.Read(id[:])
	identity := fileIdentity{RecordID: hex.EncodeToString(id[:]), SessionID: session}
	if coreCall {
		if trace := wire.CallTraceFrom(ctx); trace != nil {
			identity.SpanID = trace.SpanID()
			identity.CoreTraceID, identity.TraceEpoch = trace.LogRecovery()
		}
	}
	if session != "" {
		var call uint64
		if !logscope.HasBoundCall(ctx) {
			_, call = wire.CallLog(ctx)
		}
		if call == 0 {
			for _, key := range []string{wire.LogCallIDKey, "call_id"} {
				if value, ok := attrs[key].(json.Number); ok {
					call, _ = strconv.ParseUint(value.String(), 10, 64)
					if call != 0 {
						break
					}
				}
			}
		}
		if call != 0 {
			identity.CallID = strconv.FormatUint(call, 10)
		}
	}

	// 2. 保留原记录的字段形状，写入文件索引字段和规范日志级别。
	type record Record
	level := r.Level.String()
	if r.Level == LevelCritical {
		level = "CRITICAL"
	}
	return json.Marshal(struct {
		record
		fileIdentity
		Level string `json:"level"`
	}{record(r), identity, level})
}

// IndexFile 标识已存在的日期分卷和读取时可用的长度。
type IndexFile struct {
	Name, Day string
	Volume    int
	Size      int64
	Sealed    bool // 已确认不会再追加。
}

// IndexFiles 返回可追赶的日志分卷，顺序与现有历史读取一致。
func IndexFiles(dir string) ([]IndexFile, error) {
	writer := fileWriter{opt: FileOptions{Dir: dir}}
	files, err := writer.list()
	if err != nil {
		return nil, err
	}
	result := make([]IndexFile, 0, len(files))
	for i, file := range files {
		result = append(result, IndexFile{Name: file.name, Day: file.day, Volume: file.index, Size: file.size, Sealed: i < len(files)-1})
	}
	return result, nil
}

// IndexedRecord 描述原始记录的位置和索引所需的身份。
type IndexedRecord struct {
	Record
	fileIdentity
	Offset, Length int64
	Err            error
}

// OpenRetainedLog 在已打开的日志目录内核对文件身份并打开普通日志卷。
func OpenRetainedLog(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	if !logFileName.MatchString(name) {
		return nil, nil, fmt.Errorf("invalid indexed log file name: %q", name)
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("indexed log file is not a regular file: %q", name)
	}

	file, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, nil, errors.Join(err, file.Close())
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, nil, errors.Join(fmt.Errorf("indexed log file changed while opening: %q", name), file.Close())
	}
	return file, opened, nil
}

// ReadIndex 读取固定文件长度内的完整记录，保留旧文本的续行与精确字节位置。
func ReadIndex(root *os.Root, file IndexFile, start int64, limit int) (result []IndexedRecord, failure error) {
	f, _, err := OpenRetainedLog(root, file.Name)
	if err != nil {
		return nil, err
	}
	defer func() { failure = errors.Join(failure, f.Close()) }()
	date, err := time.ParseInLocation(dateLayout, file.Day, time.Local)
	if err != nil {
		return nil, err
	}
	reader := bufio.NewReader(io.NewSectionReader(f, start, file.Size-start))
	var records []IndexedRecord
	var previous strings.Builder
	position, begin := start, start

	flush := func() {
		if previous.Len() == 0 {
			return
		}
		raw := strings.TrimSuffix(previous.String(), "\n")
		row := IndexedRecord{Offset: begin, Length: int64(previous.Len())}
		row.Record, row.Err = parseHistory(raw, date)
		if row.Err == nil && strings.HasPrefix(raw, "{") {
			row.Err = json.Unmarshal([]byte(raw), &row.fileIdentity)
		}
		records = append(records, row)
		previous.Reset()
	}
	for len(records) < limit {
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return records, fmt.Errorf("read log index file: %w", err)
		}
		if len(line) == 0 {
			flush()
			break
		}
		if !strings.HasPrefix(line, continuationIndent) {
			flush()
			if len(records) == limit {
				break
			}
			begin = position
		}
		position += int64(len(line))
		previous.WriteString(line)
		// JSONL 的记录边界明确，新条目到达时无需等待下一个首行。
		if strings.HasPrefix(previous.String(), "{") && strings.HasSuffix(line, "\n") {
			flush()
		}
		if errors.Is(err, io.EOF) {
			if !file.Sealed && strings.HasPrefix(previous.String(), "{") && !strings.HasSuffix(line, "\n") {
				break
			}
			flush()
			break
		}
	}
	return records, nil
}

// unfinishedTail 识别追加时可能破坏的未换行尾部，保留旧卷并换卷。
func unfinishedTail(path string, size int64) (bool, error) {
	if size == 0 {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	var last [1]byte
	_, readErr := file.ReadAt(last[:], size-1)
	return last[0] != '\n', errors.Join(readErr, file.Close())
}

// ParseIndexedRecord 解码已定位的原始记录，包括旧文本的续行。
func ParseIndexedRecord(body []byte, day string) (Record, error) {
	var date time.Time
	if !bytes.HasPrefix(body, []byte("{")) {
		var err error
		date, err = time.ParseInLocation(dateLayout, day, time.Local)
		if err != nil {
			return Record{}, err
		}
	}
	return parseHistory(strings.TrimSuffix(string(body), "\n"), date)
}

// MatchIndexedRecord 检索已定位的正文和属性，新日志只解码供筛选使用的字段。
func MatchIndexedRecord(body []byte, day, word string) (bool, error) {
	if bytes.HasPrefix(body, []byte("{")) {
		var record struct {
			Message string
			Attrs   json.RawMessage
			TraceID string `json:"trace_id"`
		}
		if err := json.Unmarshal(body, &record); err != nil {
			return false, fmt.Errorf("decode indexed log text: %w", err)
		}
		return strings.Contains(strings.ToLower(record.Message), word) ||
			strings.Contains(strings.ToLower(string(record.Attrs)), word) ||
			strings.Contains(strings.ToLower(record.TraceID), word), nil
	}

	record, err := ParseIndexedRecord(body, day)
	if err != nil {
		return false, err
	}
	attrs, err := json.Marshal(record.Attrs)
	if err != nil {
		return false, err
	}
	return strings.Contains(strings.ToLower(record.Message), word) || strings.Contains(strings.ToLower(string(attrs)), word), nil
}
