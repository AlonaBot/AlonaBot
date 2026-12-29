// Package admin 提供日志历史查询、级别同步及日志设置管理的领域服务。
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Notifications 向运行中的组件推送最新的生效日志级别。
type Notifications interface {
	NotifyLogLevel(ctx context.Context, id string, level pb.LogLevel) error
}

// Levels 表示当前全局生效级别和按来源配置的覆盖表。
type Levels struct {
	Global  string            `json:"global"`
	Sources map[string]string `json:"sources"`
}

// LevelUpdate 表示管理端提交的全局和按来源日志级别变更。
type LevelUpdate struct {
	Global  *string           `json:"global"`
	Sources map[string]string `json:"sources"`
}

// Service 协调日志历史读取、级别生效通知以及消息与执行采集设置。
type Service struct {
	Development   map[string]*manifest.Manifest
	Levels        *logging.Levels
	Notifications Notifications
	PackageDir    string
	Settings      *settings.File
	Store         *component.Store
	mu            sync.Mutex
}

// ParseLevel 解析管理接口使用的日志级别名称，仅来源级别允许 off 与 inherit。
func ParseLevel(value string, source bool) (slog.Level, error) {
	switch value {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	case "critical":
		return logging.LevelCritical, nil
	case "off":
		if source {
			return logging.LevelOff, nil
		}
	case "inherit":
		if source {
			return 0, nil
		}
	}
	return 0, problem.Invalid("invalid log level: " + value)
}

// History 按本地日期范围查询日志文件，跨日查询时按时间稳定排序。
func (s *Service) History(from, to time.Time, source string, level slog.Level, traceID string, sortByTime bool) ([]logging.Record, error) {
	records, err := logging.Query(filepath.Join(filepath.Dir(s.PackageDir), "logs"), from, to, source, level, traceID)
	if sortByTime {
		slices.SortStableFunc(records, func(a, b logging.Record) int { return a.Time.Compare(b.Time) })
	}
	return records, err
}

// MessageContent 返回当前是否记录消息内容摘要。
func (s *Service) MessageContent() bool {
	return s.Settings.Settings().LogMessageContent
}

// SetMessageContent 更新消息内容摘要开关，并返回当前生效值。
func (s *Service) SetMessageContent(enabled bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.Settings.Update(func(doc *settings.Document) error {
		return doc.Set([]string{"log", "message_content"}, enabled)
	})
	return s.Settings.Settings().LogMessageContent, err
}

// ExecutionSettings 返回同一配置快照中的执行采集开关和保留天数。
func (s *Service) ExecutionSettings() map[string]any {
	current := s.Settings.Settings()
	return map[string]any{
		"capture_context":        current.Capture.Context,
		"capture_response":       current.Capture.Response,
		"capture_tools":          current.Capture.Tools,
		"execution_max_age_days": current.Retention.Execution,
		"body_max_age_days":      current.Retention.Body,
		"preview_max_age_days":   current.Retention.Preview,
	}
}

// UpdateExecutionSettings 校验并保存提交的执行采集与保留期字段，返回更新后的完整快照。
func (s *Service) UpdateExecutionSettings(patch map[string]json.RawMessage) (map[string]any, error) {
	// 1. 以返回字段为白名单，拒绝空值和非正整数天数。
	if len(patch) == 0 {
		return nil, problem.Invalid("at least one execution setting is required")
	}
	fields := s.ExecutionSettings()
	for key, raw := range patch {
		switch fields[key].(type) {
		case bool:
			var value *bool
			if json.Unmarshal(raw, &value) != nil || value == nil {
				return nil, problem.Invalid(key + " must be a boolean")
			}
		case int:
			var days int
			if json.Unmarshal(raw, &days) != nil || days <= 0 {
				return nil, problem.Invalid(key + " must be a positive integer")
			}
		default:
			return nil, problem.Invalid("unknown execution setting: " + key)
		}
	}

	// 2. 一次写入全部变更，返回提交后的完整设置。
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.Settings.Update(func(doc *settings.Document) error {
		for key, value := range patch {
			if err := doc.Set([]string{"log", key}, value); err != nil {
				return err
			}
		}
		return nil
	})
	return s.ExecutionSettings(), err
}

// LogLevels 读取当前全局有效日志级别及配置文件中的来源覆盖。
func (s *Service) LogLevels() Levels {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logLevelsLocked()
}

