package lightning

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"runtime"
	"strings"

	"github.com/hiett/lightning/graphql"
)

// Field declares a field resolved by a function. The result type R decides the
// field's GraphQL type and nullability. Each parent resolves on its own
// goroutine.
//
//	user.Field("manager", func(ctx context.Context, u *User) (*User, error) {
//	    return store.User(ctx, u.ManagerID)
//	})
func (t *Type[T]) Field[R any](name string, resolve func(ctx context.Context, parent *T) (R, error)) *Field {
	return t.declare(name, reflect.TypeFor[R](), nil, func(ctx context.Context, source, _ any) (any, error) {
		parent, ok := sourceAs[T](source)
		if !ok {
			return nil, nil
		}
		return resolve(ctx, parent)
	})
}

// FieldArgs declares a field that takes arguments. A is a struct whose fields
// are the arguments: a pointer is optional, a value is required.
//
//	type SearchArgs struct {
//	    Term  string `description:"What to look for."`
//	    Limit int32  `default:"20"`
//	}
//
//	q.FieldArgs("search", func(ctx context.Context, _ *lightning.Root, args SearchArgs) ([]*Task, error) {
//	    return store.Search(ctx, args.Term, args.Limit)
//	})
func (t *Type[T]) FieldArgs[R, A any](name string, resolve func(ctx context.Context, parent *T, args A) (R, error)) *Field {
	return t.declare(name, reflect.TypeFor[R](), reflect.TypeFor[A](), func(ctx context.Context, source, args any) (any, error) {
		parent, ok := sourceAs[T](source)
		if !ok {
			return nil, nil
		}
		return resolve(ctx, parent, args.(A))
	})
}

// Attr declares a field computed from the parent alone. It runs inline, so it
// should be cheap.
//
//	user.Attr("displayName", func(u *User) string { return u.Name })
func (t *Type[T]) Attr[R any](name string, resolve func(parent *T) R) *Field {
	field := t.declare(name, reflect.TypeFor[R](), nil, func(_ context.Context, source, _ any) (any, error) {
		parent, ok := sourceAs[T](source)
		if !ok {
			return nil, nil
		}
		return resolve(parent), nil
	})
	field.decl.inline = true
	return field
}

func sourceAs[T any](source any) (*T, bool) {
	switch typed := source.(type) {
	case *T:
		return typed, typed != nil
	case T:
		return &typed, true
	case nil:
		return new(T), true
	}

	value := reflect.ValueOf(source)
	for value.Kind() == reflect.Ptr {
		if value.IsNil() {
			return nil, false
		}
		value = value.Elem()
	}
	if typed, ok := value.Interface().(T); ok {
		return &typed, true
	}
	return new(T), true
}

func (t *Type[T]) declare(name string, goResult, goArgs reflect.Type, resolve graphql.Resolver) *Field {
	decl := &fieldDecl{
		name:     name,
		goResult: goResult,
		goArgs:   goArgs,
		resolve:  resolve,
		source:   callSite(),
		meta:     map[string]any{},
	}
	if name == "" {
		t.b.errorf("%s: a field needs a name (declared at %s)", t.decl.name, decl.source)
	}
	t.decl.fields = append(t.decl.fields, decl)
	return &Field{b: t.b, parent: t.decl, decl: decl}
}

func callSite() string {
	pcs := make([]uintptr, 16)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if !strings.HasPrefix(frame.Function, "github.com/hiett/lightning.") {
			return fmt.Sprintf("%s:%d", frame.File[strings.LastIndex(frame.File, "/")+1:], frame.Line)
		}
		if !more {
			return "unknown"
		}
	}
}

// Field is a declared field.
type Field struct {
	b      *Builder
	parent *typeDecl
	decl   *fieldDecl
}

// Describe documents the field.
func (f *Field) Describe(description string) *Field {
	f.decl.description = description
	return f
}

// Deprecate marks the field deprecated.
func (f *Field) Deprecate(reason string) *Field {
	f.decl.deprecated = cmp.Or(reason, DefaultDeprecationReason)
	return f
}

// NonNull marks the field non-null whatever its Go type says.
func (f *Field) NonNull() *Field {
	nonNull := true
	f.decl.nonNull = &nonNull
	return f
}

// Nullable marks the field nullable whatever its Go type says.
func (f *Field) Nullable() *Field {
	nonNull := false
	f.decl.nonNull = &nonNull
	return f
}

// Meta attaches a value for plugins to read.
func (f *Field) Meta(key string, value any) *Field {
	f.decl.meta[key] = value
	return f
}

// Name returns the field's name.
func (f *Field) Name() string { return f.decl.name }

// FieldInfo is a plugin's read-only view of a declared field.
type FieldInfo struct{ decl *fieldDecl }

// Name returns the field's name.
func (i FieldInfo) Name() string { return i.decl.name }

// GoResult returns the Go type the field resolves to.
func (i FieldInfo) GoResult() reflect.Type { return i.decl.goResult }

// Meta returns the value attached under key.
func (i FieldInfo) Meta(key string) (any, bool) {
	v, ok := i.decl.meta[key]
	return v, ok
}

func (b *Builder) buildField(parent *typeDecl, decl *fieldDecl) (*graphql.Field, error) {
	at := parent.name + "." + decl.name

	field := decl.built
	if field == nil {
		fieldType, err := b.fieldType(decl, at)
		if err != nil {
			return nil, err
		}
		field = &graphql.Field{
			Type:              fieldType,
			Description:       decl.description,
			DeprecationReason: decl.deprecated,
			ParseArguments:    noArguments,
			Resolve:           decl.resolve,
			ResolveBatch:      decl.resolveBatch,
			Inline:            decl.inline,
		}
		if decl.goArgs != nil {
			if field.Args, field.ParseArguments, field.ArgDescriptions, err = b.buildArguments(decl.goArgs, at); err != nil {
				return nil, err
			}
		}
	}

	for _, p := range b.plugins {
		if wrap, ok := p.(FieldPlugin); ok {
			if err := wrap.Field(b, parent.name, FieldInfo{decl: decl}, field); err != nil {
				return nil, fmt.Errorf("plugin %s: %s: %w", p.PluginName(), at, err)
			}
		}
	}
	return field, nil
}

func (b *Builder) fieldType(decl *fieldDecl, at string) (graphql.Type, error) {
	var fieldType graphql.Type
	var err error
	if decl.typeOf != nil {
		fieldType, err = decl.typeOf(b)
	} else {
		fieldType, err = b.graphQLType(decl.goResult, at)
	}
	if err != nil || decl.nonNull == nil {
		return fieldType, err
	}
	if !*decl.nonNull {
		return unwrapNonNull(fieldType), nil
	}
	if _, ok := fieldType.(*graphql.NonNull); ok {
		return fieldType, nil
	}
	return &graphql.NonNull{Type: fieldType}, nil
}
