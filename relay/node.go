package relay

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
)

// GID is a decoded global identifier of any node type.
type GID struct {
	Type  string
	Local string
}

func (g GID) String() string { return g.Local }

func (r *Relay) nodeInterface(schema *graphql.Schema) *graphql.Interface {
	query, ok := schema.Query.(*graphql.Object)
	if !ok || query.Fields["node"] == nil {
		return nil
	}
	iface, _ := query.Fields["node"].Type.(*graphql.Interface)
	return iface
}

func (r *Relay) addRootFields(b *lightning.Builder) {
	iface := &graphql.Interface{
		Name:          "Node",
		Description:   "An object with a globally unique identifier.",
		Fields:        map[string]*graphql.Field{"id": r.idField(r.nodeFor)},
		PossibleTypes: map[string]*graphql.Object{},
		TypeResolver: func(value any) (string, any, error) {
			if value == nil {
				return "", nil, nil
			}
			node, err := r.nodeFor(value)
			if err != nil {
				return "", nil, err
			}
			return node.name, value, nil
		},
	}

	b.RootField(lightning.QueryRoot, "node", &graphql.Field{
		Type:            iface,
		Description:     "Fetches an object by its global identifier.",
		Args:            map[string]graphql.Type{"id": &graphql.NonNull{Type: idScalar()}},
		ArgDescriptions: map[string]string{"id": "The object's global identifier."},
		ParseArguments:  parseIDs("id", false),
		Resolve: func(ctx context.Context, _, args any) (any, error) {
			values, err := r.load(ctx, args.([]string))
			if err != nil {
				return nil, err
			}
			return values[0], nil
		},
	})

	b.RootField(lightning.QueryRoot, "nodes", &graphql.Field{
		Type:            &graphql.NonNull{Type: &graphql.List{Type: iface}},
		Description:     "Fetches objects by their global identifiers, in the order given.",
		Args:            map[string]graphql.Type{"ids": &graphql.NonNull{Type: &graphql.List{Type: &graphql.NonNull{Type: idScalar()}}}},
		ArgDescriptions: map[string]string{"ids": "The objects' global identifiers."},
		ParseArguments:  parseIDs("ids", true),
		Resolve: func(ctx context.Context, _, args any) (any, error) {
			return r.load(ctx, args.([]string))
		},
	})
}

// load fetches the objects named by global identifiers, one load per type.
func (r *Relay) load(ctx context.Context, globalIDs []string) ([]any, error) {
	type group struct {
		at  []int
		ids []string
	}
	groups := map[*nodeType]*group{}
	for i, globalID := range globalIDs {
		typeName, localID, err := r.decode(globalID)
		if err != nil {
			return nil, err
		}
		node, ok := r.byName[typeName]
		if !ok {
			return nil, graphql.NewClientError("unknown node type %q", typeName)
		}
		if groups[node] == nil {
			groups[node] = &group{}
		}
		groups[node].at = append(groups[node].at, i)
		groups[node].ids = append(groups[node].ids, localID)
	}

	out := make([]any, len(globalIDs))
	for node, g := range groups {
		values, err := node.load(ctx, g.ids)
		if err != nil {
			return nil, err
		}
		for i, at := range g.at {
			out[at] = values[i]
		}
	}
	return out, nil
}

func (r *Relay) nodeFor(value any) (*nodeType, error) {
	goType := reflect.TypeOf(value)
	for goType != nil && goType.Kind() == reflect.Ptr {
		goType = goType.Elem()
	}
	if node, ok := r.nodes[goType]; ok {
		return node, nil
	}
	names := make([]string, 0, len(r.byName))
	for name := range r.byName {
		names = append(names, name)
	}
	slices.Sort(names)
	return nil, fmt.Errorf("%s is not a registered node type; the node types are %v", goType, names)
}

func parseIDs(name string, list bool) func(any) (any, error) {
	return func(raw any) (any, error) {
		args, _ := raw.(map[string]any)
		for arg := range args {
			if arg != name {
				return nil, fmt.Errorf("unknown argument %q", arg)
			}
		}
		value, ok := args[name]
		if !ok || value == nil {
			return nil, fmt.Errorf("%s: required argument missing", name)
		}

		items := []any{value}
		if list {
			if items, ok = value.([]any); !ok {
				return nil, fmt.Errorf("%s: expected a list of IDs", name)
			}
		}
		ids := make([]string, len(items))
		for i, item := range items {
			id, err := asID(item)
			if err != nil {
				return nil, fmt.Errorf("%s: %s", name, err)
			}
			ids[i] = id
		}
		return ids, nil
	}
}

func asID(value any) (string, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case float64:
		if typed != float64(int64(typed)) {
			return "", fmt.Errorf("%v is not a valid ID", typed)
		}
		return strconv.FormatInt(int64(typed), 10), nil
	case int64:
		return strconv.FormatInt(typed, 10), nil
	default:
		return "", fmt.Errorf("%v is not a valid ID", value)
	}
}
