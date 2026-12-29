package process

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
)

// RunCommand 执行已配置环境的命令，取消或根退出时回收后代，再排空输出并释放句柄。
// 命令、进程树及输出复制的错误一起返回，stdout 与 stderr 保留原写入目标。
// onStart 在进程树接管后、等待退出前执行；调用者可在此登记监控或设置 OOM 优先级。
func RunCommand(ctx context.Context, cmd *exec.Cmd, onStart func()) (err error) {
	// 1. 用显式文件管道分离根进程等待与输出排空，避免后代持有写端阻挡整树回收。
	stdout, stderr := cmd.Stdout, cmd.Stderr
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	errRead, errWrite, err := os.Pipe()
	if err != nil {
		return errors.Join(err, outRead.Close(), outWrite.Close())
	}
	cmd.Stdout, cmd.Stderr = outWrite, errWrite
	cmd.Cancel = nil
	prepareTree(cmd)
	if err := cmd.Start(); err != nil {
		return errors.Join(err, outRead.Close(), outWrite.Close(), errRead.Close(), errWrite.Close())
	}
	pipeErr := errors.Join(outWrite.Close(), errWrite.Close()) // 子进程已继承写端，Core 仅保留读端。
	tree, err := attachTree(cmd)
	if err != nil {
		return errors.Join(err, pipeErr, cmd.Process.Kill(), cmd.Wait(), outRead.Close(), errRead.Close())
	}
	owned := &Process{cmd: cmd, tree: tree, exited: make(chan struct{})}
	defer func() { err = errors.Join(err, tree.release()) }()

	// 2. 每个复制协程拥有一个读端；结果通道有容量，写入失败也能先关闭对应管道。
	outputs := make(chan error, 2)
	for _, output := range []struct {
		destination io.Writer
		source      *os.File
	}{{stdout, outRead}, {stderr, errRead}} {
		go func(destination io.Writer, source *os.File) {
			if destination == nil {
				destination = io.Discard // 沿用 exec.Cmd 的 nil 输出语义。
			}
			_, err := io.Copy(destination, source)
			outputs <- errors.Join(err, source.Close())
		}(output.destination, output.source)
	}

	// 3. 取消只发送终止信号；根进程由 Wait 回收，不等待仍由后代持有的管道。
	cancelled := make(chan error, 1)
	stopCancel := context.AfterFunc(ctx, func() { cancelled <- tree.kill() })
	onStart()
	err = errors.Join(cmd.Wait(), pipeErr)
	close(owned.exited)
	if !stopCancel() {
		err = errors.Join(err, <-cancelled)
	}

	// 4. 先回收后代，再收完输出；终止失败时关闭读端，让复制错误也能返回给调用方。
	treeErr := owned.KillTree()
	if treeErr != nil {
		err = errors.Join(err, treeErr, outRead.Close(), errRead.Close())
	}
	return errors.Join(err, <-outputs, <-outputs)
}
