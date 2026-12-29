// Package logging 汇集 Core 进程的全部日志：Core 自己的记录与插件进程输出的记录。
//
// 每条记录写到 Core 的 stderr（控制台格式或 JSON），启用日志文件后同时以完整 JSON 记录写入
// 按日期轮转的文件。记录的来源由 component 字段区分：core、plugin 或 adapter；插件与 Adapter 的记录
// 另带 plugin_id 或 adapter_id，以及 Core 补充的 session_id 与 generation_id。插件以 JSON 行写 stderr，
// [Source] 逐行解析后转成同样的记录，插件给出的同名字段被丢弃，不能覆盖 Core 补充的来源字段。
//
// Core 自己的记录按全局级别过滤；插件的记录按该来源的生效级别过滤（[Levels]）。
// stderr 可追加独立阈值，日志文件与最近记录仍按原有来源级别收集。
// 输出后的记录按来源缓存在内存中，并可订阅；级别设置由管理服务写回配置文件。
//
// 包的组成：
//   - [Open] 按 [Options] 建立 [Output]；[Output.Logger] 是 Core 自己的 Logger，[Output.EnableFile] 开始写日志文件。
//   - [Output.Plugin] 为一个插件进程建立 [Source]，[Source.Line] 的签名与 process.LogFunc 相同。
//   - [Levels] 保存全局与按来源的级别；[ProtoLevel] 把级别转成 Bootstrap 的 log_level。
//   - 控制台格式在 console.go，插件输出的解析在 source.go，日志文件的轮转与清理在 file.go。
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// 记录中表示来源的字段名。
const (
	KeyComponent    = "component" // 来源类别：ComponentCore、ComponentPlugin 或 ComponentAdapter
	KeyPluginID     = "plugin_id"
	KeyAdapterID    = "adapter_id"
	KeyInstanceID   = "instance_id"
	KeySessionID    = "session_id" // 十六进制
	KeyGenerationID = "generation_id"
	// KeyTraceID 关联同一调用链，控制台与结构化记录均保留完整值。
	KeyTraceID = "trace_id"
	// KeyMessageSummary 标记正文已包含安全的单行失败原因，控制台省略原始错误属性。
	KeyMessageSummary = "message_summary"
)

// 来源类别。
const (
	ComponentCore    = "core"
	ComponentPlugin  = string(manifest.RolePlugin)
	ComponentAdapter = string(manifest.RoleAdapter)
)

// sourceKeys 是由 Core 补充、插件不能覆盖的字段。
var sourceKeys = map[string]bool{
	KeyComponent: true, KeyPluginID: true, KeyAdapterID: true, KeyInstanceID: true,
	KeySessionID: true, KeyGenerationID: true,
}

// LevelCritical 标记 Core 或数据面临损坏、需要立即处理的严重故障。
const LevelCritical = slog.Level(12)

// LevelOff 高于任何记录的级别，用作来源级别 off：该来源的记录全部不输出。
const LevelOff = slog.Level(math.MaxInt)

// Format 选择 stderr 上的输出格式。
type Format string

// stderr 的输出格式。
const (
	FormatText Format = "text" // 控制台格式
	FormatJSON Format = "json" // 每行一个 JSON 对象，含全部字段
)

// Options 描述 Core 日志的启动设置。
type Options struct {
	Host        slog.Handler // 嵌入模式使用宿主已有的日志处理器。
	Format      Format
	Level       slog.Level  // 全局级别
	StderrLevel *slog.Level // stderr 的额外阈值；nil 时只按全局与来源级别过滤。
	// Stderr 是 Core 的 stderr。它是终端且未设置 NO_COLOR 时，控制台格式才着色。
	ConsoleOutput io.Writer // 可选文本输出协调器；颜色仍由 Stderr 决定。
	Stderr        io.Writer
	BufferRecords int // 每个来源的记录与每个订阅的后续发送队列上限，必须为正。
}

