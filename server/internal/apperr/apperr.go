package apperr

import (
	"errors"
	"net/http"
	"time"
)

type Error struct {
	Status     int
	Code       string
	Message    string
	Details    map[string]any
	RetryAfter time.Duration
	Cause      error
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return e.Code + ": " + e.Message + ": " + e.Cause.Error()
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Cause }

func (e *Error) With(details map[string]any) *Error {
	c := *e
	c.Details = details
	return &c
}

func (e *Error) Wrap(cause error) *Error {
	c := *e
	c.Cause = cause
	return &c
}

func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func BadRequest(message string) *Error {
	return New(http.StatusBadRequest, "INVALID_REQUEST", message)
}

func NotFound(message string) *Error {
	return New(http.StatusNotFound, "NOT_FOUND", message)
}

func RateLimited(retryAfter time.Duration) *Error {
	e := New(http.StatusTooManyRequests, "RATE_LIMITED", "too many failed attempts, try again later")
	e.RetryAfter = retryAfter
	return e
}

func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return "INTERNAL"
}
