package lightning

import (
	"context"
	"fmt"
	"reflect"

	"github.com/hiett/lightning/graphql"
)

// Type is a declared GraphQL object type backed by the Go type T.
type Type[T any] struct {
	b    *Builder
	decl *typeDecl
}

// Object declares the struct T as a GraphQL object type. Its exported fields
// become GraphQL fields.
//
//	type Task struct {
//	    lightning.Meta `graphql:"Task" description:"A unit of work."`
//
//	    Title string `description:"What needs doing."`
//	}
//
//	task := lightning.Object[Task](b)
func Object[T any](b *Builder) *Type[T] {
	goType := reflect.TypeFor[T]()
	if goType.Kind() == reflect.Ptr {
		goType = goType.Elem()
	}
	if goType.Kind() != reflect.Struct {
		b.errorf("lightning.Object: %s is not a struct; an object type is backed by a struct", typeName(goType))
		return &Type[T]{b: b, decl: &typeDecl{name: typeName(goType), goType: goType}}
	}

	decl := b.declare(goType, kindObject)
	decl.exposeAll = true
	return &Type[T]{b: b, decl: decl}
}

func (b *Builder) declare(goType reflect.Type, kind declKind) *typeDecl {
	if existing, ok := b.decls[goType]; ok {
		if existing.kind != kind {
			b.errorf("%s is declared as %s and again as %s", typeName(goType), existing.kind, kind)
		}
		return existing
	}

	docs := readTypeDocs(goType)
	name := docs.name
	if name == "" {
		name = goType.Name()
	}
	if name == "" {
		b.errorf("lightning: an anonymous type cannot be declared; give %s a name", goType.String())
		name = "Anonymous"
	}

	decl := &typeDecl{
		name:        name,
		description: docs.description,
		kind:        kind,
		goType:      goType,
		hidden:      map[string]bool{},
	}
	b.decls[goType] = decl
	b.order = append(b.order, decl)
	return decl
}

// Describe documents the type.
func (t *Type[T]) Describe(description string) *Type[T] {
	t.decl.description = description
	return t
}

// Name sets the type's GraphQL name.
func (t *Type[T]) Name(name string) *Type[T] {
	t.decl.name = name
	return t
}

// Hide leaves the named struct fields out of the schema, like `graphql:"-"`.
func (t *Type[T]) Hide(goFieldNames ...string) *Type[T] {
	goType := t.decl.goType
	for _, name := range goFieldNames {
		if goType != nil && goType.Kind() == reflect.Struct {
			if _, ok := goType.FieldByName(name); !ok {
				t.b.errorf("%s has no field named %s to hide", t.decl.name, name)
				continue
			}
		}
		t.decl.hidden[name] = true
	}
	return t
}

// Fields returns the fields declared on the type.
func (t *Type[T]) Fields() []FieldInfo {
	out := make([]FieldInfo, 0, len(t.decl.fields))
	for _, f := range t.decl.fields {
		out = append(out, FieldInfo{decl: f})
	}
	return out
}

// GraphQLName returns the type's GraphQL name.
func (t *Type[T]) GraphQLName() string { return t.decl.name }

// Query returns the query root type.
func (b *Builder) Query() *Type[Root] { return b.root(opQuery) }

// Mutation returns the mutation root type.
func (b *Builder) Mutation() *Type[Root] { return b.root(opMutation) }

// queryRoot and mutationRoot give each root its own declaration.
type queryRoot struct{ Root }
type mutationRoot struct{ Root }

func (b *Builder) root(op operation) *Type[Root] {
	if decl, ok := b.roots[op]; ok {
		return &Type[Root]{b: b, decl: decl}
	}

	goType := reflect.TypeFor[queryRoot]()
	if op == opMutation {
		goType = reflect.TypeFor[mutationRoot]()
	}

	decl := b.declare(goType, kindObject)
	decl.name = op.String()
	decl.exposeAll = false
	b.roots[op] = decl
	return &Type[Root]{b: b, decl: decl}
}