// Output 把 Core 与插件的记录写到 stderr 与日志文件；方法可以并发调用。
type Output struct {
	buffer  *recordBuffer
	levels  *Levels
	stderr  slog.Handler // 只写 stderr，带独立阈值
	file    *fileWriter  // EnableFile 之前丢弃写入
	handler slog.Handler // 共用来源过滤、stderr 与日志文件、最近记录
	core    slog.Handler // Core 来源及全局级别，是默认 Logger 的兜底出口
	hosted  bool         // Start(ctx) 的日志按宿主约定转发
}

// Open 按 opt 建立日志输出；opt.Format 不是 text 或 json 时返回错误。
func Open(opt Options) (*Output, error) {
	if opt.BufferRecords <= 0 {
		return nil, fmt.Errorf("log buffer records must be positive")
	}
	stderr := opt.Host
	if stderr == nil {
		switch opt.Format {
		case FormatText:
			writer := opt.Stderr
			if opt.ConsoleOutput != nil {
				writer = opt.ConsoleOutput
			}
			stderr = newConsoleHandler(writer, colorEnabled(opt.Stderr))
		case FormatJSON:
			stderr = slog.NewJSONHandler(opt.Stderr, &slog.HandlerOptions{AddSource: true, Level: slog.Level(math.MinInt), ReplaceAttr: logLevelAttr})
		default:
			return nil, fmt.Errorf("unknown log format %q (want %s or %s)", opt.Format, FormatText, FormatJSON)
		}
	}
	if opt.StderrLevel != nil {
		// 文件故障直接调用 Handle，仍由 MultiHandler 复核 stderr 阈值。
		stderr = slog.NewMultiHandler(&leveled{h: stderr, level: *opt.StderrLevel})
	}
	o := &Output{levels: &Levels{sources: map[string]slog.Level{}}, stderr: stderr, hosted: opt.Host != nil, buffer: &recordBuffer{limit: opt.BufferRecords, sources: map[string]*recordRing{}, subscribers: map[*subscription]struct{}{}}}
	o.levels.global.Set(opt.Level)
	o.file = &fileWriter{report: o.reportFileError}
	o.handler = &bufferedHandler{output: o, next: stderr}
	o.core = &leveled{h: o.handler.WithAttrs([]slog.Attr{slog.String(KeyComponent, ComponentCore)}), level: &o.levels.global}
	return o, nil
}

// colorEnabled 报告 w 是否是终端且未设置 NO_COLOR（https://no-color.org）。
func colorEnabled(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// Logger 返回 Core 自己的 Logger：记录带 component=core，按全局级别过滤。
func (o *Output) Logger() *slog.Logger {
	return slog.New(&contextHandler{output: o, fallback: o.core})
}

// DefaultLogger 为接管进程默认日志的 Core 路由调用，其余记录交给本输出。
func (o *Output) DefaultLogger() *slog.Logger {
	return slog.New(&contextHandler{output: o, fallback: o.core, process: true})
}

// Levels 返回全局与按来源的级别。
func (o *Output) Levels() *Levels { return o.levels }

// EnableFile 开始按 opt 写日志文件，并按上限清理旧文件。只能调用一次，调用方须已持有 core.lock，
// 避免两个 Core 写同一个文件。上限不合法时返回错误；目录或文件无法打开时只报告一次并继续运行。
func (o *Output) EnableFile(opt FileOptions) error {
	return o.file.enable(opt)
}

// FileStats 返回日志目录中轮转日志文件的当前占用大小与文件数。
func (o *Output) FileStats() (FileStats, error) { return o.file.stats() }

// ClearFiles 切换到新卷并删除旧日志，返回已释放的字节数。启用索引时由索引写入协程调用。
func (o *Output) ClearFiles() (int64, error) { return o.file.clear() }

// Close 关闭当前日志文件；之后的记录只写 stderr。
func (o *Output) Close() error { return o.file.close() }

// reportFileError 把日志文件的错误只写到 stderr，避免再次写入出错的文件。
func (o *Output) reportFileError(err error) {
	slog.New(&bufferedHandler{output: o, next: o.stderr, stderrOnly: true}).Error(fmt.Sprintf("The log file is unavailable: %v", err), KeyComponent, ComponentCore, "err", err)
}

// ReportTraceError 将追踪写入失败报告到独立出口，避免把故障写回追踪库。
func (o *Output) ReportTraceError(err error) {
	slog.New(&bufferedHandler{output: o, next: o.stderr, stderrOnly: true}).Error(
		fmt.Sprintf("Trace capture could not persist its observations: %v", err), KeyComponent, ComponentCore, "error", err)
}

// Plugin 为一次组件启动建立 [Source]；attrs 由 Core 按可信安装记录补充 Adapter 的来源类别与 ID。
func (o *Output) Plugin(pluginID, generationID string, attrs ...slog.Attr) *Source {
	return &Source{levels: o.levels, id: pluginID, h: o.Component(pluginID, generationID, attrs...)}
}

// Component 返回同进程日志目标；attrs 由 Core 绑定可信安装身份，输出时复核当前来源级别。
func (o *Output) Component(pluginID, generationID string, attrs ...slog.Attr) slog.Handler {
	return o.handler.WithAttrs(append([]slog.Attr{
		slog.String(KeyComponent, ComponentPlugin), slog.String(KeyPluginID, pluginID), slog.String(KeyGenerationID, generationID),
	}, attrs...))
}

// Levels 保存全局级别与按来源单独设置的级别；方法可以并发调用。
type Levels struct {
	global slog.LevelVar
	// mu 保护 sources。
	mu      sync.RWMutex
	sources map[string]slog.Level // 只含单独设置过的来源，其余跟随全局
}

// SetGlobal 修改全局级别，立即生效。
func (l *Levels) SetGlobal(lv slog.Level) { l.global.Set(lv) }

// Global 返回当前全局日志级别。
func (l *Levels) Global() slog.Level { return l.global.Level() }

// SetSource 为插件或 Adapter 包 id 单独设置级别（可以是 [LevelOff]），立即生效。
func (l *Levels) SetSource(id string, lv slog.Level) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sources[id] = lv
}

