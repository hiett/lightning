package relay

import (
	"context"
	"encoding/base64"
	"fmt"
	"reflect"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
)

// Page is the slice of a list a client asked for. Cursors are base64 of an
// item's local identifier, so they stay valid as the list changes.
type Page struct {
	First  *int32
	Last   *int32
	After  *string
	Before *string
}

// Limit returns how many items the page holds, capped at max.
func (p Page) Limit(max int32) int32 {
	switch {
	case p.First != nil && *p.First < max:
		return *p.First
	case p.Last != nil && *p.Last < max:
		return *p.Last
	default:
		return max
	}
}

func (p Page) check() error {
	if p.First != nil && *p.First < 0 {
		return graphql.NewClientError("first must not be negative, but it is %d", *p.First)
	}
	if p.Last != nil && *p.Last < 0 {
		return graphql.NewClientError("last must not be negative, but it is %d", *p.Last)
	}
	return nil
}

// PageResult describes a page a resolver cut itself.
type PageResult struct {
	TotalCount      int64
	HasNextPage     bool
	HasPreviousPage bool
}

// Connection declares a connection over T. The resolver returns the whole
// list and the plugin pages it. T must be a registered node.
func Connection[P, T any](parent *lightning.Type[P], name string, resolve func(ctx context.Context, p *P, page Page) ([]T, error)) *lightning.Field {
	return connection(parent, name, func(ctx context.Context, p *P, page Page, _ struct{}) ([]T, *PageResult, error) {
		items, err := resolve(ctx, p, page)
		return items, nil, err
	})
}

// ConnectionArgs is Connection with arguments of its own alongside the
// pagination ones.
func ConnectionArgs[P, T, A any](parent *lightning.Type[P], name string, resolve func(ctx context.Context, p *P, page Page, args A) ([]T, error)) *lightning.Field {
	return connection(parent, name, func(ctx context.Context, p *P, page Page, args A) ([]T, *PageResult, error) {
		items, err := resolve(ctx, p, page, args)
		return items, nil, err
	})
}

// ManualConnection declares a connection whose resolver returns exactly the
// items in the page, for a list paged by the database.
func ManualConnection[P, T any](parent *lightning.Type[P], name string, resolve func(ctx context.Context, p *P, page Page) ([]T, PageResult, error)) *lightning.Field {
	return connection(parent, name, func(ctx context.Context, p *P, page Page, _ struct{}) ([]T, *PageResult, error) {
		items, result, err := resolve(ctx, p, page)
		return items, &result, err
	})
}

// ManualConnectionArgs is ManualConnection with arguments of its own.
func ManualConnectionArgs[P, T, A any](parent *lightning.Type[P], name string, resolve func(ctx context.Context, p *P, page Page, args A) ([]T, PageResult, error)) *lightning.Field {
	return connection(parent, name, func(ctx context.Context, p *P, page Page, args A) ([]T, *PageResult, error) {
		items, result, err := resolve(ctx, p, page, args)
		return items, &result, err
	})
}

func connection[P, T, A any](parent *lightning.Type[P], name string, resolve func(ctx context.Context, p *P, page Page, args A) ([]T, *PageResult, error)) *lightning.Field {
	b := parent.Builder()

	r, err := find(b)
	if err != nil {
		b.Errorf("relay.Connection: %s: %s", name, err)
		return parent.Placeholder(name)
	}
	argsType, err := connectionArgs[A](name)
	if err != nil {
		b.Errorf("relay.Connection: %s", err)
		return parent.Placeholder(name)
	}

	elemType := reflect.TypeFor[T]()
	for elemType.Kind() == reflect.Ptr {
		elemType = elemType.Elem()
	}

	return parent.RawFieldArgs(name, argsType, func(ctx context.Context, source, rawArgs any, _ *graphql.SelectionSet) (any, error) {
		page, extra, err := splitArgs[A](rawArgs)
		if err != nil {
			return nil, err
		}
		p, ok := lightning.SourceAs[P](source)
		if !ok {
			return nil, nil
		}
		items, result, err := resolve(ctx, p, page, extra)
		if err != nil {
			return nil, err
		}
		return r.paginate(ctx, elemType, items, page, result)
	}, func(b *lightning.Builder) (graphql.Type, error) {
		return r.connectionType(b, elemType)
	})
}

