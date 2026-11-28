// Package apperr 定义统一的业务错误类型，供 API 层映射为 HTTP 状态码与业务错误码。
package apperr

import (
	"errors"
	"fmt"
	"net/http"
)

// Error 业务错误。
type Error struct {
	// Status HTTP 状态码。
	Status int
	// Code 业务错误码，前端据此判断处理逻辑。
	Code int
	// Message 面向用户的中文提示。
	Message string
	// Err 底层错误，仅用于日志。
	Err error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Err)
	}
	return e.Message
}

// Unwrap 支持 errors.Is / errors.As。
func (e *Error) Unwrap() error { return e.Err }

// New 创建业务错误。
func New(status, code int, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Wrap 包装底层错误。
func Wrap(status, code int, message string, err error) *Error {
	return &Error{Status: status, Code: code, Message: message, Err: err}
}

// 常用快捷构造。
func BadRequest(msg string) *Error   { return New(http.StatusBadRequest, 40000, msg) }
func Unauthorized(msg string) *Error { return New(http.StatusUnauthorized, 40100, msg) }
func Forbidden(msg string) *Error    { return New(http.StatusForbidden, 40300, msg) }
func NotFound(msg string) *Error     { return New(http.StatusNotFound, 40400, msg) }
func Conflict(msg string) *Error     { return New(http.StatusConflict, 40900, msg) }
func TooMany(msg string) *Error      { return New(http.StatusTooManyRequests, 42900, msg) }
func Internal(msg string, err error) *Error {
	return Wrap(http.StatusInternalServerError, 50000, msg, err)
}

// From 将任意错误转换为业务错误，未知错误按 500 处理。
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var ae *Error
	if errors.As(err, &ae) {
		return ae
	}
	return Internal("服务器内部错误", err)
}
