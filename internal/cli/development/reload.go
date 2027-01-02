package development

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
)

// developmentConfig 读取下次启动使用的配置原文，缺省为空对象。
func developmentConfig(dataDir, id string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "plugins", id, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "{}", nil
	}
	return string(raw), err
}

// Reloader 接收已经准备好的热重载操作。
type Reloader interface {
	RestartDevelopment(ctx context.Context, id string, replacement *launch.Development) error
	ReloadSettings(context.Context) error
	RestartInstance(ctx context.Context, adapterID, instanceID string) error
}

// Poll 比较工程与设置快照，提交重建、设置重读及指定实例重启，直至 ctx 结束。
func (p *Projects) Poll(ctx context.Context, core Reloader, interval time.Duration) {
	// 1. 建立轮询节奏与 Core 设置快照，作为实例差异比较的起点。
	projects, dataDir := p.projects, p.dataDir
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	settings, err := developmentSettings(dataDir, projects)
	if err != nil {
		slog.Error("read development settings", "error", err)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		// 2. 先读取并比较工程源码与配置；需要新产物时构建成功才请求组件重启。
		for i := range projects {
			project := &projects[i]
			if !project.native {
				continue
			}

			sources, err := developmentSources(project.dir, dataDir)
			if err != nil {
				slog.Error("scan development project", "plugin_id", project.manifest.ID, "error", err)
				continue
			}
			configuration, err := developmentConfig(dataDir, project.manifest.ID)
			if err != nil {
				slog.Error("read development config", "plugin_id", project.manifest.ID, "error", err)
				continue
			}

			var replacement *launch.Development
			if !reflect.DeepEqual(sources, project.sources) {
				project.sources = sources
				next, err := buildNative(ctx, project, p.output)
				if err != nil {
					slog.Error("development build failed", "plugin_id", project.manifest.ID, "error", err)
					continue
				}
				replacement = &next
			}

			if replacement != nil || configuration != project.config {
				project.config = configuration
				if err := core.RestartDevelopment(ctx, project.manifest.ID, replacement); err != nil {
					slog.Error("development restart failed", "plugin_id", project.manifest.ID, "error", err)
				}
			}
		}

		// 3. 再核对 Core 设置和实例覆盖，分别发布设置或重启受影响的实例。
		next, err := developmentSettings(dataDir, projects)
		if err != nil {
			slog.Error("read development settings", "error", err)
			continue
		}

		// Core 设置先发布，实例在同一轮重启时即可读取新的管理员、前缀与语言。
		if next.core != settings.core {
			if err := core.ReloadSettings(ctx); err != nil {
				slog.Error("development settings reload failed", "error", err)
				continue
			}
		}

		for _, project := range projects {
			id := project.manifest.AdapterID
			if id == "" {
				continue
			}

			keys := make(map[string]bool)
			for instance := range settings.instances[id] {
				keys[instance] = true
			}
			for instance := range next.instances[id] {
				keys[instance] = true
			}

			for instance := range keys {
				if next.instances[id][instance] != settings.instances[id][instance] {
					if err := core.RestartInstance(ctx, id, instance); err != nil {
						slog.Error("development instance restart failed", "adapter_id", id, "instance_id", instance, "error", err)
					}
				}
			}
		}

		settings = next
	}
}

type developmentSettingsSnapshot struct {
	instances map[string]map[string]string
	core      string // 排除开发 Adapter 实例后的规范 JSON，其他设置变化只触发 ReloadSettings。
}

// developmentSettings 分别记录可独立重启的实例和其余 Core 设置。
func developmentSettings(dataDir string, projects []project) (developmentSettingsSnapshot, error) {
	// 1. 读取整份 Core 配置，确认文件只含一个 JSON 值并保留数字精度。
	result := developmentSettingsSnapshot{instances: make(map[string]map[string]string)}
	raw, err := os.ReadFile(filepath.Join(dataDir, "core_config.json"))
	if err != nil {
		return result, err
	}

	var document map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return result, err
	}

	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			err = errors.New("unexpected value after core settings")
		}
		return result, err
	}

	// 2. 将开发 Adapter 的实例配置单独快照，供实例级变更比较。
	adapters := make(map[string]any)
	if value, exists := document["adapters"]; exists {
		var ok bool
		adapters, ok = value.(map[string]any)
		if !ok {
			return result, errors.New("adapters must be an object")
		}
	}

	for _, project := range projects {
		id := project.manifest.AdapterID
		if id == "" {
			continue
		}
		value, exists := adapters[id]
		if !exists {
			continue
		}
		group, ok := value.(map[string]any)
		if !ok {
			return result, fmt.Errorf("adapters.%s must be an object", id)
		}

		value, exists = group["instances"]
		if !exists {
			continue
		}
		instances, ok := value.(map[string]any)
		if !ok {
			return result, fmt.Errorf("adapters.%s.instances must be an object", id)
		}

		result.instances[id] = make(map[string]string)
		for instance, value := range instances {
			canonical, err := json.Marshal(value)
			if err != nil {
				return result, err
			}
			result.instances[id][instance] = string(canonical)
		}

		delete(group, "instances")
	}

	// 3. 编码移除开发实例后的配置，以便独立判断其余 Core 设置的变化。
	canonical, err := json.Marshal(document)
	result.core = string(canonical)
	return result, err
}

