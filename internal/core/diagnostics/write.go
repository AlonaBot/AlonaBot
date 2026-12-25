package diagnostics

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	contractmanifest "github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

const (
	formatVersion = 1
	dateLayout    = "2006-01-02"
)

var logName = regexp.MustCompile(`^alonabot-(\d{4}-\d{2}-\d{2})(?:\.[1-9]\d*)?\.log$`)

// Options 选择诊断内容；Since 必须为正，三组内容至少选择一组。
type Options struct {
	Since                              time.Duration
	Logs, Settings, Components, Redact bool
}

type manifest struct {
	FormatVersion int       `json:"format_version"`
	GeneratedAt   time.Time `json:"generated_at"`
	Since         string    `json:"since"`
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
	Logs          bool      `json:"logs"`
	Settings      bool      `json:"settings"`
	Components    bool      `json:"components"`
	Redact        bool      `json:"redact"`
	Files         []string  `json:"files"`
}

// Write 收集所选内容并写出 zip；调用方负责在错误时丢弃输出。
func Write(ctx context.Context, w io.Writer, src Source, opts Options) (err error) {
	if opts.Since <= 0 {
		return errors.New("since must be a positive duration")
	}
	if !opts.Logs && !opts.Settings && !opts.Components {
		return errors.New("select at least one diagnostic group")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// 1. 固定时间范围，读取来源；调用方在错误时丢弃归档。
	now := time.Now().UTC()
	snapshot, err := src.load(ctx, opts)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, snapshot.close()) }()
	archive := zip.NewWriter(w)
	defer func() { err = errors.Join(err, archive.Close()) }()
	names := []string{"manifest.json"}
	create := func(name string) (io.Writer, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, err := archive.Create(name)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
		return entry, nil
	}
	files := make(map[string][]byte)
	if opts.Settings {
		if err := snapshot.settings(ctx, files, opts.Redact); err != nil {
			return err
		}
	}
	if opts.Logs || opts.Components {
		if err := snapshot.logs(ctx, create, opts, now.Add(-opts.Since), now); err != nil {
			return err
		}
	}
	if opts.Components {
		if err := encodeFile(files, "components.json", snapshot.components); err != nil {
			return err
		}
		if err := snapshot.environment(ctx, files); err != nil {
			return err
		}
	}

	// 2. 日志已逐条压缩，剩余配置和环境按文件名写入；清单包含自身。
	remaining := make([]string, 0, len(files))
	for name := range files {
		remaining = append(remaining, name)
	}
	slices.Sort(remaining)
	for _, name := range remaining {
		entry, err := create(name)
		if err != nil {
			return err
		}
		if _, err := entry.Write(files[name]); err != nil {
			return err
		}
	}
	slices.Sort(names)
	if err := encodeFile(files, "manifest.json", manifest{formatVersion, now, opts.Since.String(), now.Add(-opts.Since), now,
		opts.Logs, opts.Settings, opts.Components, opts.Redact, names}); err != nil {
		return err
	}
	entry, err := archive.Create("manifest.json")
	if err != nil {
		return err
	}
	_, err = entry.Write(files["manifest.json"])
	return err
}

// encodeFile 将诊断 JSON 写入 files 中指定的归档项，编码失败时保留原值。
func encodeFile(files map[string][]byte, name string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	files[name] = append(raw, '\n')
	return nil
}

