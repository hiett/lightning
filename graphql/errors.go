package graphql

import (
	"bytes"
	"fmt"
	"strconv"
)

type sanitizedError interface {
	error
	sanitizedError() string
}

type safeError struct {
	inner   error
	message string
}

type clientError safeError

func (e clientError) Error() string {
	return e.message
}

func (e clientError) sanitizedError() string {
	return e.message
}

func (e safeError) Error() string {
	return e.message
}

func (e safeError) sanitizedError() string {
	return e.message
}

func (e safeError) Reason() string {
	return e.message
}

// Unwrap returns the wrapped error, implementing go's 1.13 error wrapping proposal.
func (e safeError) Unwrap() error {
	return e.inner
}

func NewClientError(format string, a ...interface{}) error {
	return clientError{message: fmt.Sprintf(format, a...)}
}

func newSafeError(format string, a ...interface{}) error {
	return safeError{message: fmt.Sprintf(format, a...)}
}

// WrapAsSafeError wraps an error into a "safeError", and takes in a message.
// This message can be used like fmt.Sprintf to take in formatting and arguments.
func wrapAsSafeError(err error, format string, a ...interface{}) error {
	return safeError{inner: err, message: fmt.Sprintf(format, a...)}
}

// IsSanitized reports whether an error is safe to show a client.
//
// It looks through the path decoration the executor adds as an error unwinds,
// which a bare `err.(sanitizedError)` type assertion does not: a client-safe
// error that came from a field several levels down is still client-safe.
func isSanitized(err error) bool {
	if pe, ok := err.(*pathError); ok {
		return isSanitized(pe.inner)
	}
	_, ok := err.(sanitizedError)
	return ok
}

// SanitizeError returns a sanitized error message for an error.
//
// It looks through a path decoration, so that an error which was safe to show a
// client stays safe to show them after the executor has recorded where it came
// from.
func SanitizeError(err error) string {
	if pe, ok := err.(*pathError); ok {
		return SanitizeError(pe.inner)
	}
	if sanitized, ok := err.(sanitizedError); ok {
		return sanitized.sanitizedError()
	}
	return "Internal server error"
}

// pathError decorates an error with the response path of the field that raised
// it. Segments are field aliases (string) and list indices (int), stored
// innermost-first because the path is built as the error unwinds.
type pathError struct {
	inner error
	path  []interface{}
}

// nestPathErrorMulti records that err came from a field several levels down.
//
// A client-safe error is decorated like any other. It used to be returned
// undecorated, on the grounds that its message is for human consumption and
// prefixing a path would spoil it — but the path now lives in a structured
// field of the response rather than in the message, and a client-safe error is
// exactly the kind a client most needs the path of.
func nestPathErrorMulti(path []interface{}, err error) error {
	if pe, ok := err.(*pathError); ok {
		return &pathError{
			inner: pe.inner,
			path:  append(pe.path, path...),
		}
	}

	return &pathError{
		inner: err,
		path:  path,
	}
}

func nestPathError(key interface{}, err error) error {
	if pe, ok := err.(*pathError); ok {
		return &pathError{
			inner: pe.inner,
			path:  append(pe.path, key),
		}
	}

	return &pathError{
		inner: err,
		path:  []interface{}{key},
	}
}

func errorCause(err error) error {
	if pe, ok := err.(*pathError); ok {
		return pe.inner
	}
	return err
}

func (pe *pathError) Unwrap() error {
	return pe.inner
}

func (pe *pathError) Error() string {
	var buffer bytes.Buffer
	writePath(pe, &buffer)
	buffer.WriteString(": ")
	buffer.WriteString(pe.inner.Error())
	return buffer.String()
}

// responsePath returns the error's path in response order, outermost segment
// first, as the specification requires an error's "path" to be written.
func (pe *pathError) responsePath() []interface{} {
	path := make([]interface{}, 0, len(pe.path))
	for i := len(pe.path) - 1; i >= 0; i-- {
		path = append(path, pe.path[i])
	}
	return path
}

func (pe *pathError) Reason() string {
	var buffer bytes.Buffer
	writePath(pe, &buffer)
	return buffer.String()
}

// Writes path from pe into buffer
func writePath(pe *pathError, buffer *bytes.Buffer) {
	for i := len(pe.path) - 1; i >= 0; i-- {
		if i < len(pe.path)-1 {
			buffer.WriteString(".")
		}
		switch segment := pe.path[i].(type) {
		case string:
			buffer.WriteString(segment)
		case int:
			buffer.WriteString(strconv.Itoa(segment))
		default:
			fmt.Fprint(buffer, segment)
		}
	}
}
