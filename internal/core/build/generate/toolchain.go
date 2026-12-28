package generate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/process"
)

const (
	buildOOMScore   = "1000" // Linux oom_score_adj 的最高值，编译子进程继承此值。
	buildTerminated = "build process was terminated; it may have run out of memory"
	buildStalled    = "NOTE: No build output for a while. Large packages can take minutes to compile; if this happens while downloading dependencies, set GOPROXY to a reachable mirror (e.g. https://goproxy.cn,direct) or configure a network proxy in System Settings."
)

// Output 收集标准输出。受管命令优先承受 Linux OOM，并在 stdout 和 stderr 同时沉默时提示。
func (t Toolchain) Output(ctx context.Context, cmd *exec.Cmd, stderr *bytes.Buffer) ([]byte, error) {
	if len(t.Env) == 0 {
		return cmd.Output()
	}

	// 1. 为受管构建捕获 stdout，有停滞监控时让两个输出流共同更新活跃时间。
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	var watch *buildOutput
	if t.Stderr != nil && t.StallInterval > 0 {
		watch = &buildOutput{last: time.Now(), log: t.Stderr}
		cmd.Stdout = watch.track(cmd.Stdout)
		cmd.Stderr = watch.track(cmd.Stderr)
	}

	// 2. 启动受管进程。Linux 上尝试调整 OOM 分数，启用停滞监控时随进程启动和结束。
	stop := func() {}
	err := process.RunCommand(ctx, cmd, func() {
		if runtime.GOOS == "linux" {
			name := fmt.Sprintf("/proc/%d/oom_score_adj", cmd.Process.Pid)
			if err := os.WriteFile(name, []byte(buildOOMScore), 0); err != nil {
				slog.Debug("could not adjust source build OOM score", "pid", cmd.Process.Pid, "error", err)
			}
		} else {
			slog.Debug("source build OOM score adjustment is Linux only", "os", runtime.GOOS)
		}
		if watch != nil {
			stop = watch.warnEvery(t.StallInterval)
		}
	})
	stop()

	// 3. 返回已捕获的输出，按取消与进程状态补充失败诊断。
	if err == nil {
		return stdout.Bytes(), nil
	}
	if ctx.Err() != nil {
		return stdout.Bytes(), errors.Join(ctx.Err(), err)
	}
	if cmd.ProcessState == nil { // 启动失败时没有可供 OOM 诊断的退出状态。
		return stdout.Bytes(), err
	}

	if status, ok := cmd.ProcessState.Sys().(interface{ Signaled() bool }); ok && status.Signaled() || compilerKilled(stderr.String()) {
		if t.Stderr != nil {
			if _, writeErr := fmt.Fprintln(t.Stderr, "WARNING: Build process was terminated; it may have run out of memory. Use alonabot pack on another machine and upload the archive, or install from a Release."); writeErr != nil {
				err = errors.Join(err, writeErr)
			}
		}
		err = fmt.Errorf("%s: %w", buildTerminated, err)
	}
	return stdout.Bytes(), err
}

// compilerKilled 处理编译器先被杀、go 自身仍以普通错误码退出的场景。
func compilerKilled(stderr string) bool {
	for line := range strings.Lines(stderr) {
		if strings.HasSuffix(strings.TrimSpace(line), ": signal: killed") {
			return true
		}
	}
	return false
}

type buildOutput struct {
	mu   sync.Mutex // 串行更新活动时间，并防止提示插进 stderr 的单次写入。
	last time.Time
	log  io.Writer
}

type buildOutputWriter struct {
	watch *buildOutput
	dest  io.Writer
}

// track 包装构建输出，使每次写入与停滞提示共用活动时间和互斥锁。
func (b *buildOutput) track(dest io.Writer) io.Writer { return buildOutputWriter{b, dest} }

// Write 串行写入构建输出并刷新活动时间，避免停滞提示插入同一次写入。
func (w buildOutputWriter) Write(p []byte) (int, error) {
	w.watch.mu.Lock()
	defer w.watch.mu.Unlock()
	w.watch.last = time.Now()
	return w.dest.Write(p)
}

// warnEvery 按构建环境的间隔报告仍在运行的命令，结束时停止提醒。
func (b *buildOutput) warnEvery(interval time.Duration) func() {
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		timer := time.NewTimer(interval)
		defer timer.Stop()
		for {
			select {
			case <-done:
				return
			case <-timer.C:
				b.mu.Lock()
				next := interval - time.Since(b.last)
				if next <= 0 {
					if _, err := fmt.Fprintln(b.log, buildStalled); err != nil {
						slog.Warn("Failed to write the build progress reminder", "error", err)
					}
					b.last, next = time.Now(), interval
				}
				b.mu.Unlock()
				timer.Reset(next)
			}
		}
	}()
	// Wait 收完输出后，等提示停止写日志再交还给调用方。
	return func() { close(done); <-stopped }
}
