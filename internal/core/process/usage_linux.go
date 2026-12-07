//go:build linux

package process

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

// linuxAuxvClkTck 对应 ELF 辅助向量中的 AT_CLKTCK。
const linuxAuxvClkTck = 17

// 系统时钟频率在进程生命周期中不变，缓存实际值与读取错误。
var linuxClockTicks = sync.OnceValues(func() (uint64, error) {
	raw, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return 0, fmt.Errorf("read clock ticks: %w", err)
	}
	word := int(unsafe.Sizeof(uintptr(0)))
	for offset := 0; offset+word*2 <= len(raw); offset += word * 2 {
		var key, value uint64
		if word == 8 {
			key = binary.NativeEndian.Uint64(raw[offset : offset+8])
			value = binary.NativeEndian.Uint64(raw[offset+8 : offset+16])
		} else {
			key = uint64(binary.NativeEndian.Uint32(raw[offset : offset+4]))
			value = uint64(binary.NativeEndian.Uint32(raw[offset+4 : offset+8]))
		}
		if key == 0 {
			break
		}
		if key == linuxAuxvClkTck && value > 0 {
			return value, nil
		}
	}
	return 0, fmt.Errorf("AT_CLKTCK is missing from /proc/self/auxv")
})

// hostMemoryBytesPlatform 从 Linux meminfo 读取主机物理内存字节数。
func hostMemoryBytesPlatform() (uint64, error) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	return parseLinuxMemTotal(raw)
}

// sampleTreesPlatform 读取 Linux procfs，汇总 Core 与各进程组的读数并保留部分采样错误。
func sampleTreesPlatform(ctx context.Context, processes []*Process) (TreeUsage, map[*Process]TreeUsage, error) {
	// 1. 按进程组索引待采样组件，并枚举 /proc。
	result := make(map[*Process]TreeUsage, len(processes))
	byPGID := make(map[int]*Process, len(processes))
	for _, proc := range processes {
		if proc == nil || proc.tree == nil {
			continue
		}
		result[proc] = TreeUsage{}
		byPGID[proc.tree.pgid] = proc
	}

	if err := ctx.Err(); err != nil {
		return TreeUsage{}, result, err
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return TreeUsage{}, result, err
	}

	// 2. 读取各 PID 的 stat 判定进程组。采样中断时保留已有读数。
	selfPID := os.Getpid()
	hz, clockErr := linuxClockTicks()
	var errs []error
	if clockErr != nil {
		errs = append(errs, clockErr)
	}

	var self TreeUsage
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return self, result, errors.Join(append(errs, err)...)
		}
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}

		statRaw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			// 退出与其他读取错误分别处理；未知归属的系统进程留给下一次枚举。
			if (pid == selfPID || byPGID[pid] != nil) && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("read process %d stat: %w", pid, err))
			}
			continue
		}
		pgrp, ticks, ok := parseLinuxProcStat(statRaw)
		if !ok {
			continue
		}
		target := byPGID[pgrp]
		if pid != selfPID && target == nil {
			continue
		}

		// 只为 Core 和目标进程组读取 status 并汇总读数。
		statusRaw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "status"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			errs = append(errs, fmt.Errorf("read process %d status: %w", pid, err))
		}
		rss, _ := parseLinuxVmRSS(statusRaw)
		var cpuDuration time.Duration
		if clockErr == nil {
			// 先拆分整秒，避免长时间运行进程的累计 ticks 在乘纳秒时溢出。
			cpuDuration = time.Duration(ticks/hz)*time.Second + time.Duration(ticks%hz)*time.Second/time.Duration(hz)
		}

		if pid == selfPID {
			self = TreeUsage{CPUTime: cpuDuration, RSSBytes: rss, ProcessCount: 1}
		}
		if target != nil {
			usage := result[target]
			usage.CPUTime += cpuDuration
			usage.RSSBytes += rss
			usage.ProcessCount++
			result[target] = usage
		}
	}
	return self, result, errors.Join(errs...)
}

// parseLinuxProcStat 解析 Linux /proc/<pid>/stat 内容，定位最后一个 ')' 以兼容含空格或括号的进程名。
// 返回进程组 ID（pgrp）与 utime+stime 累计时钟滴答数。
func parseLinuxProcStat(raw []byte) (pgrp int, ticks uint64, ok bool) {
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 || end+2 >= len(raw) {
		return 0, 0, false
	}
	// ')' 后的字段索引从 0 开始依次为：0:state, 1:ppid, 2:pgrp, ..., 11:utime, 12:stime。
	fields := strings.Fields(string(raw[end+2:]))
	if len(fields) <= 12 {
		return 0, 0, false
	}
	parsedPgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return 0, 0, false
	}
	utime, err := strconv.ParseUint(fields[11], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	stime, err := strconv.ParseUint(fields[12], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return parsedPgrp, utime + stime, true
}

// parseLinuxVmRSS 从 /proc/<pid>/status 解析 VmRSS 并转换为字节。
func parseLinuxVmRSS(raw []byte) (uint64, bool) {
	for line := range strings.Lines(string(raw)) {
		value, found := strings.CutPrefix(line, "VmRSS:")
		if !found {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			return 0, false
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, false
		}
		return kb << 10, true
	}
	return 0, false
}

// parseLinuxMemTotal 从 /proc/meminfo 解析 MemTotal 并转换为字节。
func parseLinuxMemTotal(raw []byte) (uint64, error) {
	for line := range strings.Lines(string(raw)) {
		value, found := strings.CutPrefix(line, "MemTotal:")
		if !found {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			return 0, fmt.Errorf("missing MemTotal value")
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse MemTotal: %w", err)
		}
		return kb << 10, nil
	}
	return 0, fmt.Errorf("missing MemTotal field")
}
