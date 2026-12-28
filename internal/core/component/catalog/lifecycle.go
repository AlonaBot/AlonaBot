package catalog

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Installed 读取安装记录，组件已卸载时返回前置条件错误。
func (s *Reader) Installed(ctx context.Context, id string) (component.Install, error) {
	in, err := s.Records.GetInstall(ctx, id)
	if err == nil && in.Uninstalled {
		err = problem.Precondition("component is uninstalled: " + id)
	}
	return in, err
}
