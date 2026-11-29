package process

import (
	"context"
	"errors"
	"os/exec"
)

// RunCommand 执行已配置输出与环境的命令，取消时终止整棵进程树，返回前确认清空并释放句柄。
// onStart 在进程树接管后、等待退出前执行；调用者可在此登记监控或设置 OOM 优先级。
func RunCommand(ctx context.Context, cmd *exec.Cmd, onStart func()) (err error) {
	// 1. 沿用同一进程组或 Job 所有者；取消由整树接管，避免仅结束领头 PID。
	cmd.Cancel = nil
	prepareTree(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	tree, err := attachTree(cmd)
	if err != nil {
		return errors.Join(err, cmd.Process.Kill(), cmd.Wait())
	}
	owned := &Process{cmd: cmd, tree: tree, exited: make(chan struct{})}
	defer func() { err = errors.Join(err, tree.release()) }()

	// 2. 取消只发送终止信号；领头进程仍由下方的 Wait 回收，避免争抢退出状态。
	cancelled := make(chan error, 1)
	stopCancel := context.AfterFunc(ctx, func() { cancelled <- tree.kill() })
	onStart()
	err = cmd.Wait()
	close(owned.exited)
	if !stopCancel() {
		err = errors.Join(err, <-cancelled)
	}

	// 3. 命令已退出时也回收剩余后代，全部确认退出后才将构建目录交还调用方。
	return errors.Join(err, owned.KillTree())
}
