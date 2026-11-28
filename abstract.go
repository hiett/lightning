package lightning

import (
	"context"
	"fmt"
	"reflect"

	"github.com/hiett/lightning/graphql"
)

// Interface declares the Go interface I as a GraphQL interface. A value's
// concrete Go type decides which member it is.
//
//	type Actor interface{ DisplayName() string }
//
//	actor := lightning.Interface[Actor](b)
//	actor.Attr("displayName", func(a Actor) string { return a.DisplayName() })
//	lightning.Implements(actor, user, func(u *User) Actor { return u })
func Interface[I any](b *Builder) *AbstractType[I] {
	goType := reflect.TypeFor[I]()
	if goType.Kind() != reflect.Interface {
		b.errorf("lightning.Interface: %s is not a Go interface; a GraphQL interface is backed by one", typeName(goType))
		return &AbstractType[I]{b: b, decl: &typeDecl{name: typeName(goType), goType: goType}}
	}
	return &AbstractType[I]{b: b, decl: b.declare(goType, kindInterface)}
}

// AbstractType is a declared GraphQL interface or union backed by the Go
// interface I.
type AbstractType[I any] struct {
	b    *Builder
	decl *typeDecl
}

// Describe documents the type.
func (a *AbstractType[I]) Describe(description string) *AbstractType[I] {
	a.decl.description = description
	return a
}

// Name sets the type's GraphQL name.
func (a *AbstractType[I]) Name(name string) *AbstractType[I] {
	a.decl.name = name
	return a
}

// GraphQLName returns the type's GraphQL name.
func (a *AbstractType[I]) GraphQLName() string { return a.decl.name }

// Field declares an interface field. Members that do not declare it themselves
// use this resolver.
func (a *AbstractType[I]) Field[R any](name string, resolve func(ctx context.Context, parent I) (R, error)) *Field {
	decl := &fieldDecl{
		name:     name,
		goResult: reflect.TypeFor[R](),
		source:   callSite(),
		meta:     map[string]any{},
		resolve: func(ctx context.Context, source, _ any) (any, error) {
			parent, ok := source.(I)
			if !ok {
				return nil, nil
			}
			return resolve(ctx, parent)
		},
	}
	a.decl.fields = append(a.decl.fields, decl)
	return &Field{b: a.b, parent: a.decl, decl: decl}
}

// Attr declares an interface field computed from the value alone.
func (a *AbstractType[I]) Attr[R any](name string, resolve func(parent I) R) *Field {
	decl := &fieldDecl{
		name:     name,
		goResult: reflect.TypeFor[R](),
		source:   callSite(),
		meta:     map[string]any{},
		inline:   true,
		resolve: func(_ context.Context, source, _ any) (any, error) {
			parent, ok := source.(I)
			if !ok {
				return nil, nil
			}
			return resolve(parent), nil
		},
	}
	a.decl.fields = append(a.decl.fields, decl)
	return &Field{b: a.b, parent: a.decl, decl: decl}
}

// FieldArgs declares an interface field that takes arguments.
func (a *AbstractType[I]) FieldArgs[R, A any](name string, resolve func(ctx context.Context, parent I, args A) (R, error)) *Field {
	argsType := reflect.TypeFor[A]()
	decl := &fieldDecl{
		name:     name,
		goResult: reflect.TypeFor[R](),
		goArgs:   argsType,
		source:   callSite(),
		meta:     map[string]any{},
		resolve: func(ctx context.Context, source, args any) (any, error) {
			parent, ok := source.(I)
			if !ok {
				return nil, nil
			}
			typed, ok := args.(A)
			if !ok {
				return nil, fmt.Errorf("%s: arguments are %T, expected %s", name, args, typeName(argsType))
			}
			return resolve(ctx, parent, typed)
		},
	}
	a.decl.fields = append(a.decl.fields, decl)
	return &Field{b: a.b, parent: a.decl, decl: decl}
}

// Union declares the Go interface I as a GraphQL union. Members join it with
// Implements.
//
//	type Shape interface{ isShape() }
//
//	shape := lightning.Union[Shape](b)
//	lightning.Implements(shape, circle, func(c *Circle) Shape { return c })
func Union[I any](b *Builder) *AbstractType[I] {
	goType := reflect.TypeFor[I]()
	if goType.Kind() != reflect.Interface {
		b.errorf("lightning.Union: %s is not a Go interface; a GraphQL union is backed by one", typeName(goType))
		return &AbstractType[I]{b: b, decl: &typeDecl{name: typeName(goType), goType: goType}}
	}
	return &AbstractType[I]{b: b, decl: b.declare(goType, kindUnion)}
}

// Implements makes the object type T a member of the interface or union I.
// The witness only compiles if *T satisfies I.
//
//	lightning.Implements(actor, user, func(u *User) Actor { return u })
func Implements[I, T any](abstract *AbstractType[I], object *Type[T], witness func(*T) I) {
	if abstract.b != object.b {
		abstract.b.errorf("lightning.Implements: %s and %s come from different builders", abstract.decl.name, object.decl.name)
		return
	}
	if abstract.decl.kind != kindInterface && abstract.decl.kind != kindUnion {
		abstract.b.errorf("lightning.Implements: %s is not an interface or a union", abstract.decl.name)
		return
	}
	if object.decl.kind != kindObject {
		abstract.b.errorf("lightning.Implements: %s is not an object type", object.decl.name)
		return
	}

	for _, member := range abstract.decl.members {
		if member == object.decl {
			return
		}
	}
	abstract.decl.members = append(abstract.decl.members, object.decl)
}

