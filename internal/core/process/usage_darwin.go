//go:build darwin

package process

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// darwinPSPath 固定使用 macOS 系统二进制绝对路径，避免受 PATH 影响。
const (
	darwinPSPath    = "/bin/ps"
	darwinPSTimeout = 3 * time.Second
)

// hostMemoryBytesPlatform 从 Darwin sysctl 读取主机物理内存字节数。
func hostMemoryBytesPlatform() (uint64, error) {
	return unix.SysctlUint64("hw.memsize")
}

// sampleTreesPlatform 一次读取 Darwin 进程表并按进程组汇总组件，单独保留 Core 读数。
func sampleTreesPlatform(ctx context.Context, processes []*Process) (TreeUsage, map[*Process]TreeUsage, error) {
	// 1. 按进程组索引待采样的组件；为暂时无读数的组件保留空结果。
	result := make(map[*Process]TreeUsage, len(processes))
	byPGID := make(map[int]*Process, len(processes))
	for _, proc := range processes {
		if proc == nil || proc.tree == nil {
			continue
		}
		result[proc] = TreeUsage{}
		byPGID[proc.tree.pgid] = proc
	}

	// 2. 一次读取系统进程表，Core 与组件共用同一批采样。
	if err := ctx.Err(); err != nil {
		return TreeUsage{}, result, err
	}
	execCtx, cancel := context.WithTimeout(ctx, darwinPSTimeout)
	defer cancel()
	out, err := exec.CommandContext(execCtx, darwinPSPath, "-axo", "pid=,pgid=,rss=,time=").Output()
	if err != nil {
		return TreeUsage{}, result, err
	}

	// 3. 从匹配的进程行提取 CPU 和 RSS，分别归入 Core 与各组件进程组。
	selfPID := os.Getpid()
	var self TreeUsage
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		pgid, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}

		target := byPGID[pgid]
		if pid != selfPID && target == nil {
			continue
		}
		rssKiB, err := strconv.ParseUint(fields[2], 10, 64)
		if err != nil {
			continue
		}
		cpuDuration, ok := parsePSDuration(fields[3])
		if !ok {
			continue
		}

		rssBytes := rssKiB << 10
		if pid == selfPID {
			self = TreeUsage{CPUTime: cpuDuration, RSSBytes: rssBytes, ProcessCount: 1}
		}
		if target != nil {
			usage := result[target]
			usage.CPUTime += cpuDuration
			usage.RSSBytes += rssBytes
			usage.ProcessCount++
			result[target] = usage
		}
	}
	return self, result, nil
}

// parsePSDuration 解析 macOS/BSD `ps -o time=` 输出的累计 CPU 时长。
// 支持 [[DD-]HH:]MM:SS[.ff] 格式（如 0:01.23、12:34.56、1:02:03、2-03:04:05）。
func parsePSDuration(raw string) (time.Duration, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return 0, false
	}

	var days uint64
	if dayPart, rest, hasDay := strings.Cut(text, "-"); hasDay {
		parsedDays, err := strconv.ParseUint(dayPart, 10, 64)
		if err != nil {
			return 0, false
		}
		days = parsedDays
		text = rest
	}

	parts := strings.Split(text, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, false
	}
	var hours uint64
	minuteIndex := 0
	if len(parts) == 3 {
		parsedHours, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			return 0, false
		}
		hours = parsedHours
		minuteIndex = 1
	}

	minutes, err := strconv.ParseUint(parts[minuteIndex], 10, 64)
	if err != nil {
		return 0, false
	}
	seconds, err := strconv.ParseFloat(parts[minuteIndex+1], 64)
	if err != nil || seconds < 0 {
		return 0, false
	}

	totalSeconds := float64(days*86400+hours*3600+minutes*60) + seconds
	return time.Duration(totalSeconds * float64(time.Second)), true
}
