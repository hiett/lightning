package lightning

import (
	"encoding"
	"fmt"
	"reflect"

	"github.com/hiett/lightning/graphql"
)

var (
	textMarshalerType   = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
	bytesType           = reflect.TypeOf([]byte(nil))
)

func (b *Builder) graphQLType(goType reflect.Type, at string) (graphql.Type, error) {
	if goType.Kind() == reflect.Ptr {
		return b.namedOrList(goType.Elem(), at)
	}

	inner, err := b.namedOrList(goType, at)
	if err != nil {
		return nil, err
	}

	// An interface can be nil, so it is nullable like a pointer.
	if goType.Kind() == reflect.Interface {
		return inner, nil
	}

	return &graphql.NonNull{Type: inner}, nil
}

func (b *Builder) namedOrList(goType reflect.Type, at string) (graphql.Type, error) {
	if goType == bytesType {
		return newScalar(scalarBytes), nil
	}

	if goType.Kind() == reflect.Slice {
		elem, err := b.graphQLType(goType.Elem(), at)
		if err != nil {
			return nil, err
		}
		return &graphql.List{Type: elem}, nil
	}

	return b.namedType(goType, at)
}

func (b *Builder) namedType(goType reflect.Type, at string) (graphql.Type, error) {
	if binding := b.scalarBindingFor(goType); binding != nil {
		return b.customScalarType(binding), nil
	}

	if decl := b.declFor(goType); decl != nil {
		built, err := b.buildDecl(decl)
		if err != nil {
			return nil, err
		}
		return built, nil
	}

	if name, ok := scalarFor(goType); ok {
		return newScalar(name), nil
	}

	if goType.Kind() == reflect.Interface {
		return nil, fmt.Errorf("%s: the Go interface %s is not registered; declare it with lightning.Interface or lightning.Union", at, typeName(goType))
	}

	if implementsTextMarshaler(goType) {
		return textMarshalerScalar(), nil
	}

	if goType.Kind() == reflect.Struct {
		return nil, fmt.Errorf("%s: the Go type %s is not registered; declare it with lightning.Object", at, typeName(goType))
	}

	return nil, fmt.Errorf("%s: cannot express the Go type %s in GraphQL", at, typeName(goType))
}

func textMarshalerScalar() *graphql.Scalar {
	scalar := newScalar(scalarString)
	scalar.Unwrapper = func(source any) (any, error) {
		value := reflect.ValueOf(source)
		if !value.IsValid() || (value.Kind() == reflect.Ptr && value.IsNil()) {
			return nil, nil
		}
		marshaler, ok := value.Interface().(encoding.TextMarshaler)
		if !ok {
			// A value type whose MarshalText is on the pointer receiver.
			if value.CanAddr() {
				marshaler, ok = value.Addr().Interface().(encoding.TextMarshaler)
			}
			if !ok {
				addressable := reflect.New(value.Type())
				addressable.Elem().Set(value)
				marshaler, ok = addressable.Interface().(encoding.TextMarshaler)
			}
			if !ok {
				return nil, fmt.Errorf("%T does not marshal itself to text", source)
			}
		}
		text, err := marshaler.MarshalText()
		if err != nil {
			return nil, err
		}
		return string(text), nil
	}
	return scalar
}

func implementsTextMarshaler(goType reflect.Type) bool {
	return goType.Implements(textMarshalerType) || reflect.PointerTo(goType).Implements(textMarshalerType)
}

func typeName(t reflect.Type) string {
	if t == nil {
		return "nil"
	}
	return t.String()
}