func (b *Builder) buildInterface(decl *typeDecl) (graphql.Type, error) {
	iface := &graphql.Interface{
		Name:          decl.name,
		Description:   decl.description,
		Fields:        map[string]*graphql.Field{},
		PossibleTypes: map[string]*graphql.Object{},
	}
	b.built[decl] = iface

	for _, field := range decl.fields {
		built, err := b.buildField(decl, field)
		if err != nil {
			return nil, err
		}
		iface.Fields[field.name] = built
	}

	if len(decl.members) == 0 {
		return nil, fmt.Errorf("the interface %s has no implementing types; register one with lightning.Implements", decl.name)
	}

	// An interface with no fields of its own takes those its members share.
	if len(iface.Fields) == 0 {
		shared, err := b.sharedFields(decl)
		if err != nil {
			return nil, err
		}
		if len(shared) == 0 {
			return nil, fmt.Errorf("the interface %s has no fields and its implementing types share none; declare at least one", decl.name)
		}
		iface.Fields = shared
	}

	iface.TypeResolver = b.abstractTypeResolver(decl)
	return iface, nil
}

func (b *Builder) buildUnion(decl *typeDecl) (graphql.Type, error) {
	union := &graphql.Union{
		Name:        decl.name,
		Description: decl.description,
		Types:       map[string]*graphql.Object{},
	}
	b.built[decl] = union

	if len(decl.fields) > 0 {
		return nil, fmt.Errorf("the union %s declares fields; a union has none, and its members are reached through fragments", decl.name)
	}
	if len(decl.members) == 0 {
		return nil, fmt.Errorf("the union %s has no member types; register one with lightning.Implements", decl.name)
	}

	union.TypeResolver = b.abstractTypeResolver(decl)
	return union, nil
}

func (b *Builder) sharedFields(decl *typeDecl) (map[string]*graphql.Field, error) {
	first, err := b.memberObject(decl.members[0])
	if err != nil {
		return nil, err
	}

	shared := map[string]*graphql.Field{}
	for _, name := range sortedFieldNames(first.Fields) {
		candidate := first.Fields[name]
		agreed := true
		for _, member := range decl.members[1:] {
			object, err := b.memberObject(member)
			if err != nil {
				return nil, err
			}
			other, ok := object.Fields[name]
			if !ok || other.Type.String() != candidate.Type.String() {
				agreed = false
				break
			}
		}
		if agreed {
			shared[name] = candidate
		}
	}
	return shared, nil
}

func (b *Builder) memberObject(decl *typeDecl) (*graphql.Object, error) {
	built, err := b.buildDecl(decl)
	if err != nil {
		return nil, err
	}
	object, ok := unwrapNonNull(built).(*graphql.Object)
	if !ok {
		return nil, fmt.Errorf("%s is not an object type", decl.name)
	}
	return object, nil
}

func (b *Builder) abstractTypeResolver(decl *typeDecl) func(any) (string, any, error) {
	return func(value any) (string, any, error) {
		if value == nil {
			return "", nil, nil
		}
		rv := reflect.ValueOf(value)
		if rv.Kind() == reflect.Ptr && rv.IsNil() {
			return "", nil, nil
		}

		goType := rv.Type()
		for goType.Kind() == reflect.Ptr {
			goType = goType.Elem()
		}

		for _, member := range decl.members {
			if member.goType == goType {
				return member.name, value, nil
			}
		}

		return "", nil, fmt.Errorf("%s: a value of Go type %s was returned, which is not one of its types; register it with lightning.Implements",
			decl.name, typeName(rv.Type()))
	}
}

// wireAbstractTypes links members to interfaces and unions once all are built.
func (b *Builder) wireAbstractTypes() error {
	for _, decl := range b.order {
		if decl.kind != kindInterface && decl.kind != kindUnion {
			continue
		}

		built, ok := b.built[decl]
		if !ok {
			continue
		}

		for _, member := range decl.members {
			object, err := b.memberObject(member)
			if err != nil {
				b.errs = append(b.errs, err)
				continue
			}

			switch abstract := built.(type) {
			case *graphql.Interface:
				abstract.PossibleTypes[object.Name] = object
				if object.Interfaces == nil {
					object.Interfaces = map[string]*graphql.Interface{}
				}
				object.Interfaces[decl.name] = abstract

				for _, name := range sortedFieldNames(abstract.Fields) {
					want := abstract.Fields[name]
					have, ok := object.Fields[name]
					if !ok {
						object.Fields[name] = want
						continue
					}
					if have.Type.String() != want.Type.String() {
						b.errorf("%s.%s is %s, but the interface %s declares it as %s", object.Name, name, have.Type, decl.name, want.Type)
					}
				}

			case *graphql.Union:
				abstract.Types[object.Name] = object
				if object.Unions == nil {
					object.Unions = map[string]*graphql.Union{}
				}
				object.Unions[decl.name] = abstract
			}
		}
	}

	if len(b.errs) > 0 {
		return b.combinedError()
	}
	return nil
}
