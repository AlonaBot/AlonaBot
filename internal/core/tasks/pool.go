// Package tasks 执行可取消的后台操作并维护任务结果。
package tasks

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// 后台任务的状态。
const (
	taskRunning   = "running"
	taskSucceeded = "succeeded"
	taskFailed    = "failed"
)

// Pool 管理本次进程中可查询、可取消的后台操作，停机由宿主统一排空。
type Pool struct {
	Begin    func() (func(), error)
	Stopping <-chan struct{}
	Running  *sync.WaitGroup
	tasks    sync.Map
}

// task 的身份固定，日志、终态和结果一起受保护。
type task struct {
	id, action string
	createdAt  time.Time
	cancel     context.CancelFunc
	progress   concurrent.Locked[progress]
}

type progress struct {
	log        bytes.Buffer
	result     any
	err        error
	finishedAt time.Time
}

// Write 追加构建工具并发写入的日志。
func (t *task) Write(p []byte) (n int, err error) {
	t.progress.Update(func(v *progress) { n, err = v.log.Write(p) })
	return n, err
}

// Result 同时保留已完成的结果和错误，列表查询省略日志。
type Result struct {
	ID, Action, Status string
	CreatedAt          time.Time
	FinishedAt         *time.Time
	Log                *string
	Value              any
	Err                error
}

func (t *task) read(withLog bool) Result {
	return concurrent.Read(&t.progress, func(p *progress) Result {
		v := Result{ID: t.id, Action: t.action, CreatedAt: t.createdAt, Status: taskRunning, Value: p.result, Err: p.err}
		if !p.finishedAt.IsZero() {
			finished := p.finishedAt
			v.FinishedAt = &finished
			v.Status = taskSucceeded
			if p.err != nil {
				v.Status = taskFailed
			}
		}
		if withLog {
			log := p.log.String()
			v.Log = &log
		}
		return v
	})
}

// List 返回按创建时间排列的任务，不复制构建日志。
func (s *Pool) List() []Result {
	list := make([]Result, 0)
	s.tasks.Range(func(_, value any) bool { list = append(list, value.(*task).read(false)); return true })
	slices.SortFunc(list, func(a, b Result) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return list
}

// Detail 返回指定任务及截至读取时的日志。
func (s *Pool) Detail(id string) (Result, bool) {
	v, ok := s.tasks.Load(id)
	if !ok {
		return Result{}, false
	}
	return v.(*task).read(true), true
}

// CancelOrRemove 请求取消在途任务，已完成的记录从查询列表移除。
func (s *Pool) CancelOrRemove(id string) bool {
	v, ok := s.tasks.Load(id)
	if !ok {
		return false
	}
	t := v.(*task)
	t.cancel()
	if t.read(false).Status != taskRunning {
		s.tasks.Delete(id)
	}
	return true
}

// Start 取得生命周期许可后登记任务，停机或用户取消时通知执行函数。
func (s *Pool) Start(action string, run func(ctx context.Context, log io.Writer) (any, error)) (string, error) {
	// 1. 取得生命周期工作许可并登记任务 ID，使详情和取消入口能找到任务。
	doneWork, err := s.Begin()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &task{id: rand.Text(), action: action, cancel: cancel, createdAt: time.Now()}
	s.tasks.Store(t.id, t)

	// 2. 在停机可等待的后台任务中调用 run，并用任务上下文接收取消或停机信号。
	s.Running.Go(func() {
		defer doneWork()
		defer cancel()
		if s.Stopping != nil {
			go func() { // 停机信号与任务结束谁先到都会让这个 goroutine 退出。
				select {
				case <-s.Stopping:
					cancel()
				case <-ctx.Done():
				}
			}()
		}

		result, err := run(ctx, t)

		// 3. 在任务锁内发布结束时间与结果，失败时保留执行错误。
		t.progress.Update(func(p *progress) { p.finishedAt = time.Now(); p.result = result; p.err = err })
		if err != nil {
			slog.Warn(fmt.Sprintf("Management task %s failed during %s: %v", t.id, action, err), "task_id", t.id, "action", action, "error", err)
		}
	})
	return t.id, nil
}
