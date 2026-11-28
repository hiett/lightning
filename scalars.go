package lightning

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"time"

	"github.com/hiett/lightning/graphql"
)

const (
	scalarString  = "String"
	scalarInt     = "Int"
	scalarFloat   = "Float"
	scalarBoolean = "Boolean"
	scalarID      = "ID"
	scalarInt64   = "Int64"
	scalarTime    = "Time"
	scalarBytes   = "Bytes"
)

// ID is the GraphQL ID scalar: an opaque identifier sent as a string.
type ID struct {
	Value string
}

// NewID returns an ID holding value.
func NewID(value string) ID { return ID{Value: value} }

func (id ID) String() string { return id.Value }

var scalarDescriptions = map[string]string{
	scalarInt64: "A 64-bit signed integer, serialised as a decimal string because a JSON number cannot carry the full range without loss of precision.",
	scalarTime:  "An instant in time, serialised as an RFC 3339 timestamp.",
	scalarBytes: "Arbitrary binary data, serialised as a base64 string.",
}

var scalars = map[reflect.Type]string{
	reflect.TypeOf(bool(false)): scalarBoolean,

	reflect.TypeOf(int(0)):    scalarInt,
	reflect.TypeOf(int8(0)):   scalarInt,
	reflect.TypeOf(int16(0)):  scalarInt,
	reflect.TypeOf(int32(0)):  scalarInt,
	reflect.TypeOf(uint8(0)):  scalarInt,
	reflect.TypeOf(uint16(0)): scalarInt,

	reflect.TypeOf(int64(0)):  scalarInt64,
	reflect.TypeOf(uint(0)):   scalarInt64,
	reflect.TypeOf(uint32(0)): scalarInt64,
	reflect.TypeOf(uint64(0)): scalarInt64,

	reflect.TypeOf(float32(0)): scalarFloat,
	reflect.TypeOf(float64(0)): scalarFloat,

	reflect.TypeOf(string("")): scalarString,

	reflect.TypeOf(ID{}):        scalarID,
	reflect.TypeOf(time.Time{}): scalarTime,
	reflect.TypeOf([]byte{}):    scalarBytes,
}

// scalarFor maps a defined type like `type Email string` to its kind's scalar.
func scalarFor(goType reflect.Type) (string, bool) {
	if name, ok := scalars[goType]; ok {
		return name, true
	}
	for candidate, name := range scalars {
		if goType.Kind() == candidate.Kind() && isScalarKind(goType.Kind()) {
			return name, true
		}
	}
	return "", false
}

func isScalarKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64,
		reflect.String:
		return true
	}
	return false
}

var scalarUnwrappers = map[string]func(any) (any, error){
	scalarInt:   unwrapInt,
	scalarInt64: unwrapInt64,
	scalarID:    unwrapID,
}

func newScalar(name string) *graphql.Scalar {
	return &graphql.Scalar{
		Type:        name,
		Description: scalarDescriptions[name],
		Unwrapper:   scalarUnwrappers[name],
	}
}

func deref(source any) (reflect.Value, bool) {
	v := reflect.ValueOf(source)
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return reflect.Value{}, true
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return reflect.Value{}, true
	}
	return v, false
}

func unwrapInt(source any) (any, error) {
	v, isNil := deref(source)
	if isNil {
		return nil, nil
	}
	if v.CanInt() && (v.Int() < math.MinInt32 || v.Int() > math.MaxInt32) {
		return nil, fmt.Errorf("%d does not fit in a GraphQL Int; use int64 for the Int64 scalar", v.Int())
	}
	return v.Interface(), nil
}

func unwrapInt64(source any) (any, error) {
	v, isNil := deref(source)
	if isNil {
		return nil, nil
	}

	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10), nil
	default:
		return nil, fmt.Errorf("cannot serialise %s as %s", v.Type(), scalarInt64)
	}
}

func unwrapID(source any) (any, error) {
	v, isNil := deref(source)
	if isNil {
		return nil, nil
	}

	if id, ok := v.Interface().(ID); ok {
		return id.Value, nil
	}
	if v.Kind() == reflect.String {
		return v.String(), nil
	}
	return nil, fmt.Errorf("cannot serialise %s as %s", v.Type(), scalarID)
}
