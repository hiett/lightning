package lightning

import (
	"fmt"
	"reflect"

	"github.com/hiett/lightning/graphql"
)

type scalarBinding struct {
	name   string
	encode func(any) (any, error)
	decode func(any) (any, error)
}

// Scalar registers the Go type T as a custom GraphQL scalar. encode produces
// what a client receives, and decode reads what a client sends.
func Scalar[T any](b *Builder, name string, encode func(T) (any, error), decode func(any) (T, error)) {
	ScalarAs[T](b, name, encode, decode)
}

// ScalarAs registers the Go type T to travel as an existing scalar, such as ID.
func ScalarAs[T any](b *Builder, name string, encode func(T) (any, error), decode func(any) (T, error)) {
	goType := reflect.TypeFor[T]()

	if b.scalars == nil {
		b.scalars = map[reflect.Type]*scalarBinding{}
	}
	if existing := b.scalars[goType]; existing != nil {
		b.errorf("%s is registered as the scalar %s and again as %s", typeName(goType), existing.name, name)
		return
	}
	if _, declared := b.decls[goType]; declared {
		b.errorf("%s is declared as a type and cannot also be a scalar", typeName(goType))
		return
	}

	b.scalars[goType] = &scalarBinding{
		name: name,
		encode: func(value any) (any, error) {
			typed, ok := value.(T)
			if !ok {
				rv := reflect.ValueOf(value)
				if rv.Kind() == reflect.Ptr {
					if rv.IsNil() {
						return nil, nil
					}
					typed, ok = rv.Elem().Interface().(T)
				}
				if !ok {
					return nil, fmt.Errorf("cannot serialise %T as %s", value, name)
				}
			}
			return encode(typed)
		},
		decode: func(value any) (any, error) {
			out, err := decode(value)
			if err != nil {
				return nil, err
			}
			return out, nil
		},
	}
}

// ScalarBinding says how a Go type travels: as the scalar Name, converted by
// Encode and Decode.
type ScalarBinding struct {
	Name   string
	Encode func(any) (any, error)
	Decode func(any) (any, error)
}

// ScalarShapes lets claim bind Go types to scalars by shape, such as every
// instantiation of a generic type. A claimed type is a scalar even if it is a
// slice. claim returns nil to pass, and runs once per type.
func (b *Builder) ScalarShapes(claim func(reflect.Type) *ScalarBinding) {
	b.scalarShapes = append(b.scalarShapes, claim)
}

func (b *Builder) scalarBindingFor(goType reflect.Type) *scalarBinding {
	if b.scalars != nil {
		if binding, ok := b.scalars[goType]; ok {
			return binding
		}
	}

	for _, claim := range b.scalarShapes {
		claimed := claim(goType)
		if claimed == nil {
			continue
		}
		binding := &scalarBinding{
			name:   claimed.Name,
			encode: claimed.Encode,
			decode: claimed.Decode,
		}
		if b.scalars == nil {
			b.scalars = map[reflect.Type]*scalarBinding{}
		}
		b.scalars[goType] = binding
		return binding
	}

	// A miss is cached too, so each claim runs once per type.
	if b.scalars == nil {
		b.scalars = map[reflect.Type]*scalarBinding{}
	}
	b.scalars[goType] = nil
	return nil
}

func (b *Builder) customScalarType(binding *scalarBinding) graphql.Type {
	scalar := newScalar(binding.name)
	scalar.Unwrapper = binding.encode
	return scalar
}

// ScalarType returns the built-in scalar named name.
func ScalarType(name string) *graphql.Scalar { return newScalar(name) }
