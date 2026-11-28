package lightning

import (
	"fmt"
	"reflect"

	"github.com/hiett/lightning/graphql"
)

// Builder returns the Builder the type belongs to.
func (t *Type[T]) Builder() *Builder { return t.b }

// Builder returns the Builder the type belongs to.
func (a *AbstractType[I]) Builder() *Builder { return a.b }

// SourceAs converts a resolver's source value to a *T.
func SourceAs[T any](source any) (*T, bool) { return sourceAs[T](source) }

// RawFieldArgs declares a field with an untyped resolver, for plugins. typeOf
// computes the field's type during Build.
func (t *Type[T]) RawFieldArgs(
	name string,
	argsType reflect.Type,
	resolve graphql.Resolver,
	typeOf func(*Builder) (graphql.Type, error),
) *Field {
	decl := &fieldDecl{
		name:     name,
		goArgs:   argsType,
		resolve:  resolve,
		typeOf:   typeOf,
		source:   "plugin",
		meta:     map[string]any{},
		goResult: nil,
	}
	t.decl.fields = append(t.decl.fields, decl)
	return &Field{b: t.b, parent: t.decl, decl: decl}
}

// Placeholder returns a Field that is not part of the type, for a plugin that
// has reported an error but must return a Field.
func (t *Type[T]) Placeholder(name string) *Field {
	return &Field{b: t.b, parent: t.decl, decl: &fieldDecl{name: name, meta: map[string]any{}}}
}

// BuiltType returns the built GraphQL type for a declared Go type.
func (b *Builder) BuiltType(goType reflect.Type) (graphql.Type, error) {
	decl := b.declFor(goType)
	if decl == nil {
		return nil, fmt.Errorf("%s is not declared; declare it with lightning.Object", typeName(goType))
	}
	return b.buildDecl(decl)
}
