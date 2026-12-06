//go:build !linux && !darwin && !windows

package process

import (
	"context"
	"fmt"
)

// hostMemoryBytesPlatform 返回当前平台缺少主机内存采样支持的错误。
func hostMemoryBytesPlatform() (uint64, error) {
	return 0, fmt.Errorf("host memory sampling is unsupported on this platform")
}

// sampleTreesPlatform 在不支持进程采样的平台上返回进程句柄的有限状态与原因。
func sampleTreesPlatform(ctx context.Context, processes []*Process) (TreeUsage, map[*Process]TreeUsage, error) {
	result := make(map[*Process]TreeUsage, len(processes))
	if err := ctx.Err(); err != nil {
		return TreeUsage{}, result, err
	}
	for _, proc := range processes {
		if proc != nil {
			result[proc] = TreeUsage{}
		}
	}
	return TreeUsage{}, result, nil
}
