package entity

import (
	"errors"
	"net/http"
)

// Sentinels used by stores and services. Handlers translate them into the
// unified error envelope.
var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrForbidden    = errors.New("forbidden")
	ErrUnauthorized = errors.New("unauthorized")
)

// APIError carries an HTTP status, a stable machine code and a user-facing
// message. Services return these for expected failures.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string { return e.Message }

// NewAPIError builds an APIError.
func NewAPIError(status int, code, message string) error {
	return &APIError{Status: status, Code: code, Message: message}
}

func BadRequest(code, message string) error { return NewAPIError(http.StatusBadRequest, code, message) }
func Unauthorized(message string) error {
	return NewAPIError(http.StatusUnauthorized, "unauthorized", message)
}
func Forbidden(message string) error      { return NewAPIError(http.StatusForbidden, "forbidden", message) }
func NotFound(message string) error       { return NewAPIError(http.StatusNotFound, "not_found", message) }
func Conflict(code, message string) error { return NewAPIError(http.StatusConflict, code, message) }
func TooMany(message string) error {
	return NewAPIError(http.StatusTooManyRequests, "rate_limited", message)
}
func Unprocessable(code, message string) error {
	return NewAPIError(http.StatusUnprocessableEntity, code, message)
}
