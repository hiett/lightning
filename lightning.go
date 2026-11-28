// Package lightning builds GraphQL schemas from Go types.
//
//	type Task struct {
//	    lightning.Meta `graphql:"Task" description:"A unit of work."`
//
//	    Title string `description:"What needs doing."`
//	    Done  bool   `description:"Whether it has been done."`
//	}
//
//	b := lightning.New()
//	lightning.Object[Task](b).Field("owner", store.Owner)
//	b.Query().Field("tasks", store.Tasks)
//	schema := b.MustBuild()
//
// A field's GraphQL type comes from its Go type. Pointers and interfaces are
// nullable:
//
//	string     String!
//	*string    String
//	[]*Task    [Task]!
//	*[]string  [String!]
package lightning

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/hiett/lightning/graphql"
)

// Builder collects type declarations and builds them into a schema.
type Builder struct {
	decls map[reflect.Type]*typeDecl
	order []*typeDecl
	built map[*typeDecl]graphql.Type
	roots map[operation]*typeDecl

	scalars      map[reflect.Type]*scalarBinding
	scalarShapes []func(reflect.Type) *ScalarBinding

	plugins []Plugin
	errs    []error
}

type operation int

const (
	opQuery operation = iota
	opMutation
)

func (o operation) String() string {
	if o == opQuery {
		return "Query"
	}
	return "Mutation"
}

// Root is the parent of a Query or Mutation field.
type Root struct{}

// New returns a Builder with the given plugins installed.
func New(plugins ...Plugin) *Builder {
	b := &Builder{
		decls:   map[reflect.Type]*typeDecl{},
		built:   map[*typeDecl]graphql.Type{},
		roots:   map[operation]*typeDecl{},
		plugins: plugins,
	}
	for _, p := range plugins {
		if p == nil {
			b.errorf("a nil plugin was installed")
			continue
		}
		if install, ok := p.(InstallPlugin); ok {
			if err := install.Install(b); err != nil {
				b.errorf("installing plugin %s: %s", p.PluginName(), err)
			}
		}
	}
	return b
}

func (b *Builder) errorf(format string, args ...any) {
	b.errs = append(b.errs, fmt.Errorf(format, args...))
}

func (b *Builder) declFor(goType reflect.Type) *typeDecl {
	return b.decls[goType]
}

type declKind int

const (
	kindObject declKind = iota
	kindInterface
	kindUnion
	kindEnum
	kindInput
)

func (k declKind) String() string {
	switch k {
	case kindObject:
		return "object"
	case kindInterface:
		return "interface"
	case kindUnion:
		return "union"
	case kindEnum:
		return "enum"
	default:
		return "input"
	}
}

type typeDecl struct {
	name        string
	description string
	kind        declKind
	goType      reflect.Type
	fields      []*fieldDecl

	exposeAll bool
	hidden    map[string]bool
	members   []*typeDecl

	enumValues   []enumValue
	enumGoValues map[string]reflect.Value

	building bool
	meta     map[string]any
}

type enumValue struct {
	name        string
	description string
	deprecated  string
	value       reflect.Value
}

type fieldDecl struct {
	name        string
	description string
	deprecated  string
	source      string
	meta        map[string]any

	goResult reflect.Type
	goArgs   reflect.Type
	typeOf   func(*Builder) (graphql.Type, error)
	nonNull  *bool

	resolve      graphql.Resolver
	resolveBatch graphql.BatchResolver
	inline       bool

	built *graphql.Field
}

// Build builds the schema, reporting every problem it finds at once.
func (b *Builder) Build() (*graphql.Schema, error) {
	if len(b.errs) > 0 {
		return nil, b.combinedError()
	}

	for _, p := range b.plugins {
		if before, ok := p.(BeforeBuildPlugin); ok {
			if err := before.BeforeBuild(b); err != nil {
				b.errorf("plugin %s: %s", p.PluginName(), err)
			}
		}
	}
	if len(b.errs) > 0 {
		return nil, b.combinedError()
	}

	if err := b.checkNames(); err != nil {
		return nil, err
	}

	for _, decl := range b.order {
		if _, err := b.buildDecl(decl); err != nil {
			b.errs = append(b.errs, err)
		}
	}
	if len(b.errs) > 0 {
		return nil, b.combinedError()
	}

	if err := b.wireAbstractTypes(); err != nil {
		return nil, err
	}

	schema := &graphql.Schema{}
	for op, decl := range map[operation]*typeDecl{
		opQuery:    b.roots[opQuery],
		opMutation: b.roots[opMutation],
	} {
		if decl == nil {
			continue
		}
		built, err := b.buildDecl(decl)
		if err != nil {
			return nil, err
		}
		object, ok := unwrapNonNull(built).(*graphql.Object)
		if !ok {
			return nil, fmt.Errorf("the %s root must be an object", op)
		}
		switch op {
		case opQuery:
			schema.Query = object
		case opMutation:
			schema.Mutation = object
		}
	}

	if schema.Query == nil {
		return nil, errors.New("a schema needs a Query root; declare a field with b.Query()")
	}
	// The runtime expects a Mutation object, even an empty one.
	if schema.Mutation == nil {
		schema.Mutation = &graphql.Object{Name: "Mutation", Fields: map[string]*graphql.Field{}}
	}

	for _, p := range b.plugins {
		if after, ok := p.(AfterBuildPlugin); ok {
			if err := after.AfterBuild(b, schema); err != nil {
				return nil, fmt.Errorf("plugin %s: %w", p.PluginName(), err)
			}
		}
	}
	if len(b.errs) > 0 {
		return nil, b.combinedError()
	}

	return schema, nil
}

// MustBuild is Build, panicking on failure.
func (b *Builder) MustBuild() *graphql.Schema {
	schema, err := b.Build()
	if err != nil {
		panic(err)
	}
	return schema
}

func (b *Builder) combinedError() error {
	if len(b.errs) == 1 {
		return b.errs[0]
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%d problems with this schema:", len(b.errs))
	for _, err := range b.errs {
		out.WriteString("\n  - ")
		out.WriteString(err.Error())
	}
	return errors.New(out.String())
}

func (b *Builder) checkNames() error {
	seen := map[string]*typeDecl{}
	for _, decl := range b.order {
		if other, ok := seen[decl.name]; ok {
			b.errorf("two types are both named %s: %s and %s", decl.name, typeName(other.goType), typeName(decl.goType))
			continue
		}
		seen[decl.name] = decl
	}
	if len(b.errs) > 0 {
		return b.combinedError()
	}
	return nil
}

func unwrapNonNull(t graphql.Type) graphql.Type {
	if nn, ok := t.(*graphql.NonNull); ok {
		return nn.Type
	}
	return t
}

func sortedFieldNames[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
