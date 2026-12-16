// Package errs defines API error codes shared by all user-service layers.
package errs

import "fmt"

const (
	Param        = 10001
	Unauthorized = 20001
	TokenExpired = 20002
	Forbidden    = 30001
	NotFound     = 40001
	Internal     = 90001
	Unavailable  = 90002
)

// E is an error with a stable public HTTP status and API code. Messages are
// safe to return to callers; underlying database/network errors must not be
// rendered through Msg.
type E struct {
	Code int
	HTTP int
	Msg  string
}

func (e *E) Error() string { return e.Msg }

func New(code, httpStatus int, msg string) *E { return &E{Code: code, HTTP: httpStatus, Msg: msg} }

func Paramf(format string, args ...any) *E { return New(Param, 400, fmt.Sprintf(format, args...)) }

func Unauthorizedf(code int, msg string) *E { return New(code, 401, msg) }

func Forbiddenf(format string, args ...any) *E {
	return New(Forbidden, 403, fmt.Sprintf(format, args...))
}

func NotFoundf(format string, args ...any) *E {
	return New(NotFound, 404, fmt.Sprintf(format, args...))
}

func Internalf(msg string) *E { return New(Internal, 500, msg) }