// settings 收集 Core 设置和各组件的有效配置，按请求遮盖凭证后加入归档。
func (s snapshot) settings(ctx context.Context, files map[string][]byte, redact bool) error {
	// 1. 收集可选的 Core 设置文件，去掉 github_download_prefix 的查询参数。
	raw, err := os.ReadFile(filepath.Join(s.DataDir, "core_config.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		value, err := decodeJSON(raw)
		if err != nil {
			return fmt.Errorf("read Core settings: %w", err)
		}

		root, _ := value.(map[string]any)
		delete(root, "github_token")
		if rawRender, exists := root["render"]; exists {
			if render, ok := rawRender.(map[string]any); ok {
				delete(render, "token")
				if endpoint, exists := render["endpoint"]; exists {
					if address, ok := endpoint.(string); !ok || settings.ValidateRenderEndpoint(address) != nil {
						render["endpoint"] = redacted
					}
				}
			} else {
				root["render"] = redacted
			}
		}
		if prefix, ok := root["github_download_prefix"].(string); ok {
			base, _, _ := strings.Cut(prefix, "?")
			root["github_download_prefix"] = base
		}

		// 脱敏模式下遮盖凭证和 Adapter 实例设置中的秘密。
		if redact {
			maskCredentials(value)
			adapters, _ := root["adapters"].(map[string]any)
			for adapterID, value := range adapters {
				adapter, ok := value.(map[string]any)
				if !ok {
					return fmt.Errorf("invalid adapter configuration for %s: expected object", adapterID)
				}
				owner, _ := adapter["package"].(string)
				var schema []byte
				for _, c := range s.components {
					if c.Role == contractmanifest.RoleAdapter && c.install.AdapterID == adapterID && (owner == "" || owner == c.ID) {
						schema, err = s.schema(ctx, c, true)
						if err != nil {
							return err
						}
						break
					}
				}
				if err := maskAdapter(adapter, schema); err != nil {
					return err
				}
			}
		}

		if err := encodeFile(files, "settings/core_config.json", value); err != nil {
			return err
		}
	}

	// 2. 收集组件有效配置。脱敏时遮盖秘密引用，否则读取引用的原值。
	for _, c := range s.components {
		if c.config == nil {
			continue
		}
		value, err := decodeJSON(c.config)
		if err != nil {
			return err
		}
		value, err = s.references(ctx, c.ID, value, redact)
		if err != nil {
			return err
		}

		// 仅在脱敏模式下按 Schema 和已有秘密路径遮盖配置值。
		if redact {
			schema, err := s.schema(ctx, c, false)
			if err != nil {
				return err
			}
			if err := maskSchema(value, schema); err != nil {
				return err
			}
			for _, path := range c.paths {
				parts := strings.Split(path, ".")
				for i, part := range parts {
					parts[i] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "."), "~0", "~")
				}
				maskPath(value, parts)
			}
		}

		if err := encodeFile(files, "settings/plugins/"+c.ID+".json", value); err != nil {
			return err
		}
	}
	return nil
}

// logs 按指定日期和时间范围读取日志文件，并汇总组件最近错误。
func (s snapshot) logs(ctx context.Context, create func(string) (io.Writer, error), opts Options, from, to time.Time) error {
	// 1. 枚举日志目录；缺少目录表示无日志可归档。
	dir := filepath.Join(s.DataDir, "logs")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	// 2. 按日期选择文件并流式读取，有需要时才创建归档条目，同时更新组件的最近错误时间。
	lastErrors := make(map[string]time.Time)
	for _, entry := range entries {
		match := logName.FindStringSubmatch(entry.Name())
		if match == nil || !entry.Type().IsRegular() {
			continue
		}

		date, err := time.ParseInLocation(dateLayout, match[1], time.Local)
		if err != nil {
			return err
		}
		if date.After(to) || (!opts.Components && date.AddDate(0, 0, 1).Before(from)) {
			continue
		}

		f, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			return err
		}
		var output io.Writer
		appendLog := func(text string) error {
			if output == nil {
				var err error
				output, err = create("logs/" + entry.Name())
				if err != nil {
					return err
				}
			}
			_, err := io.WriteString(output, text)
			return err
		}

		readErr := s.readLog(ctx, f, date, opts, from, to, lastErrors, appendLog)
		if err := errors.Join(readErr, f.Close()); err != nil {
			return fmt.Errorf("read log %s: %w", entry.Name(), err)
		}
	}
	return nil
}