// developmentSources 按工程目录保存输入原文；比较内容可识别同大小、同时间戳的替换。
func developmentSources(dir, dataDir string) (map[string]string, error) {
	// 1. 枚举工程文件并收集 go:embed 模式，为后续保留非 Go 资源建立依据。
	files := make(map[string]string)
	var embeds []string
	// 清单写到一半时按无页面处理，由随后的构建报告一次错误，避免每轮扫描重复记录。
	var pages, pageDir string
	skills := manifest.DefaultSkillsDirectory + "/"
	if m, err := authorManifest(dir); err == nil {
		if m.Skills != "" {
			skills = m.Skills + "/"
		}
		if m.Pages != nil {
			pages = m.Pages.Dir + "/"
			pageDir = filepath.Join(dir, filepath.FromSlash(m.Pages.Dir))
		}
	}

	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		inPages := pageDir != "" && (path == pageDir || strings.HasPrefix(path, pageDir+string(filepath.Separator)) || strings.HasPrefix(pageDir, path+string(filepath.Separator)))
		if entry.IsDir() {
			if path != dir && (path == dataDir || !inPages && (name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_"))) {
				return filepath.SkipDir
			}
			return nil
		}

		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if inPages && entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("page resource %q is a symbolic link", relative)
		}
		files[filepath.ToSlash(relative)] = path

		if strings.HasSuffix(name, ".go") {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, raw, parser.ParseComments)
			if err != nil {
				return nil
			} // 编译器在重建时给出语法错误原文。
			for _, group := range file.Comments {
				for _, comment := range group.List {
					patterns, ok := strings.CutPrefix(comment.Text, "//go:embed")
					if !ok || patterns == "" || (patterns[0] != ' ' && patterns[0] != '\t') {
						continue
					}

					for patterns != "" {
						patterns = strings.TrimSpace(patterns)
						if patterns == "" {
							break
						}
						var pattern string
						if patterns[0] == '"' || patterns[0] == '`' {
							end := 1
							for end < len(patterns) {
								if patterns[end] == patterns[0] && patterns[end-1] != '\\' {
									break
								}
								end++
							}
							if end == len(patterns) {
								break
							}
							pattern, err = strconv.Unquote(patterns[:end+1])
							if err != nil {
								return err
							}
							patterns = patterns[end+1:]
						} else {
							fields := strings.Fields(patterns)
							pattern = fields[0]
							patterns = patterns[len(pattern):]
						}

						pattern = strings.TrimPrefix(pattern, "all:")
						embeds = append(embeds, filepath.ToSlash(filepath.Join(filepath.Dir(relative), pattern)))
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 2. 只读取参与构建或嵌入的文件内容，用于比较源码快照。
	for name := range files {
		keep := strings.HasPrefix(name, skills) || pages != "" && strings.HasPrefix(name, pages) || strings.HasSuffix(name, ".go") || name == "go.mod" || name == "go.sum" || name == "plugin.yaml" || name == "plugin_config_schema.json" || name == "adapter_config_schema.json" || strings.HasPrefix(name, "i18n/")
		for _, pattern := range embeds {
			for path := name; path != "."; path = filepath.ToSlash(filepath.Dir(path)) {
				matched, err := filepath.Match(pattern, path)
				if err != nil {
					return nil, err
				}
				keep = keep || matched
			}
		}

		if !keep {
			delete(files, name)
			continue
		}

		raw, err := os.ReadFile(files[name])
		if err != nil {
			return nil, err
		}
		files[name] = string(raw)
	}
	return files, nil
}