func (b *Builder) buildDecl(decl *typeDecl) (graphql.Type, error) {
	if built, ok := b.built[decl]; ok {
		return built, nil
	}
	if decl.building {
		return nil, fmt.Errorf("%s contains itself; break the cycle with a pointer or a slice", decl.name)
	}
	decl.building = true
	defer func() { decl.building = false }()

	switch decl.kind {
	case kindObject:
		return b.buildObject(decl)
	case kindInterface:
		return b.buildInterface(decl)
	case kindUnion:
		return b.buildUnion(decl)
	case kindEnum:
		return b.buildEnum(decl)
	case kindInput:
		return b.buildInput(decl)
	default:
		return nil, fmt.Errorf("%s has an unknown kind", decl.name)
	}
}

func (b *Builder) buildObject(decl *typeDecl) (graphql.Type, error) {
	object := &graphql.Object{
		Name:        decl.name,
		Description: decl.description,
		Fields:      map[string]*graphql.Field{},
		Interfaces:  map[string]*graphql.Interface{},
	}
	// Cached before its fields are built, so a field can refer back to it.
	b.built[decl] = object

	fields := decl.fields
	if decl.exposeAll {
		exposed, err := b.structFields(decl, decl.goType, nil)
		if err != nil {
			return nil, err
		}
		fields = append(exposed, fields...)
	}

	for _, field := range fields {
		if err := checkFieldName(decl.name, field.name); err != nil {
			return nil, err
		}
		built, err := b.buildField(decl, field)
		if err != nil {
			return nil, err
		}
		if _, taken := object.Fields[field.name]; taken {
			return nil, fmt.Errorf("%s declares the field %s twice", decl.name, field.name)
		}
		object.Fields[field.name] = built
	}

	if len(object.Fields) == 0 {
		return nil, fmt.Errorf("%s has no fields; a GraphQL type needs at least one", decl.name)
	}

	return object, nil
}

// structFields declares goType's exported fields; at is its path in decl's struct.
func (b *Builder) structFields(decl *typeDecl, goType reflect.Type, at []int) ([]*fieldDecl, error) {
	var out []*fieldDecl

	for i := 0; i < goType.NumField(); i++ {
		field := goType.Field(i)

		if isMeta(field) {
			continue
		}
		if field.PkgPath != "" {
			continue
		}
		if decl.hidden[field.Name] {
			continue
		}

		docs := readFieldDocs(field)
		if docs.skip {
			continue
		}

		path := append(append([]int(nil), at...), i)

		_, named := field.Tag.Lookup("graphql")
		if field.Anonymous && field.Type.Kind() == reflect.Struct && !named {
			inner := b.declare(field.Type, kindObject)
			inner.exposeAll = true
			promoted, err := b.structFields(decl, inner.goType, path)
			if err != nil {
				return nil, err
			}
			out = append(out, promoted...)
			continue
		}

		out = append(out, &fieldDecl{
			name:        docs.name,
			description: docs.description,
			deprecated:  docs.deprecated,
			goResult:    field.Type,
			source:      fmt.Sprintf("%s.%s", typeName(goType), field.Name),
			meta:        map[string]any{},
			inline:      true,
			resolve: func(ctx context.Context, source, _ any) (any, error) {
				value := reflect.ValueOf(source)
				for value.Kind() == reflect.Ptr {
					if value.IsNil() {
						return nil, nil
					}
					value = value.Elem()
				}
				return value.FieldByIndex(path).Interface(), nil
			},
		})
	}

	return out, nil
}

func (b *Builder) fieldNames(decl *typeDecl) map[string]bool {
	names := make(map[string]bool, len(decl.fields))
	for _, field := range decl.fields {
		names[field.name] = true
	}
	if decl.exposeAll && decl.goType != nil && decl.goType.Kind() == reflect.Struct {
		exposed, err := b.structFields(decl, decl.goType, nil)
		if err != nil {
			return names
		}
		for _, field := range exposed {
			names[field.name] = true
		}
	}
	return names
}

var executorFieldNames = map[string]string{
	"__typename": "the executor answers it with the concrete type's name",
}

func checkFieldName(typeName, fieldName string) error {
	if why, reserved := executorFieldNames[fieldName]; reserved {
		return fmt.Errorf("%s declares the field %s, which is reserved: %s", typeName, fieldName, why)
	}
	return nil
}

func noArguments(args any) (any, error) {
	if m, ok := args.(map[string]any); ok && len(m) > 0 {
		names := sortedFieldNames(m)
		return nil, fmt.Errorf("no arguments expected, got %v", names)
	}
	return nil, nil
}
