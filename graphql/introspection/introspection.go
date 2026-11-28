// Package introspection answers __schema and __type queries.
package introspection

import (
	"context"
	"sort"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
)

type introspection struct {
	types        map[string]graphql.Type
	query        graphql.Type
	mutation     graphql.Type
	subscription graphql.Type
}

func text(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

type directiveLocation string

type typeKind string

type inputValue struct {
	Name         string
	Description  *string
	Type         typeRef
	DefaultValue *string
}

func (s *introspection) registerInputValue(b *lightning.Builder) {
	lightning.Object[inputValue](b).Name("__InputValue")
}

type enumValue struct {
	Name              string
	Description       *string
	IsDeprecated      bool
	DeprecationReason *string
}

func (s *introspection) registerEnumValue(b *lightning.Builder) {
	lightning.Object[enumValue](b).Name("__EnumValue")
}

type directive struct {
	Name        string
	Description *string
	Locations   []directiveLocation
	Args        []inputValue
}

func (s *introspection) registerDirective(b *lightning.Builder) {
	lightning.Object[directive](b).Name("__Directive")
}

type schema struct {
	Types            []typeRef
	QueryType        typeRef
	MutationType     *typeRef
	SubscriptionType *typeRef
	Directives       []directive
}

func (s *introspection) registerSchema(b *lightning.Builder) {
	lightning.Object[schema](b).Name("__Schema")
}

type typeRef struct {
	Inner graphql.Type `graphql:"-"`
}

var includeDirective = directive{
	Description: text("Directs the executor to include this field or fragment only when the `if` argument is true."),
	Locations: []directiveLocation{
		"FIELD",
		"FRAGMENT_SPREAD",
		"INLINE_FRAGMENT",
	},
	Name: "include",
	Args: []inputValue{
		inputValue{
			Name:        "if",
			Type:        typeRef{Inner: &graphql.NonNull{Type: &graphql.Scalar{Type: "Boolean"}}},
			Description: text("Included when true."),
		},
	},
}

var skipDirective = directive{
	Description: text("Directs the executor to skip this field or fragment only when the `if` argument is true."),
	Locations: []directiveLocation{
		"FIELD",
		"FRAGMENT_SPREAD",
		"INLINE_FRAGMENT",
	},
	Name: "skip",
	Args: []inputValue{
		inputValue{
			Name:        "if",
			Type:        typeRef{Inner: &graphql.NonNull{Type: &graphql.Scalar{Type: "Boolean"}}},
			Description: text("Skipped when true."),
		},
	},
}

var deprecatedDirective = directive{
	Description: text("Marks an element of a GraphQL schema as no longer supported."),
	Locations: []directiveLocation{
		"FIELD_DEFINITION",
		"ENUM_VALUE",
	},
	Name: "deprecated",
	Args: []inputValue{
		{
			Name:        "reason",
			Type:        typeRef{Inner: &graphql.Scalar{Type: "String"}},
			Description: text("Explains why this element was deprecated."),
		},
	},
}

func (s *introspection) registerType(b *lightning.Builder) {
	object := lightning.Object[typeRef](b).Name("__Type")
	object.Attr("kind", func(t *typeRef) typeKind {
		switch t.Inner.(type) {
		case *graphql.Object:
			return "OBJECT"
		case *graphql.Interface:
			return "INTERFACE"
		case *graphql.Union:
			return "UNION"
		case *graphql.Scalar:
			return "SCALAR"
		case *graphql.Enum:
			return "ENUM"
		case *graphql.List:
			return "LIST"
		case *graphql.InputObject:
			return "INPUT_OBJECT"
		case *graphql.NonNull:
			return "NON_NULL"
		default:
			return ""
		}
	})

	object.Attr("name", func(t *typeRef) *string {
		switch t := t.Inner.(type) {
		case *graphql.Object:
			return &t.Name
		case *graphql.Interface:
			return &t.Name
		case *graphql.Union:
			return &t.Name
		case *graphql.Scalar:
			return &t.Type
		case *graphql.Enum:
			return &t.Type
		case *graphql.InputObject:
			return &t.Name
		default:
			return nil
		}
	})

	object.Attr("description", func(t *typeRef) *string {
		switch t := t.Inner.(type) {
		case *graphql.Object:
			return text(t.Description)
		case *graphql.Interface:
			return text(t.Description)
		case *graphql.Union:
			return text(t.Description)
		case *graphql.Scalar:
			return text(t.Description)
		case *graphql.Enum:
			return text(t.Description)
		case *graphql.InputObject:
			return text(t.Description)
		default:
			return nil
		}
	})

	object.Attr("interfaces", func(t *typeRef) *[]typeRef {
		object, ok := t.Inner.(*graphql.Object)
		if !ok {
			return nil
		}
		types := make([]typeRef, 0, len(object.Interfaces))
		for _, iface := range object.Interfaces {
			types = append(types, typeRef{Inner: iface})
		}
		sortTypes(types)
		return &types
	})

	object.Attr("possibleTypes", func(t *typeRef) *[]typeRef {
		var objects map[string]*graphql.Object
		switch t := t.Inner.(type) {
		case *graphql.Union:
			objects = t.Types
		case *graphql.Interface:
			objects = t.PossibleTypes
		default:
			return nil
		}

		types := make([]typeRef, 0, len(objects))
		for _, typ := range objects {
			types = append(types, typeRef{Inner: typ})
		}
		sortTypes(types)
		return &types
	})

	object.Attr("inputFields", func(t *typeRef) *[]inputValue {
		input, ok := t.Inner.(*graphql.InputObject)
		if !ok {
			return nil
		}

		fields := make([]inputValue, 0, len(input.InputFields))
		for name, f := range input.InputFields {
			fields = append(fields, inputValue{
				Name:        name,
				Description: text(input.FieldDescriptions[name]),
				Type:        typeRef{Inner: f},
			})
		}

		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
		return &fields
	})

	object.FieldArgs("fields", func(_ context.Context, t *typeRef, args includeDeprecatedArgs) (*[]field, error) {
		var source map[string]*graphql.Field
		switch t := t.Inner.(type) {
		case *graphql.Object:
			source = t.Fields
		case *graphql.Interface:
			source = t.Fields
		default:
			return nil, nil
		}

		includeDeprecated := args.IncludeDeprecated != nil && *args.IncludeDeprecated

		fields := make([]field, 0, len(source))
		for name, f := range source {
			if f.DeprecationReason != "" && !includeDeprecated {
				continue
			}

			args := make([]inputValue, 0, len(f.Args))
			for argName, a := range f.Args {
				args = append(args, inputValue{
					Name:        argName,
					Description: text(f.ArgDescriptions[argName]),
					Type:        typeRef{Inner: a},
				})
			}
			sort.Slice(args, func(i, j int) bool { return args[i].Name < args[j].Name })

			fields = append(fields, field{
				Name:              name,
				Description:       text(f.Description),
				Type:              typeRef{Inner: f.Type},
				Args:              args,
				IsDeprecated:      f.DeprecationReason != "",
				DeprecationReason: text(f.DeprecationReason),
			})
		}
		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })

		return &fields, nil
	})

	object.Attr("ofType", func(t *typeRef) *typeRef {
		switch t := t.Inner.(type) {
		case *graphql.List:
			return &typeRef{Inner: t.Type}
		case *graphql.NonNull:
			return &typeRef{Inner: t.Type}
		default:
			return nil
		}
	})

	object.FieldArgs("enumValues", func(_ context.Context, t *typeRef, args includeDeprecatedArgs) (*[]enumValue, error) {
		enum, ok := t.Inner.(*graphql.Enum)
		if !ok {
			return nil, nil
		}

		includeDeprecated := args.IncludeDeprecated != nil && *args.IncludeDeprecated

		enumVals := make([]enumValue, 0, len(enum.Values))
		for _, name := range enum.Values {
			reason := enum.DeprecationReasons[name]
			if reason != "" && !includeDeprecated {
				continue
			}
			enumVals = append(enumVals, enumValue{
				Name:              name,
				Description:       text(enum.Descriptions[name]),
				IsDeprecated:      reason != "",
				DeprecationReason: text(reason),
			})
		}
		sort.Slice(enumVals, func(i, j int) bool { return enumVals[i].Name < enumVals[j].Name })
		return &enumVals, nil
	})
}

