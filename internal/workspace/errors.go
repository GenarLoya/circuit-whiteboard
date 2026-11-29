package workspace

import (
	"errors"
	"fmt"
)

// Error codes. The REST API maps them to HTTP statuses.
const (
	CodeNotFound           = "not_found"
	CodeBadRequest         = "bad_request"
	CodeValidation         = "validation_failed"
	CodeInvalidEndpoint    = "invalid_endpoint"
	CodeUnknownType        = "unknown_type"
	CodeDesignatorConflict = "designator_conflict"
	CodeRevisionConflict   = "revision_conflict"
	CodeInUse              = "in_use"
)

// Error is a domain error with enough detail for agents to correct a request.
type Error struct {
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	OpIndex     *int     `json:"opIndex,omitempty"`     // failing operation in a batch
	Revision    int64    `json:"revision,omitempty"`    // current workspace revision
	Current     any      `json:"current,omitempty"`     // current state of the entity, if any
	Suggestions []string `json:"suggestions,omitempty"` // closest component type ids
	ValidPins   []string `json:"validPins,omitempty"`   // pins of the referenced component
}

func (e *Error) Error() string {
	if e.OpIndex != nil {
		return fmt.Sprintf("operation %d: %s", *e.OpIndex, e.Message)
	}
	return e.Message
}

func errf(code, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

// ErrNotFound is returned (wrapped in *Error) for unknown workspaces.
var ErrNotFound = errors.New("not found")

// IsNotFound reports whether err is a not-found domain error.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == CodeNotFound
}

// CodeOf returns the domain error code or "".
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