// readLog 按时间范围输出日志，按选项脱敏，并在组件摘要中保留最近错误。
func (s snapshot) readLog(ctx context.Context, r io.Reader, date time.Time, opts Options, from, to time.Time, lastErrors map[string]time.Time, appendLog func(string) error) error {
	// 1. 准备整条日志的输出逻辑，让续行与首行共用时间、脱敏和归属。
	reader := bufio.NewReader(r)
	var record strings.Builder
	var stamp time.Time
	var structured *logging.Record

	flush := func() error {
		text := record.String()
		if text == "" {
			return nil
		}

		_, header, _ := strings.Cut(text, "] [")
		label, body, _ := strings.Cut(header, "] ")
		isError := strings.HasPrefix(body, "[ERRO]") || strings.HasPrefix(body, "[CRITICAL]")
		if structured != nil {
			isError = structured.Level >= slog.LevelError
			if opts.Redact {
				maskCredentials(structured.Attrs)
				encoded, err := json.Marshal(structured)
				if err != nil {
					return err
				}
				text = string(encoded) + "\n"
			}
		}

		if opts.Redact {
			text = redactText(text)
		}

		if opts.Components && isError {
			for i := range s.components {
				c := &s.components[i]
				plugin := label == "Plug:"+strings.TrimPrefix(c.ID, "alonabot-plugin-")
				adapter := c.Role == contractmanifest.RoleAdapter && (label == "Adpt:"+c.install.AdapterID || strings.HasPrefix(label, "Adpt:"+c.install.AdapterID+"/"))
				core := label == "Core" && (strings.Contains(body, " plugin_id="+c.ID+" ") || strings.HasSuffix(strings.TrimSpace(body), " plugin_id="+c.ID))
				belongs := plugin || adapter || core
				if structured != nil {
					belongs = structured.Source == c.ID || structured.Source == logging.ComponentCore && structured.Attrs[logging.KeyPluginID] == c.ID
				}
				if belongs && !stamp.Before(lastErrors[c.ID]) {
					c.LastError = strings.TrimSuffix(text, "\n")
					lastErrors[c.ID] = stamp
				}
			}
		}

		if opts.Logs && !stamp.Before(from) && !stamp.After(to) {
			if err := appendLog(text); err != nil {
				return err
			}
		}

		record.Reset()
		structured = nil
		return nil
	}

	// 2. 按首行切分记录；遇到下一条首行或文件结束时输出累积内容。
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, readErr := reader.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		if line != "" {
			if !strings.HasPrefix(line, "    ") {
				if err := flush(); err != nil {
					return err
				}
				if strings.HasPrefix(line, "{") {
					structured = &logging.Record{}
					if err := json.Unmarshal([]byte(line), structured); err != nil {
						return fmt.Errorf("decode structured log: %w", err)
					}
					stamp = structured.Time
				} else {
					clock, _, found := strings.Cut(strings.TrimPrefix(line, "["), "]")
					if !found {
						return errors.New("invalid log record header")
					}
					var err error
					stamp, err = time.ParseInLocation(dateLayout+" 15:04:05.000", date.Format(dateLayout)+" "+clock, time.Local)
					if err != nil {
						return err
					}
				}
			} else if record.Len() == 0 {
				return errors.New("log continuation without a record")
			}
			record.WriteString(line)
		}

		if errors.Is(readErr, io.EOF) {
			return flush()
		}
	}
}

// environment 统计数据目录大小，并将 Core 版本与运行环境写入归档。
func (s snapshot) environment(ctx context.Context, files map[string][]byte) error {
	// 1. 遍历数据目录，累计普通文件的字节数。
	var size int64
	err := filepath.WalkDir(s.DataDir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			size += info.Size()
		}
		return nil
	})
	if err != nil {
		return err
	}

	// 2. 综合环境变量和标记文件判断容器环境，再将结果与版本信息写入归档。
	container := os.Getenv("container") != ""
	for _, name := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(name); err == nil {
			container = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	return encodeFile(files, "environment.json", struct {
		Version      string `json:"alonabot_version"`
		OS           string `json:"os"`
		Arch         string `json:"arch"`
		GoVersion    string `json:"go_version"`
		Container    bool   `json:"container"`
		DataDirBytes int64  `json:"data_dir_bytes"`
	}{s.Version, runtime.GOOS, runtime.GOARCH, runtime.Version(), container, size})
}
