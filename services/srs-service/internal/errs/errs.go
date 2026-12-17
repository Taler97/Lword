// Package errs defines the API error codes shared by all layers.
package errs

import "fmt"

const (
	Param                 = 10001
	BadState              = 10002
	Quota                 = 10003
	Unauthorized          = 20001
	TokenExpired          = 20002
	Forbidden             = 30001
	NotFound              = 40001
	BookNotFound          = 40002
	StateNotFound         = 40003
	Conflict              = 50001
	Duplicate             = 50002
	DependencyUnavailable = 90002
	Internal              = 90001
)

type E struct {
	Code int
	HTTP int
	Msg  string
}

func (e *E) Error() string { return e.Msg }

func New(code, httpStatus int, msg string) *E { return &E{Code: code, HTTP: httpStatus, Msg: msg} }
func Paramf(format string, args ...any) *E    { return New(Param, 400, fmt.Sprintf(format, args...)) }
func BadStatef(format string, args ...any) *E {
	return New(BadState, 409, fmt.Sprintf(format, args...))
}
func Unauthorizedf(code int, msg string) *E { return New(code, 401, msg) }
func Forbiddenf(format string, args ...any) *E {
	return New(Forbidden, 403, fmt.Sprintf(format, args...))
}
func NotFoundf(format string, args ...any) *E {
	return New(NotFound, 404, fmt.Sprintf(format, args...))
}
func BookNotFoundf(format string, args ...any) *E {
	return New(BookNotFound, 404, fmt.Sprintf(format, args...))
}
func Conflictf(format string, args ...any) *E {
	return New(Conflict, 409, fmt.Sprintf(format, args...))
}
func DependencyUnavailablef(format string, args ...any) *E {
	return New(DependencyUnavailable, 503, fmt.Sprintf(format, args...))
}
func InternalErr(msg string) *E { return New(Internal, 500, msg) }
