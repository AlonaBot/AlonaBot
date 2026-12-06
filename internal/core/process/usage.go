package process

import (
	"context"
	"time"
)

// TreeUsage 记录单次采样时一个进程或整棵进程树的资源占用快照。
type TreeUsage struct {
	CPUTime      time.Duration // 累计用户态与内核态 CPU 时长；只用于相邻采样窗口做差值。
	RSSBytes     uint64        // 常驻内存字节数（Unix RSS / Windows WorkingSetSize）。
	ProcessCount int           // 归属该树的活跃进程数。
}

// SampleTrees 一次性采集 Core 自身与指定插件进程树的资源快照，并沿用调用方的取消上下文。
// 已正常退出的进程树在返回的 map 中保留零值条目；发生部分读取失败时，将已采集的有效读数与原始错误一起返回。
func SampleTrees(ctx context.Context, processes []*Process) (TreeUsage, map[*Process]TreeUsage, error) {
	return sampleTreesPlatform(ctx, processes)
}

// HostMemoryBytes 返回宿主机物理内存总字节数；读取失败时保留原始错误。
func HostMemoryBytes() (uint64, error) {
	return hostMemoryBytesPlatform()
}
