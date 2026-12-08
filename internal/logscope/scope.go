// Package logscope 登记当前 goroutine 正在执行的日志上下文。
package logscope

import (
	"bytes"
	"context"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
)

type boundCallKey struct{}

// WithBoundCall 标记日志属性已包含调用身份，保留调用方上下文的值、期限和取消信号。
func WithBoundCall(ctx context.Context) context.Context {
	return context.WithValue(ctx, boundCallKey{}, true)
}

// HasBoundCall 报告日志是否已绑定调用。标记随派生上下文传递。
func HasBoundCall(ctx context.Context) bool {
	return ctx != nil && ctx.Value(boundCallKey{}) != nil
}

// scopes 按 goroutine 编号保存最内层登记；occupied 为没有登记时跳过栈读取。
var (
	scopes   sync.Map
	occupied atomic.Int64
)

// Enter 登记当前 goroutine 的上下文。调用方必须在同一 goroutine 中按进入的相反顺序释放。
func Enter(ctx context.Context) func() {
	id := goroutineID()
	if id == 0 {
		return func() {}
	}

	previous, nested := scopes.Swap(id, ctx)
	if !nested {
		occupied.Add(1)
	}
	return func() {
		if nested {
			scopes.Store(id, previous)
			return
		}
		scopes.Delete(id)
		occupied.Add(-1)
	}
}

// Current 返回当前 goroutine 最内层的登记或 nil。调用方可以用已取消的上下文识别组件。
func Current() context.Context {
	if occupied.Load() == 0 {
		return nil
	}
	ctx, _ := scopes.Load(goroutineID())
	if ctx == nil {
		return nil
	}
	return ctx.(context.Context)
}

// goroutineID 只读取栈头的编号。格式无法识别时返回零，日志沿用原出口。
func goroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	header, ok := bytes.CutPrefix(buf[:n], []byte("goroutine "))
	if !ok {
		return 0
	}
	number, _, ok := bytes.Cut(header, []byte(" ["))
	if !ok {
		return 0
	}
	id, err := strconv.ParseUint(string(number), 10, 64)
	if err != nil {
		return 0
	}
	return id
}
