package instances

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// RevealInstance 读取账号配置中的秘密原文；环境变量引用保持原样，写回时不会变成展开后的值。
func (s *Editor) RevealInstance(ctx context.Context, owner, adapterID, instanceID, path string) (string, error) {
	if s.Settings.CodeInstance(adapterID, instanceID) {
		return "", ErrCodeInstanceConfig
	}
	schema, err := s.Projection.InstanceSchema(ctx, owner)
	if err != nil {
		return "", err
	}
	original, err := s.originalInstance(adapterID, instanceID)
	if err != nil {
		return "", err
	}
	value, parts, err := apply.SecretAt(original, path)
	if err != nil {
		return "", err
	}
	text, ok := value.(string)
	if !ok || !apply.DeclaresSecret(schema, parts) {
		return "", problem.Invalid("path does not contain a secret")
	}
	return text, nil
}
