package component

import (
	"context"
	"errors"
)

// ForgetInstances 在设置提交后清除指定与运行期选择；重复清理同一批实例仍然安全。
func (s *Lifecycle) ForgetInstances(ctx context.Context, owner string, instances []string) error {
	ctx = context.WithoutCancel(ctx) // 请求结束后仍须完成跨文件与状态库的必要清理。
	err := s.Store.DeleteInstanceState(ctx, instances)
	for _, instance := range instances {
		err = errors.Join(err, s.InstanceControl.ForgetInstance(ctx, owner, instance))
	}
	return err
}