func sortTypes(types []typeRef) {
	sort.Slice(types, func(i, j int) bool { return types[i].Inner.String() < types[j].Inner.String() })
}

type includeDeprecatedArgs struct {
	IncludeDeprecated *bool
}

type field struct {
	Name              string
	Description       *string
	Args              []inputValue
	Type              typeRef
	IsDeprecated      bool
	DeprecationReason *string
}

func (s *introspection) registerField(b *lightning.Builder) {
	lightning.Object[field](b).Name("__Field")
}

func collectTypes(typ graphql.Type, types map[string]graphql.Type) {
	switch typ := typ.(type) {
	case *graphql.Object:
		if _, ok := types[typ.Name]; ok {
			return
		}
		types[typ.Name] = typ

		for _, field := range typ.Fields {
			collectTypes(field.Type, types)

			for _, arg := range field.Args {
				collectTypes(arg, types)
			}
		}

	case *graphql.Interface:
		if _, ok := types[typ.Name]; ok {
			return
		}
		types[typ.Name] = typ

		for _, field := range typ.Fields {
			collectTypes(field.Type, types)

			for _, arg := range field.Args {
				collectTypes(arg, types)
			}
		}
		for _, possible := range typ.PossibleTypes {
			collectTypes(possible, types)
		}

	case *graphql.Union:
		if _, ok := types[typ.Name]; ok {
			return
		}
		types[typ.Name] = typ
		for _, graphqlTyp := range typ.Types {
			collectTypes(graphqlTyp, types)
		}

	case *graphql.List:
		collectTypes(typ.Type, types)

	case *graphql.Scalar:
		if _, ok := types[typ.Type]; ok {
			return
		}
		types[typ.Type] = typ

	case *graphql.Enum:
		if _, ok := types[typ.Type]; ok {
			return
		}
		types[typ.Type] = typ

	case *graphql.InputObject:
		if _, ok := types[typ.Name]; ok {
			return
		}
		types[typ.Name] = typ

		for _, field := range typ.InputFields {
			collectTypes(field, types)
		}

	case *graphql.NonNull:
		collectTypes(typ.Type, types)
	}
}

