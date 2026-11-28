package graphql

import (
	"context"
	"fmt"
)

// Type represents a GraphQL type, and should be either an Object, a Scalar,
// or a List
type Type interface {
	String() string

	// isType() is a no-op used to tag the known values of Type, to prevent
	// arbitrary interface{} from implementing Type
	isType()
}

// Scalar is a leaf value.  A custom "Unwrapper" can be attached to the scalar
// so it can have a custom unwrapping (if nil we will use the default unwrapper).
type Scalar struct {
	Type        string
	Description string
	Unwrapper   func(interface{}) (interface{}, error)
}

func (s *Scalar) isType() {}

func (s *Scalar) String() string {
	return s.Type
}

// Enum is a leaf value
type Enum struct {
	Type        string
	Description string
	Values      []string
	ReverseMap  map[interface{}]string

	// Descriptions holds documentation for individual enum values, keyed by
	// value name.
	Descriptions map[string]string

	// DeprecationReasons marks individual enum values deprecated, keyed by
	// value name.
	DeprecationReasons map[string]string
}

func (e *Enum) isType() {}

func (e *Enum) String() string {
	return e.Type
}

func (e *Enum) enumValues() []string {
	return e.Values
}

// Object is a value with several fields
type Object struct {
	Name        string
	Description string
	Fields      map[string]*Field

	// Interfaces holds every interface this object declares it implements,
	// keyed by interface name.
	Interfaces map[string]*Interface

	// Unions holds every union this object is a member of, keyed by union
	// name. A fragment may name a union the enclosing object belongs to, so
	// matching a type condition needs to know about them.
	Unions map[string]*Union
}

func (o *Object) isType() {}

func (o *Object) String() string {
	return o.Name
}

// List is a collection of other values
type List struct {
	Type Type
}

func (l *List) isType() {}

func (l *List) String() string {
	return fmt.Sprintf("[%s]", l.Type)
}

type InputObject struct {
	Name        string
	Description string
	InputFields map[string]Type

	// FieldDescriptions holds documentation for individual input fields, keyed
	// by field name.
	FieldDescriptions map[string]string
}

func (io *InputObject) isType() {}

func (io *InputObject) String() string {
	return io.Name
}

// NonNull is a non-nullable other value
type NonNull struct {
	Type Type
}

func (n *NonNull) isType() {}

func (n *NonNull) String() string {
	return fmt.Sprintf("%s!", n.Type)
}

// Interface is an abstract type: a set of fields that several object types
// each promise to provide.
//
// A value of an interface type is always a value of one of its PossibleTypes;
// which one is decided at execution time by the interface's TypeResolver.
type Interface struct {
	Name        string
	Description string
	Fields      map[string]*Field

	// PossibleTypes holds every object type that implements this interface,
	// keyed by type name.
	PossibleTypes map[string]*Object

	// TypeResolver inspects a value flowing through a field of this interface
	// type and reports which of PossibleTypes it carries, along with the value
	// to resolve for that type. An empty name means the value is absent, and is
	// written as null.
	TypeResolver func(value interface{}) (name string, concrete interface{}, err error)
}

// Implements reports whether an object type implements the named interface.
func (o *Object) Implements(name string) bool {
	_, ok := o.Interfaces[name]
	return ok
}

// fragmentApplies reports whether a fragment with the given type condition
// applies to a value of object type o.
//
// A fragment with no type condition applies to whatever encloses it; otherwise
// the condition must name the object itself, an interface it implements, or a
// union it belongs to.
func fragmentApplies(on string, o *Object) bool {
	if on == "" || o == nil {
		return true
	}
	if on == o.Name {
		return true
	}
	if o.Implements(on) {
		return true
	}
	_, member := o.Unions[on]
	return member
}

func (i *Interface) isType() {}

func (i *Interface) String() string {
	return i.Name
}

// Union is a option between multiple types
type Union struct {
	Name        string
	Description string
	Types       map[string]*Object

	// TypeResolver inspects a value flowing through a field of this union type
	// and reports which of Types it carries, along with the value to resolve
	// for that type. An empty name means the value is absent.
	TypeResolver func(value interface{}) (name string, concrete interface{}, err error)
}

func (*Union) isType() {}

func (u *Union) String() string {
	return u.Name
}

// Verify *Scalar, *Object, *List, *InputObject, and *NonNull implement Type
var _ Type = &Scalar{}
var _ Type = &Object{}
var _ Type = &List{}
var _ Type = &InputObject{}
var _ Type = &NonNull{}
var _ Type = &Enum{}
var _ Type = &Union{}
var _ Type = &Interface{}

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
