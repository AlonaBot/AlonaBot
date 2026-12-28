package manage

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// saveConfigOperation 同时保存原始错误和当时的公开副本，秘密回收后仍保持公开结果脱敏。
func (s *Service) saveConfigOperation(ctx context.Context, operation component.ConfigOperation) error {
	operation.PublicErrorMessage = ""
	if operation.ErrorMessage != "" {
		// 1. 收集秘密存储及当前、待应用配置中的值，覆盖仍可能出现在原始错误中的明文。
		secrets, err := s.opt.Store.Component.ListSecrets(ctx, operation.PluginID)
		if err != nil {
			return err
		}
		values := []string{}
		for _, secret := range secrets {
			if len(secret.Value) > 0 {
				values = append(values, string(secret.Value))
			}
		}

		current, err := s.opt.Store.Component.CurrentConfig(ctx, operation.PluginID)
		if err != nil {
			return err
		}
		for _, source := range []struct{ raw, paths string }{{current.ConfigJSON, current.SecretPaths}, {operation.ConfigJSON, operation.SecretPaths}} {
			var object any
			if err := json.Unmarshal([]byte(source.raw), &object); err != nil {
				return err
			}
			var paths []string
			if err := json.Unmarshal([]byte(source.paths), &paths); err != nil {
				return err
			}
			for _, path := range paths {
				collectConfigErrorSecrets(object, strings.Split(path, "."), &values)
			}
		}

		// 2. 优先替换较长的秘密，避免替换短值时留下长值的片段，再按诊断规则脱敏。
		slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
		text := operation.ErrorMessage
		for _, value := range values {
			text = strings.ReplaceAll(text, value, "[REDACTED]")
		}
		operation.PublicErrorMessage = diagnostics.RedactText(text)
		if operation.State == "failed" {
			reason := strings.Join(strings.Fields(operation.PublicErrorMessage), " ")
			slog.Warn(fmt.Sprintf("Configuration operation %s failed for %s: %s", operation.OperationID, operation.PluginID, reason), "plugin_id", operation.PluginID, "operation_id", operation.OperationID, "error", reason)
		}
	}

	return s.opt.Store.Component.SaveConfigOperation(ctx, operation)
}

// collectConfigErrorSecrets 将指定路径匹配的非空秘密字符串追加到脱敏候选，保留原配置。
func collectConfigErrorSecrets(value any, path []string, values *[]string) {
	if len(path) == 0 {
		if text, ok := value.(string); ok && text != "" {
			*values = append(*values, text)
		}
		return
	}
	key := strings.ReplaceAll(strings.ReplaceAll(path[0], "~1", "."), "~0", "~")
	switch value := value.(type) {
	case map[string]any:
		if key == "*" {
			for _, child := range value {
				collectConfigErrorSecrets(child, path[1:], values)
			}
		} else if child, ok := value[key]; ok {
			collectConfigErrorSecrets(child, path[1:], values)
		}
	case []any:
		if key == "*" {
			for _, child := range value {
				collectConfigErrorSecrets(child, path[1:], values)
			}
		} else if index, err := strconv.Atoi(key); err == nil && index >= 0 && index < len(value) {
			collectConfigErrorSecrets(value[index], path[1:], values)
		}
	}
}
