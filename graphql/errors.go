package graphql

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// NewClientError returns an error whose message the client sees. The client
// sees any other error a resolver returns as "Internal server error".
func NewClientError(format string, args ...any) error {
	return &clientError{message: fmt.Sprintf(format, args...)}
}

type clientError struct{ message string }

func (e *clientError) Error() string { return e.message }

// SanitizeError returns the message a client may see for err.
func SanitizeError(err error) string {
	var client *clientError
	if errors.As(err, &client) {
		return client.message
	}
	var multi *multiError
	if errors.As(err, &multi) {
		return multi.Error()
	}
	return "Internal server error"
}

// pathError is an error raised by a field, with the path to that field stored
// innermost first.
type pathError struct {
	inner error
	path  []any
}

func withPath(path []any, err error) error {
	if pe, ok := err.(*pathError); ok {
		return &pathError{inner: pe.inner, path: append(pe.path, path...)}
	}
	return &pathError{inner: err, path: path}
}

func (pe *pathError) Unwrap() error { return pe.inner }

func (pe *pathError) Error() string {
	return formatPath(pe.responsePath()) + ": " + pe.inner.Error()
}

func (pe *pathError) responsePath() []any {
	path := make([]any, len(pe.path))
	for i, segment := range pe.path {
		path[len(path)-1-i] = segment
	}
	return path
}

func formatPath(path []any) string {
	segments := make([]string, len(path))
	for i, segment := range path {
		segments[i] = fmt.Sprint(segment)
	}
	return strings.Join(segments, ".")
}

type multiError struct {
	Errors []*responseError
}

func (e *multiError) Error() string {
	messages := make([]string, len(e.Errors))
	for i, err := range e.Errors {
		messages[i] = err.Message
	}
	return strings.Join(messages, "; ")
}

type errorLocation struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type responseError struct {
	Message    string          `json:"message"`
	Locations  []errorLocation `json:"locations,omitempty"`
	Path       []any           `json:"path,omitempty"`
	Extensions map[string]any  `json:"extensions,omitempty"`
}

// response is a GraphQL response. A request that failed before execution has
// no data key at all.
type response struct {
	Data    any
	HasData bool
	Errors  []*responseError
}

func newResponse(data any, err error) *response {
	return &response{Data: data, HasData: true, Errors: asResponseErrors(err)}
}

func newRequestErrorResponse(err error) *response {
	return &response{Errors: asResponseErrors(err)}
}

func (r *response) MarshalJSON() ([]byte, error) {
	out := map[string]any{}
	if r.HasData {
		out["data"] = r.Data
	}
	if len(r.Errors) > 0 {
		out["errors"] = r.Errors
	}
	return json.Marshal(out)
}

func asResponseErrors(err error) []*responseError {
	if err == nil {
		return nil
	}
	var multi *multiError
	if errors.As(err, &multi) {
		return multi.Errors
	}
	out := &responseError{Message: SanitizeError(err)}
	if pe, ok := err.(*pathError); ok {
		out.Path = pe.responsePath()
	}
	return []*responseError{out}
}
