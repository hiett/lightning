package graphql

import (
	"fmt"
	"strconv"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

// query is one operation of a parsed document, with variables substituted.
type query struct {
	Name         string
	Kind         string
	SelectionSet *selectionSet
}

type selectionSet struct {
	Selections []*selection
	Fragments  []*fragment
}

type selection struct {
	Name         string
	Alias        string
	Args         any
	UnparsedArgs map[string]any
	SelectionSet *selectionSet
	Directives   []*directive

	parsed     bool
	argsByType map[string]any
}

// setArgsFor records arguments parsed for one object type. A selection on an
// interface is parsed once per implementation, since each has its own Go
// argument struct.
func (s *selection) setArgsFor(typeName string, args any) {
	if s.argsByType == nil {
		s.argsByType = map[string]any{}
	}
	s.argsByType[typeName] = args
}

func (s *selection) argsFor(typeName string) any {
	if args, ok := s.argsByType[typeName]; ok {
		return args
	}
	return s.Args
}

type fragment struct {
	On           string
	SelectionSet *selectionSet
	Directives   []*directive
}

type directive struct {
	Name string
	Args map[string]any
}

// parse parses a document without validating it against a schema.
func parse(source string, vars map[string]any) (*query, error) {
	return parseOperation(source, vars, "")
}

func parseOperation(source string, vars map[string]any, operationName string) (*query, error) {
	document, err := parser.ParseQuery(&ast.Source{Input: source})
	if err != nil {
		return nil, NewClientError("%s", err.Error())
	}
	return convert(document, vars, operationName)
}

func mustParse(source string, vars map[string]any) *query {
	q, err := parse(source, vars)
	if err != nil {
		panic(err)
	}
	return q
}

// convert turns a document's chosen operation into a query.
func convert(document *ast.QueryDocument, vars map[string]any, operationName string) (*query, error) {
	operation, err := selectOperation(document, operationName)
	if err != nil {
		return nil, err
	}
	vars, err = withDefaults(operation, vars)
	if err != nil {
		return nil, err
	}

	c := &converter{document: document, vars: vars, fragments: map[string]*selectionSet{}}
	set, err := c.selectionSet(operation.SelectionSet)
	if err != nil {
		return nil, err
	}
	return &query{Name: operation.Name, Kind: string(operation.Operation), SelectionSet: set}, nil
}

func selectOperation(document *ast.QueryDocument, name string) (*ast.OperationDefinition, error) {
	switch {
	case len(document.Operations) == 0:
		return nil, NewClientError("must have a single query")
	case name == "" && len(document.Operations) > 1:
		return nil, NewClientError("must provide operation name if query contains multiple operations")
	case name == "":
		return document.Operations[0], nil
	}
	if operation := document.Operations.ForName(name); operation != nil {
		return operation, nil
	}
	return nil, NewClientError("unknown operation name: %s", name)
}

func withDefaults(operation *ast.OperationDefinition, vars map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(vars))
	for k, v := range vars {
		out[k] = v
	}
	for _, definition := range operation.VariableDefinitions {
		if _, provided := vars[definition.Variable]; provided || definition.DefaultValue == nil {
			continue
		}
		value, err := toJSON(definition.DefaultValue, nil)
		if err != nil {
			return nil, NewClientError("bad default value for $%s: %s", definition.Variable, err)
		}
		out[definition.Variable] = value
	}
	return out, nil
}

type converter struct {
	document  *ast.QueryDocument
	vars      map[string]any
	fragments map[string]*selectionSet
}

func (c *converter) selectionSet(input ast.SelectionSet) (*selectionSet, error) {
	if input == nil {
		return nil, nil
	}
	set := &selectionSet{}
	for _, node := range input {
		switch node := node.(type) {
		case *ast.Field:
			field, err := c.field(node)
			if err != nil {
				return nil, err
			}
			set.Selections = append(set.Selections, field)

		case *ast.FragmentSpread:
			definition := c.document.Fragments.ForName(node.Name)
			if definition == nil {
				return nil, NewClientError("unknown fragment %q", node.Name)
			}
			inner, err := c.fragment(definition)
			if err != nil {
				return nil, err
			}
			directives, err := c.directives(node.Directives)
			if err != nil {
				return nil, err
			}
			set.Fragments = append(set.Fragments, &fragment{On: definition.TypeCondition, SelectionSet: inner, Directives: directives})

		case *ast.InlineFragment:
			inner, err := c.selectionSet(node.SelectionSet)
			if err != nil {
				return nil, err
			}
			directives, err := c.directives(node.Directives)
			if err != nil {
				return nil, err
			}
			set.Fragments = append(set.Fragments, &fragment{On: node.TypeCondition, SelectionSet: inner, Directives: directives})
		}
	}
	return set, nil
}

func (c *converter) field(node *ast.Field) (*selection, error) {
	args, err := c.arguments(node.Arguments)
	if err != nil {
		return nil, err
	}
	directives, err := c.directives(node.Directives)
	if err != nil {
		return nil, err
	}
	inner, err := c.selectionSet(node.SelectionSet)
	if err != nil {
		return nil, err
	}
	alias := node.Alias
	if alias == "" {
		alias = node.Name
	}
	return &selection{Name: node.Name, Alias: alias, UnparsedArgs: args, SelectionSet: inner, Directives: directives}, nil
}