func (s *introspection) registerQuery(b *lightning.Builder) {
	object := b.Query()

	object.Attr("__schema", func(_ *lightning.Root) *schema {
		var types []typeRef

		for _, typ := range s.types {
			types = append(types, typeRef{Inner: typ})
		}
		sort.Slice(types, func(i, j int) bool { return types[i].Inner.String() < types[j].Inner.String() })

		schema := &schema{
			Types:        types,
			QueryType:    typeRef{Inner: s.query},
			MutationType: &typeRef{Inner: s.mutation},
			Directives: []directive{
				includeDirective,
				skipDirective,
				deprecatedDirective,
			},
		}
		if s.subscription != nil {
			schema.SubscriptionType = &typeRef{Inner: s.subscription}
		}
		return schema
	})

	object.FieldArgs("__type", func(_ context.Context, _ *lightning.Root, args typeArgs) (*typeRef, error) {
		if typ, ok := s.types[args.Name]; ok {
			return &typeRef{Inner: typ}, nil
		}
		return nil, nil
	})
}

func (s *introspection) registerMutation(b *lightning.Builder) {}

type typeArgs struct {
	Name string
}

func (s *introspection) schema() *graphql.Schema {
	b := lightning.New()
	s.registerDirective(b)
	s.registerEnumValue(b)
	s.registerField(b)
	s.registerInputValue(b)
	s.registerMutation(b)
	s.registerQuery(b)
	s.registerSchema(b)
	s.registerType(b)

	return b.MustBuild()
}

func bareSchema(schema *graphql.Schema) *graphql.Schema {
	types := make(map[string]graphql.Type)
	collectTypes(schema.Query, types)
	collectTypes(schema.Mutation, types)
	collectTypes(schema.Subscription, types)
	is := &introspection{
		types:        types,
		query:        schema.Query,
		mutation:     schema.Mutation,
		subscription: schema.Subscription,
	}
	return is.schema()
}

// Enable adds __schema and __type to the schema's query root, which GraphiQL
// and other schema-aware clients read.
func Enable(schema *graphql.Schema) {
	isSchema := bareSchema(schema)
	query := schema.Query.(*graphql.Object)

	isQuery := isSchema.Query.(*graphql.Object)
	for k, v := range query.Fields {
		isQuery.Fields[k] = v
	}

	schema.Query = isQuery
}