// UpdateLogLevels 校验并保存级别设置，随后同步内存阈值并通知受影响的组件。
func (s *Service) UpdateLogLevels(ctx context.Context, request LevelUpdate) (Levels, error) {
	// 1. 校验请求中的全局级别及来源覆盖，拒绝不合法的组件 ID 或级别。
	if request.Global != nil {
		if _, err := ParseLevel(*request.Global, false); err != nil {
			return Levels{}, err
		}
	}
	for id, value := range request.Sources {
		if _, err := validate.PluginID(id); err != nil {
			return Levels{}, problem.Invalid(err.Error())
		}
		if _, err := ParseLevel(value, true); err != nil {
			return Levels{}, err
		}
	}

	// 2. 在同一日志锁内提交设置、更新内存阈值并发送通知，防止后到的请求被旧通知覆盖。
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.Settings.Settings()
	saveErr := s.Settings.Update(func(doc *settings.Document) error {
		if request.Global != nil {
			if err := doc.Set([]string{"log", "level"}, *request.Global); err != nil {
				return err
			}
		}
		for id, value := range request.Sources {
			if err := doc.Set([]string{"log", "sources", id}, value); err != nil {
				return err
			}
		}
		return nil
	})
	return s.applyLogLevelsLocked(ctx, request, before, saveErr)
}

// logLevelsLocked 在 s.mu 下读取有效全局值和文件中的来源覆盖。
func (s *Service) logLevelsLocked() Levels {
	sources := s.Settings.Settings().LogSources
	if sources == nil {
		sources = map[string]string{}
	}
	global := s.Levels.Source("")
	text := strings.ToLower(global.String())
	if global == logging.LevelCritical {
		text = "critical"
	}
	return Levels{Global: text, Sources: sources}
}

// applyLogLevelsLocked 根据设置的实际提交结果更新运行日志级别和来源覆盖，保留保存或同步错误。
func (s *Service) applyLogLevelsLocked(ctx context.Context, request LevelUpdate, before settings.Settings, saveErr error) (Levels, error) {
	// 1. 判断本次保存是否发布了设置。
	current := s.Settings.Settings()

	// File.Update 的目录同步错误明确标示提交后失败；同值写回也可能提交并替换本次启动覆盖。
	committed := settings.Saved(saveErr)
	if !committed && reflect.DeepEqual(before.LogSources, current.LogSources) && before.LogLevel == current.LogLevel {
		return s.logLevelsLocked(), saveErr
	}

	// 2. 同步运行阈值。同一快照中的全部来源一起生效，保留未显式设置的开发来源 debug。
	levels := s.Levels
	globalChanged := request.Global != nil || before.LogLevel != current.LogLevel
	if globalChanged {
		levels.SetGlobal(current.LogLevel)
	}

	for id := range before.LogSources {
		if _, exists := current.LogSources[id]; !exists {
			levels.InheritSource(id)
		}
	}
	for id, value := range current.LogSources {
		if value == "inherit" {
			levels.InheritSource(id)
			continue
		}
		level, _ := ParseLevel(value, true)
		levels.SetSource(id, level)
	}
	for id := range s.Development {
		if _, exists := current.LogSources[id]; !exists {
			levels.SetSource(id, slog.LevelDebug)
		}
	}

	// 3. 汇总并按 ID 排序可能受影响的来源，通知实际受影响的组件并保留各项错误。
	installs, err := s.Store.Installs(ctx)
	resultErr := errors.Join(saveErr, err)
	if err != nil {
		return s.logLevelsLocked(), resultErr
	}
	ids := map[string]bool{}
	for _, install := range installs {
		if !install.Uninstalled {
			ids[install.PluginID] = true
		}
	}
	for id := range request.Sources {
		ids[id] = true
	}
	for id := range s.Development {
		ids[id] = true
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	slices.Sort(ordered)

	for _, id := range ordered {
		// 单独来源修改只通知该来源；全局更新只额外通知实际继承来源。
		// 前后快照中配置发生变化的来源也须通知。
		_, explicitlyChanged := request.Sources[id]
		configured, explicit := current.LogSources[id]
		_, development := s.Development[id]
		inherited := configured == "inherit" || (!explicit && !development)
		if !explicitlyChanged && (!globalChanged || !inherited) && before.LogSources[id] == configured {
			continue
		}

		if err := s.Notifications.NotifyLogLevel(ctx, id, logging.ProtoLevel(levels.Source(id))); err != nil {
			slog.Error(fmt.Sprintf("Failed to notify component %s of its new log level: %v", id, err), "plugin_id", id, "error", err)
			resultErr = errors.Join(resultErr, fmt.Errorf("notify log level for %s: %w", id, err))
		}
	}
	return s.logLevelsLocked(), resultErr
}
