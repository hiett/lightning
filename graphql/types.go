package graphql

import (
	"context"
	"fmt"
)

// Type is a GraphQL type: a *Scalar, *Enum, *Object, *Interface, *Union,
// *InputObject, *List or *NonNull.
type Type interface {
	String() string
	isType()
}

// Scalar is a leaf type. Unwrapper, if set, converts a resolved Go value into
// what is written to the response.
type Scalar struct {
	Type        string
	Description string
	Unwrapper   func(any) (any, error)
}

// Enum is a set of named values. ReverseMap maps each Go value to its name.
type Enum struct {
	Type               string
	Description        string
	Values             []string
	ReverseMap         map[any]string
	Descriptions       map[string]string
	DeprecationReasons map[string]string
}

// Object is a type with fields.
type Object struct {
	Name        string
	Description string
	Fields      map[string]*Field
	Interfaces  map[string]*Interface
	Unions      map[string]*Union
}

// Interface is a set of fields its PossibleTypes all have. TypeResolver
// reports which possible type a value is, and the value to resolve it as; an
// empty name means null.
type Interface struct {
	Name          string
	Description   string
	Fields        map[string]*Field
	PossibleTypes map[string]*Object
	TypeResolver  func(value any) (name string, concrete any, err error)
}

// Union is one of several object types, chosen by TypeResolver.
type Union struct {
	Name         string
	Description  string
	Types        map[string]*Object
	TypeResolver func(value any) (name string, concrete any, err error)
}

// InputObject is a structured argument.
type InputObject struct {
	Name              string
	Description       string
	InputFields       map[string]Type
	FieldDescriptions map[string]string
}

// List is a list of Type.
type List struct {
	Type Type
}

// NonNull is a Type that is never null.
type NonNull struct {
	Type Type
}

func (s *Scalar) String() string       { return s.Type }
func (e *Enum) String() string         { return e.Type }
func (o *Object) String() string       { return o.Name }
func (i *Interface) String() string    { return i.Name }
func (u *Union) String() string        { return u.Name }
func (io *InputObject) String() string { return io.Name }
func (l *List) String() string         { return fmt.Sprintf("[%s]", l.Type) }
func (n *NonNull) String() string      { return fmt.Sprintf("%s!", n.Type) }

func (*Scalar) isType()      {}
func (*Enum) isType()        {}
func (*Object) isType()      {}
func (*Interface) isType()   {}
func (*Union) isType()       {}
func (*InputObject) isType() {}
func (*List) isType()        {}
func (*NonNull) isType()     {}

// A Resolver computes a field's value for one parent.
type Resolver func(ctx context.Context, source, args any) (any, error)

// A BatchResolver computes a field's value for many parents at once, returning
// one result per parent in the same order.
type BatchResolver func(ctx context.Context, sources []any, args any) ([]any, error)

// Field is a field of an object or interface.
//
// It resolves through ResolveBatch when that is set, and through Resolve
// otherwise. Inline marks a Resolve cheap enough to run without a goroutine of
// its own, such as reading a struct field.
type Field struct {
	Type              Type
	Description       string
	DeprecationReason string

	Args            map[string]Type
	ArgDescriptions map[string]string
	ParseArguments  func(json any) (any, error)

	Resolve      Resolver
	ResolveBatch BatchResolver
	Inline       bool
}

// fragmentApplies reports whether a fragment on the named type applies to an
// object of type o.
func fragmentApplies(on string, o *Object) bool {
	if on == "" || o == nil || on == o.Name {
		return true
	}
	_, isInterface := o.Interfaces[on]
	_, isUnion := o.Unions[on]
	return isInterface || isUnion
}