type edge struct {
	node   any
	cursor string
}

type connectionValue struct {
	totalCount      int64
	edges           []edge
	hasNextPage     bool
	hasPreviousPage bool
}

func (r *Relay) paginate(ctx context.Context, elemType reflect.Type, items any, page Page, manual *PageResult) (*connectionValue, error) {
	edges, err := r.edgesOf(ctx, elemType, items)
	if err != nil {
		return nil, err
	}

	if manual != nil {
		return &connectionValue{
			totalCount:      manual.TotalCount,
			edges:           edges,
			hasNextPage:     manual.HasNextPage,
			hasPreviousPage: manual.HasPreviousPage,
		}, nil
	}

	total := int64(len(edges))
	edges, hasPrevious, hasNext := applyCursors(edges, page)

	limit := int(page.Limit(r.maxPageSize))
	if page.Last != nil && page.First == nil {
		if len(edges) > limit {
			edges = edges[len(edges)-limit:]
			hasPrevious = true
		}
	} else if len(edges) > limit {
		edges = edges[:limit]
		hasNext = true
	}

	return &connectionValue{
		totalCount:      total,
		edges:           edges,
		hasNextPage:     hasNext,
		hasPreviousPage: hasPrevious,
	}, nil
}

func (r *Relay) edgesOf(ctx context.Context, elemType reflect.Type, items any) ([]edge, error) {
	node, ok := r.nodes[elemType]
	if !ok {
		return nil, fmt.Errorf("a connection over %s needs it to be a node; register it with relay.Node", elemType)
	}

	list := reflect.ValueOf(items)
	edges := make([]edge, 0, list.Len())
	for i := range list.Len() {
		value := list.Index(i).Interface()
		localID, err := node.localID(ctx, value)
		if err != nil {
			return nil, err
		}
		edges = append(edges, edge{node: value, cursor: base64.StdEncoding.EncodeToString([]byte(localID))})
	}
	return edges, nil
}

func applyCursors(edges []edge, page Page) (_ []edge, hasPrevious, hasNext bool) {
	if page.After != nil {
		if i := indexOfCursor(edges, *page.After); i >= 0 {
			edges = edges[i+1:]
			hasPrevious = true
		}
	}
	if page.Before != nil {
		if i := indexOfCursor(edges, *page.Before); i >= 0 {
			hasNext = i != len(edges)-1
			edges = edges[:i]
		}
	}
	return edges, hasPrevious, hasNext
}

func indexOfCursor(edges []edge, cursor string) int {
	for i, e := range edges {
		if e.cursor == cursor {
			return i
		}
	}
	return -1
}

func (r *Relay) connectionType(b *lightning.Builder, elemType reflect.Type) (graphql.Type, error) {
	var name string
	for _, declared := range b.DeclaredTypes() {
		if declared.GoType() == elemType {
			name = declared.Name()
			break
		}
	}
	if name == "" {
		return nil, fmt.Errorf("a connection over %s needs it declared with lightning.Object", elemType)
	}
	if built, ok := r.connectionTypes[name]; ok {
		return built, nil
	}

	nodeType, err := b.BuiltType(elemType)
	if err != nil {
		return nil, err
	}

	edgeObject := &graphql.Object{
		Name:        name + "Edge",
		Description: fmt.Sprintf("An edge in a %s connection.", name),
		Fields: map[string]*graphql.Field{
			"node":   accessor(&graphql.NonNull{Type: unwrapNonNull(nodeType)}, "The item at the end of the edge.", func(e edge) any { return e.node }),
			"cursor": accessor(nonNullScalar("String"), "A cursor for use in pagination.", func(e edge) any { return e.cursor }),
		},
	}

	connectionObject := &graphql.Object{
		Name:        name + "Connection",
		Description: fmt.Sprintf("A paginated list of %s.", name),
		Fields: map[string]*graphql.Field{
			"edges": accessor(&graphql.NonNull{Type: &graphql.List{Type: &graphql.NonNull{Type: edgeObject}}}, "The items in this page.", func(c *connectionValue) any {
				out := make([]any, len(c.edges))
				for i, e := range c.edges {
					out[i] = e
				}
				return out
			}),
			"pageInfo":   accessor(&graphql.NonNull{Type: pageInfoObject}, "Where this page sits in the whole list.", func(c *connectionValue) any { return c }),
			"totalCount": accessor(&graphql.NonNull{Type: lightning.ScalarType("Int64")}, "How many items the whole list holds.", func(c *connectionValue) any { return c.totalCount }),
		},
	}

	built := &graphql.NonNull{Type: connectionObject}
	r.connectionTypes[name] = built
	return built, nil
}