// InheritSource 取消 id 的单独设置，恢复跟随全局。
func (l *Levels) InheritSource(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.sources, id)
}

// Source 返回 id 的生效级别。
func (l *Levels) Source(id string) slog.Level {
	l.mu.RLock()
	lv, ok := l.sources[id]
	l.mu.RUnlock()
	if ok {
		return lv
	}
	return l.global.Level()
}

// ProtoLevel 把生效级别转成 Bootstrap 的 log_level；介于标准级别之间的值取较低的标准级别。
func ProtoLevel(lv slog.Level) pb.LogLevel {
	switch {
	case lv >= LevelOff:
		return pb.LogLevel_LOG_LEVEL_OFF
	case lv >= LevelCritical:
		return pb.LogLevel_LOG_LEVEL_CRITICAL
	case lv >= slog.LevelError:
		return pb.LogLevel_LOG_LEVEL_ERROR
	case lv >= slog.LevelWarn:
		return pb.LogLevel_LOG_LEVEL_WARN
	case lv >= slog.LevelInfo:
		return pb.LogLevel_LOG_LEVEL_INFO
	}
	return pb.LogLevel_LOG_LEVEL_DEBUG
}

// leveled 在 h 之前按 level 过滤记录。
type leveled struct {
	h     slog.Handler
	level slog.Leveler
}

// Enabled 同时应用动态最低级别和底层处理器的过滤。
func (l *leveled) Enabled(ctx context.Context, lv slog.Level) bool {
	return lv >= l.level.Level() && l.h.Enabled(ctx, lv)
}

// Handle 将已通过过滤的记录交给底层处理器。
func (l *leveled) Handle(ctx context.Context, r slog.Record) error { return l.h.Handle(ctx, r) }

// WithAttrs 绑定额外日志属性，继续共享动态最低级别。
func (l *leveled) WithAttrs(as []slog.Attr) slog.Handler {
	return &leveled{h: l.h.WithAttrs(as), level: l.level}
}

// WithGroup 绑定日志分组，继续共享动态最低级别。
func (l *leveled) WithGroup(name string) slog.Handler {
	return &leveled{h: l.h.WithGroup(name), level: l.level}
}

// logLevelAttr 将自定义级别写成协议约定的文本。
func logLevelAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.LevelKey && a.Value.Any() == LevelCritical {
		return slog.String(slog.LevelKey, "CRITICAL")
	}
	return a
}
