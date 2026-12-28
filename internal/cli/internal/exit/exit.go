// Package exit 区分运行错误和用法错误。
package exit

import (
	"errors"
)

const (
	// Failure 和 UsageCode 分别标记运行失败和用法错误。
	Failure   = 1 // 运行失败。
	UsageCode = 2 // 参数或设置错误。
)

// Error 为错误绑定进程退出码，替代跨命令透传退出码指针。
type Error struct {
	Code int
	err  error
}

// Error 返回底层错误文本。
func (e *Error) Error() string { return e.err.Error() }

// Unwrap 暴露底层错误供 errors.Is 和 errors.As 检查。
func (e *Error) Unwrap() error { return e.err }

// Fail 将运行期错误标记为 Failure；err 为 nil 时返回 nil。
func Fail(err error) error {
	if err == nil {
		return nil
	}
	var existing *Error
	if errors.As(err, &existing) {
		return err
	}
	return &Error{Code: Failure, err: err}
}

// Usage 将参数或用法错误标记为 UsageCode；err 为 nil 时返回 nil。
func Usage(err error) error {
	if err == nil {
		return nil
	}
	return &Error{Code: UsageCode, err: err}
}
