// Package apperr содержит типизированные ошибки приложения.
// Слои выше (хендлеры) по типу ошибки выбирают HTTP-код.
package apperr

import "errors"

var (
	ErrInvalid  = errors.New("invalid")
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// Error — ошибка с понятным сообщением и, при необходимости, ошибками по полям.
type Error struct {
	Kind    error
	Message string
	Fields  map[string]string
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Kind }

func Invalid(msg string, fields map[string]string) *Error {
	return &Error{Kind: ErrInvalid, Message: msg, Fields: fields}
}
func NotFound(msg string) *Error { return &Error{Kind: ErrNotFound, Message: msg} }
func Conflict(msg string) *Error { return &Error{Kind: ErrConflict, Message: msg} }
