package usage

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// ErrUserIdentity 表示父调用缺少可用于隔离用量的身份。
var ErrUserIdentity = errors.New("parent invocation has no user")

// UserUsage 只汇总指定实例与用户的请求及实际模型分布，拒绝空身份；时间范围由调用方校验。
func (s *Service) UserUsage(ctx context.Context, instance, user string, request execution.UsageRequest) (execution.UsageResponse, error) {
	if instance == "" || user == "" {
		return execution.UsageResponse{}, ErrUserIdentity
	}

	var total usageSum
	models := usageGroups{}
	filter := state.UsageFilter{FromMS: request.FromMS, ToMS: request.ToMS, InstanceID: instance, UserID: user}
	if err := s.Store.ScanUsage(ctx, filter, func(row *state.ModelUsage) {
		total.add(row)
		models.add(dimensionKey(DimensionModel, row), row)
	}); err != nil {
		return execution.UsageResponse{}, err
	}

	out := execution.UsageResponse{Requests: total.Requests, Tokens: total.Tokens, Models: make([]execution.ModelTotals, 0, len(models))}
	for _, group := range models.ranked() {
		out.Models = append(out.Models, execution.ModelTotals{
			Provider: group.Provider, Model: group.Model, Requests: group.Requests, Tokens: group.Tokens,
		})
	}
	return out, nil
}
