// Package logscope 将日志关联到当前调用及其派生协程。
package logscope

import (
	"bytes"
	"context"
	"runtime"
	"runtime/pprof"
	"strconv"
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"
)

// profLabel 读取运行时随子协程继承的标签指针，仅用于比较身份。
//
//go:linkname profLabel runtime/pprof.runtime_getProfLabel
func profLabel() unsafe.Pointer

// restoreLabel 恢复进入前的原始标签指针，嵌套调用依赖同一指针查找外层登记。
//
//go:linkname restoreLabel runtime/pprof.runtime_setProfLabel
func restoreLabel(unsafe.Pointer)

var (
	labels   sync.Map
	scopes   sync.Map
	occupied atomic.Int64
)

// Enter 登记当前调用，退出时解除所有派生协程的调用关联。
func Enter(ctx context.Context) (context.Context, func()) { return EnterComponent(ctx, ctx, nil) }

// EnterComponent 返回携带登记标签的上下文，pprof.Do 返回时据此恢复标签。
// 回调退出后的派生协程沿用组件出口，最后一个持有标签的协程和上下文释放后回收登记。
func EnterComponent(ctx, owner, component context.Context) (context.Context, func()) {
	// 1. 为本次调用分配独立标签，协程编号用于用户临时替换标签时的查找。
	outer := profLabel()
	labeled := pprof.WithLabels(ctx, pprof.Labels())
	pprof.SetGoroutineLabels(labeled)
	ptr := (*byte)(profLabel())
	key := weak.Make(ptr)
	labels.Store(key, owner)
	id := goroutineID()
	var previous any
	if id != 0 {
		previous, _ = scopes.Swap(id, owner)
		if previous == nil {
			occupied.Add(1)
		}
	}

	// 2. 退出时只保留独立的组件出口，避免长期持有调用及父上下文。
	return labeled, func() {
		if component == nil {
			labels.Delete(key)
		} else {
			labels.Store(key, component)
			runtime.AddCleanup(ptr, func(k weak.Pointer[byte]) { labels.Delete(k) }, key)
		}
		restoreLabel(outer)
		if previous != nil {
			scopes.Store(id, previous)
		} else if id != 0 {
			scopes.Delete(id)
			occupied.Add(-1)
		}
	}
}

// Current 优先查找继承的标签，标签被替换时按当前协程编号查找。
func Current() context.Context {
	if ptr := profLabel(); ptr != nil {
		if ctx, ok := labels.Load(weak.Make((*byte)(ptr))); ok {
			return ctx.(context.Context)
		}
	}
	if occupied.Load() == 0 {
		return nil
	}
	ctx, _ := scopes.Load(goroutineID())
	active, _ := ctx.(context.Context)
	return active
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
