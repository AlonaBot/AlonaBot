// Package github 提供GitHub 发布查询、下载和限额协调。
package github

import (
	"context"
)

// CoreBackgroundContext 创建独立于 HTTP 请求的后台上下文，Core 停机时取消。
func (s *Client) CoreBackgroundContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if s.Stopping != nil {
		go func() { // 停机取消后台请求，正常结束则由 ctx.Done 归还这个观察者。
			select {
			case <-s.Stopping:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}