// fragment converts a named fragment once, so every spread of it shares one
// selection set.
func (c *converter) fragment(definition *ast.FragmentDefinition) (*selectionSet, error) {
	if set, ok := c.fragments[definition.Name]; ok {
		return set, nil
	}
	set := &selectionSet{}
	c.fragments[definition.Name] = set
	converted, err := c.selectionSet(definition.SelectionSet)
	if err != nil {
		return nil, err
	}
	if converted != nil {
		*set = *converted
	}
	return set, nil
}

func (c *converter) directives(input ast.DirectiveList) ([]*directive, error) {
	var out []*directive
	for _, d := range input {
		args, err := c.arguments(d.Arguments)
		if err != nil {
			return nil, err
		}
		out = append(out, &directive{Name: d.Name, Args: args})
	}
	return out, nil
}

func (c *converter) arguments(input ast.ArgumentList) (map[string]any, error) {
	args := make(map[string]any, len(input))
	for _, arg := range input {
		value, err := toJSON(arg.Value, c.vars)
		if err != nil {
			return nil, err
		}
		args[arg.Name] = value
	}
	return args, nil
}

// toJSON converts a literal to the value encoding/json would have decoded.
func toJSON(value *ast.Value, vars map[string]any) (any, error) {
	if value == nil {
		return nil, nil
	}
	switch value.Kind {
	case ast.IntValue:
		v, err := strconv.ParseInt(value.Raw, 10, 64)
		if err != nil {
			return nil, NewClientError("bad int arg: %s", err)
		}
		if f := float64(v); int64(f) == v {
			return f, nil
		}
		return v, nil
	case ast.FloatValue:
		v, err := strconv.ParseFloat(value.Raw, 64)
		if err != nil {
			return nil, NewClientError("bad float arg: %s", err)
		}
		return v, nil
	case ast.StringValue, ast.BlockValue, ast.EnumValue:
		return value.Raw, nil
	case ast.BooleanValue:
		return value.Raw == "true", nil
	case ast.NullValue:
		return nil, nil
	case ast.Variable:
		return vars[value.Raw], nil
	case ast.ObjectValue:
		object := make(map[string]any, len(value.Children))
		for _, child := range value.Children {
			v, err := toJSON(child.Value, vars)
			if err != nil {
				return nil, err
			}
			object[child.Name] = v
		}
		return object, nil
	case ast.ListValue:
		list := make([]any, 0, len(value.Children))
		for _, child := range value.Children {
			v, err := toJSON(child.Value, vars)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	default:
		return nil, NewClientError("unsupported value type: %v", value.Kind)
	}
}

// flatten merges a selection set's fields by alias, following the fragments
// that apply to typ and dropping anything @skip or @include excludes. A nil
// typ keeps every fragment.
func flatten(set *selectionSet, typ *Object) ([]*selection, error) {
	var order []string
	grouped := map[string][]*selection{}
	visited := map[*selectionSet]bool{}

	var visit func(*selectionSet) error
	visit = func(set *selectionSet) error {
		if visited[set] {
			return nil
		}
		visited[set] = true
		for _, s := range set.Selections {
			ok, err := included(s.Directives)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if _, seen := grouped[s.Alias]; !seen {
				order = append(order, s.Alias)
			}
			grouped[s.Alias] = append(grouped[s.Alias], s)
		}
		for _, f := range set.Fragments {
			ok, err := included(f.Directives)
			if err != nil {
				return err
			}
			if !ok || !fragmentApplies(f.On, typ) {
				continue
			}
			if err := visit(f.SelectionSet); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(set); err != nil {
		return nil, err
	}

	flattened := make([]*selection, 0, len(order))
	for _, alias := range order {
		selections := grouped[alias]
		first := selections[0]
		if len(selections) == 1 || first.SelectionSet == nil {
			flattened = append(flattened, first)
			continue
		}
		merged := *first
		merged.SelectionSet = &selectionSet{}
		for _, s := range selections {
			if s.SelectionSet != nil {
				merged.SelectionSet.Selections = append(merged.SelectionSet.Selections, s.SelectionSet.Selections...)
				merged.SelectionSet.Fragments = append(merged.SelectionSet.Fragments, s.SelectionSet.Fragments...)
			}
		}
		flattened = append(flattened, &merged)
	}
	return flattened, nil
}

func flattenAll(set *selectionSet) ([]*selection, error) {
	return flatten(set, nil)
}

// included applies @skip and @include.
func included(directives []*directive) (bool, error) {
	for _, d := range directives {
		if d.Name != "skip" && d.Name != "include" {
			continue
		}
		value, ok := d.Args["if"].(bool)
		if !ok {
			return false, NewClientError("@%s needs a boolean if argument, got %v", d.Name, fmt.Sprint(d.Args["if"]))
		}
		if value == (d.Name == "skip") {
			return false, nil
		}
	}
	return true, nil
}
