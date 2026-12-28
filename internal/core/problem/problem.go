// Package problem 提供跨业务共用的错误分类。
package problem

import (
	"context"
	"errors"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

// Unsupported 构造候选编排未装配时的安全错误。
func Unsupported() error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "candidate orchestration is not available"}
}

// ErrNeedsConfirm 列出需要管理员显式确认的受影响对象。
type ErrNeedsConfirm struct{ Affected []string }

// Error 列出本次操作需要确认的对象。
func (e *ErrNeedsConfirm) Error() string {
	return "confirmation required: " + strings.Join(e.Affected, ", ")
}

// ManagementSafeMessage 省略单条类型化错误的重复错误码，保留包装与聚合中的完整原因。
func ManagementSafeMessage(err error, detail *validate.Error) string {
	if message := err.Error(); message != detail.Error() {
		return message
	}
	return detail.Message
}

// Exists 构造目标已存在的管理错误。
func Exists(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: message}
}

// Failure 将底层管理错误映射为公开错误，已类型化的错误仍原样传递。
func Failure(err error) error {
	if err == nil {
		return nil
	}
	var confirm *ErrNeedsConfirm
	if errors.As(err, &confirm) {
		return err
	}
	var typed *validate.Error
	if errors.As(err, &typed) {
		return err
	}
	code, message := pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error()
	var coded interface{ Code() pb.ErrorCode }
	if errors.As(err, &coded) {
		code = coded.Code()
		// 组件调用错误的文本以错误码开头，validate.Error 会再写一次。
		message = strings.TrimPrefix(message, code.String()+": ")
	} else if errors.Is(err, database.ErrNotFound) {
		code = pb.ErrorCode_ERROR_CODE_NOT_FOUND
	} else if errors.Is(err, context.Canceled) || database.Interrupted(err) {
		code = pb.ErrorCode_ERROR_CODE_CANCELLED
	}
	return &classified{detail: &validate.Error{Code: code, Message: message}, cause: err}
}

// classified 在管理边界提供公开错误码，保留原始错误链供调用方判断部分成功。
type classified struct {
	detail *validate.Error
	cause  error
}

// Error 沿用管理协议的错误文本。
func (e *classified) Error() string { return e.detail.Error() }

// Unwrap 同时暴露分类和底层原因。
func (e *classified) Unwrap() []error { return []error{e.detail, e.cause} }

// Finish 将返回的错误指针更新为对外的管理错误，保留成功的 nil。
func Finish(err *error) { *err = Failure(*err) }

// Invalid 构造请求参数无效的管理错误。
func Invalid(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: message}
}

// Precondition 构造操作前置条件未满足的管理错误。
func Precondition(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: message}
}

// Denied 构造权限不足的管理错误。
func Denied(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, Message: message}
}
