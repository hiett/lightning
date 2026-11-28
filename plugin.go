package lightning

import (
	"reflect"
	"sort"

	"github.com/hiett/lightning/graphql"
)

// Plugin extends a Builder. A plugin also implements any of InstallPlugin,
// FieldPlugin, BeforeBuildPlugin and AfterBuildPlugin.
type Plugin interface {
	PluginName() string
}

// InstallPlugin is a plugin with declarations of its own. Install runs in New.
type InstallPlugin interface {
	Plugin
	Install(b *Builder) error
}

// FieldPlugin is a plugin that inspects or wraps every field as it is built.
// A batch field resolves through ResolveBatch rather than Resolve.
type FieldPlugin interface {
	Plugin
	Field(b *Builder, typeName string, info FieldInfo, field *graphql.Field) error
}

// BeforeBuildPlugin is a plugin that declares more once the application's
// declarations are complete.
type BeforeBuildPlugin interface {
	Plugin
	BeforeBuild(b *Builder) error
}

// AfterBuildPlugin is a plugin that inspects or adjusts the finished schema.
type AfterBuildPlugin interface {
	Plugin
	AfterBuild(b *Builder, schema *graphql.Schema) error
}

// Errorf records a problem for Build to report.
func (b *Builder) Errorf(format string, args ...any) {
	b.errorf(format, args...)
}

// Plugins returns the installed plugins.
func (b *Builder) Plugins() []Plugin { return b.plugins }

// RootField adds a prebuilt field to a root type.
func (b *Builder) RootField(op RootOperation, name string, field *graphql.Field) {
	decl := b.root(operation(op)).decl
	decl.fields = append(decl.fields, &fieldDecl{
		name:   name,
		built:  field,
		source: "plugin",
		meta:   map[string]any{},
	})
}

// RootOperation names a root type.
type RootOperation int

// The root types.
const (
	QueryRoot    RootOperation = RootOperation(opQuery)
	MutationRoot RootOperation = RootOperation(opMutation)
)

// DeclaredTypes returns every declared type, in declaration order.
func (b *Builder) DeclaredTypes() []DeclaredType {
	out := make([]DeclaredType, 0, len(b.order))
	for _, decl := range b.order {
		out = append(out, DeclaredType{b: b, decl: decl})
	}
	return out
}

// DeclaredType is a plugin's view of a declared type.
type DeclaredType struct {
	b    *Builder
	decl *typeDecl
}

// Name returns the type's GraphQL name.
func (d DeclaredType) Name() string { return d.decl.name }

// GoType returns the Go type behind the type.
func (d DeclaredType) GoType() reflect.Type { return d.decl.goType }

// IsObject reports whether the type is an object type.
func (d DeclaredType) IsObject() bool { return d.decl.kind == kindObject }

// IsInterface reports whether the type is an interface.
func (d DeclaredType) IsInterface() bool { return d.decl.kind == kindInterface }

// Members returns the members of an interface or union.
func (d DeclaredType) Members() []DeclaredType {
	out := make([]DeclaredType, 0, len(d.decl.members))
	for _, member := range d.decl.members {
		out = append(out, DeclaredType{b: d.b, decl: member})
	}
	return out
}

// HasField reports whether the type has a field named name, declared or from
// its struct.
func (d DeclaredType) HasField(name string) bool {
	return d.b.fieldNames(d.decl)[name]
}

// FieldNames returns the type's field names, sorted.
func (d DeclaredType) FieldNames() []string {
	names := d.b.fieldNames(d.decl)
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Meta returns the value attached under key.
func (d DeclaredType) Meta(key string) (any, bool) {
	v, ok := d.decl.meta[key]
	return v, ok
}

// SetMeta attaches a value for plugins to read.
func (d DeclaredType) SetMeta(key string, value any) {
	if d.decl.meta == nil {
		d.decl.meta = map[string]any{}
	}
	d.decl.meta[key] = value
}

// AddField adds a prebuilt field to the type.
func (d DeclaredType) AddField(name string, field *graphql.Field) {
	d.decl.fields = append(d.decl.fields, &fieldDecl{
		name:   name,
		built:  field,
		source: "plugin",
		meta:   map[string]any{},
	})
}