var pageInfoObject = &graphql.Object{
	Name:        "PageInfo",
	Description: "Where a page sits in the whole list.",
	Fields: map[string]*graphql.Field{
		"hasNextPage":     accessor(nonNullScalar("Boolean"), "Whether more items follow this page.", func(c *connectionValue) any { return c.hasNextPage }),
		"hasPreviousPage": accessor(nonNullScalar("Boolean"), "Whether more items precede this page.", func(c *connectionValue) any { return c.hasPreviousPage }),
		"startCursor": accessor(&graphql.Scalar{Type: "String"}, "The cursor of the first item in this page.", func(c *connectionValue) any {
			if len(c.edges) == 0 {
				return nil
			}
			return c.edges[0].cursor
		}),
		"endCursor": accessor(&graphql.Scalar{Type: "String"}, "The cursor of the last item in this page.", func(c *connectionValue) any {
			if len(c.edges) == 0 {
				return nil
			}
			return c.edges[len(c.edges)-1].cursor
		}),
	},
}

func accessor[S any](typ graphql.Type, description string, read func(S) any) *graphql.Field {
	return &graphql.Field{
		Type:           typ,
		Description:    description,
		ParseArguments: noArguments,
		Resolve: func(_ context.Context, source, _ any, _ *graphql.SelectionSet) (any, error) {
			return read(source.(S)), nil
		},
	}
}

func nonNullScalar(name string) graphql.Type {
	return &graphql.NonNull{Type: &graphql.Scalar{Type: name}}
}

func unwrapNonNull(t graphql.Type) graphql.Type {
	if nn, ok := t.(*graphql.NonNull); ok {
		return nn.Type
	}
	return t
}

var pageFields = []reflect.StructField{
	{Name: "First", Type: reflect.TypeFor[*int32](), Tag: `description:"Return the first n items."`},
	{Name: "Last", Type: reflect.TypeFor[*int32](), Tag: `description:"Return the last n items."`},
	{Name: "After", Type: reflect.TypeFor[*string](), Tag: `description:"Return items after this cursor."`},
	{Name: "Before", Type: reflect.TypeFor[*string](), Tag: `description:"Return items before this cursor."`},
}

func connectionArgs[A any](name string) (reflect.Type, error) {
	fields := append([]reflect.StructField(nil), pageFields...)
	taken := map[string]bool{"First": true, "Last": true, "After": true, "Before": true}

	if extra := reflect.TypeFor[A](); extra.Kind() == reflect.Struct {
		for i := range extra.NumField() {
			field := extra.Field(i)
			if !field.IsExported() {
				continue
			}
			if taken[field.Name] {
				return nil, fmt.Errorf("%s: %s is already a connection argument", name, field.Name)
			}
			taken[field.Name] = true
			fields = append(fields, field)
		}
	}
	return reflect.StructOf(fields), nil
}

func splitArgs[A any](raw any) (Page, A, error) {
	var extra A
	value := reflect.ValueOf(raw)
	if value.Kind() != reflect.Struct {
		return Page{}, extra, fmt.Errorf("arguments are %T, expected a struct", raw)
	}

	page := Page{
		First:  value.FieldByName("First").Interface().(*int32),
		Last:   value.FieldByName("Last").Interface().(*int32),
		After:  value.FieldByName("After").Interface().(*string),
		Before: value.FieldByName("Before").Interface().(*string),
	}

	if extraType := reflect.TypeFor[A](); extraType.Kind() == reflect.Struct {
		out := reflect.New(extraType).Elem()
		for i := range extraType.NumField() {
			if extraType.Field(i).IsExported() {
				out.Field(i).Set(value.FieldByName(extraType.Field(i).Name))
			}
		}
		extra = out.Interface().(A)
	}

	return page, extra, page.check()
}
