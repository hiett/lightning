package graphql

import (
	"context"
	"fmt"
	"reflect"
	"runtime/debug"
	"sync"

	"github.com/hiett/lightning/internal/request"
)

// Execute runs a prepared query against root.
//
// Execution is breadth first: every parent of a field reached through the same
// selection resolves together, which is what lets a batch field answer them in
// one call. A field with ResolveBatch runs once per group on its own goroutine,
// an Inline field runs where it is, and any other field runs each parent on its
// own goroutine. Root mutation fields run one at a time.
func Execute(ctx context.Context, root Type, source any, query *Query) (any, error) {
	object, ok := root.(*Object)
	if !ok {
		return nil, fmt.Errorf("cannot execute against %s, which is not an object", root)
	}
	selections, err := Flatten(query.SelectionSet, object)
	if err != nil {
		return nil, err
	}

	ctx, batch := request.With(ctx)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	e := &executor{cancel: cancel, batch: batch}

	top := e.root()
	writers := make(map[string]*outputNode, len(selections))
	var units []*unit
	for _, selection := range selections {
		writer := top.child(selection.Alias)
		writers[selection.Alias] = writer
		if selection.Name == "__typename" {
			writer.fill(object.Name)
			continue
		}
		field, ok := object.Fields[selection.Name]
		if !ok {
			return nil, fmt.Errorf("invalid top-level selection %q", selection.Name)
		}
		units = append(units, &unit{
			ctx:          ctx,
			field:        field,
			selection:    selection,
			objectName:   object.Name,
			sources:      []any{source},
			destinations: []*outputNode{writer},
		})
	}

	if query.Kind == "mutation" {
		for _, u := range units {
			if e.err != nil {
				break
			}
			e.spawn(u)
			e.wg.Wait()
		}
	} else {
		e.spawn(units...)
		e.wg.Wait()
	}

	if e.err != nil {
		return nil, e.err
	}
	return outputToJSON(writers), nil
}

type executor struct {
	wg     sync.WaitGroup
	batch  *request.Batch
	once   sync.Once
	err    error
	cancel context.CancelCauseFunc
}

type unit struct {
	ctx          context.Context
	field        *Field
	selection    *Selection
	objectName   string
	sources      []any
	destinations []*outputNode
}

func (e *executor) fail(err error) {
	e.once.Do(func() {
		e.err = err
		e.cancel(err)
	})
}

func (e *executor) spawn(units ...*unit) {
	e.wg.Add(len(units))
	e.batch.Start(len(units))
	for _, u := range units {
		go func() {
			defer e.wg.Done()
			defer e.batch.Done()
			e.spawn(e.resolve(u)...)
		}()
	}
}

func (e *executor) resolve(u *unit) []*unit {
	args := u.selection.ArgsForType(u.objectName)

	if u.field.ResolveBatch != nil {
		results, err := safely(func() ([]any, error) { return u.field.ResolveBatch(u.ctx, u.sources, args) })
		if err == nil && len(results) != len(u.sources) {
			err = fmt.Errorf("a batch resolver was given %d parents and returned %d results", len(u.sources), len(results))
		}
		if err != nil {
			u.destinations[0].fail(err)
			return nil
		}
		return e.complete(u.ctx, results, u.field.Type, u.selection.SelectionSet, u.destinations)
	}

	results := make([]any, len(u.sources))
	for i, source := range u.sources {
		result, err := safely(func() (any, error) { return u.field.Resolve(u.ctx, source, args) })
		if err != nil {
			u.destinations[i].fail(err)
			return nil
		}
		results[i] = result
	}
	return e.complete(u.ctx, results, u.field.Type, u.selection.SelectionSet, u.destinations)
}

func safely[T any](f func() (T, error)) (result T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("graphql: panic: %v\n%s", r, debug.Stack())
		}
	}()
	return f()
}

// complete writes resolved values into their destinations and returns the
// work needed to resolve their selections.
func (e *executor) complete(ctx context.Context, values []any, typ Type, selections *SelectionSet, destinations []*outputNode) []*unit {
	if len(values) == 0 {
		return nil
	}
	switch typ := typ.(type) {
	case *NonNull:
		return e.complete(ctx, values, typ.Type, selections, destinations)
	case *Scalar:
		for i, value := range values {
			if typ.Unwrapper == nil {
				destinations[i].fill(unwrap(value))
				continue
			}
			out, err := typ.Unwrapper(value)
			if err != nil {
				destinations[i].fail(err)
				return nil
			}
			destinations[i].fill(out)
		}
		return nil
	case *Enum:
		for i, value := range values {
			if unwrap(value) == nil {
				destinations[i].fill(nil)
				continue
			}
			name, ok := typ.ReverseMap[unwrap(value)]
			if !ok {
				destinations[i].fail(fmt.Errorf("%v is not a value of enum %s", unwrap(value), typ.Type))
				return nil
			}
			destinations[i].fill(name)
		}
		return nil
	case *List:
		return e.completeList(ctx, values, typ, selections, destinations)
	case *Object:
		return e.completeObject(ctx, values, typ, selections, destinations)
	case *Interface:
		return e.completeAbstract(ctx, values, typ.Name, typ.TypeResolver, typ.PossibleTypes, selections, destinations)
	case *Union:
		return e.completeAbstract(ctx, values, typ.Name, typ.TypeResolver, typ.Types, selections, destinations)
	default:
		panic(fmt.Sprintf("cannot complete a value of type %T", typ))
	}
}

func (e *executor) completeList(ctx context.Context, values []any, typ *List, selections *SelectionSet, destinations []*outputNode) []*unit {
	var items []any
	var itemDestinations []*outputNode
	for i, value := range values {
		list := reflect.ValueOf(value)
		for list.Kind() == reflect.Ptr && !list.IsNil() {
			list = list.Elem()
		}
		switch {
		case list.Kind() == reflect.Ptr:
			destinations[i].fill(nil)
		case list.Kind() != reflect.Slice:
			destinations[i].fill([]any{})
		default:
			out := make([]any, list.Len())
			for j := range list.Len() {
				writer := destinations[i].child(j)
				out[j] = writer
				items = append(items, list.Index(j).Interface())
				itemDestinations = append(itemDestinations, writer)
			}
			destinations[i].fill(out)
		}
	}
	return e.complete(ctx, items, typ.Type, selections, itemDestinations)
}

func (e *executor) completeAbstract(ctx context.Context, values []any, name string, resolveType func(any) (string, any, error), types map[string]*Object, selections *SelectionSet, destinations []*outputNode) []*unit {
	if resolveType == nil {
		destinations[0].fail(fmt.Errorf("%s has no type resolver", name))
		return nil
	}
	byType := map[string][]any{}
	destinationsByType := map[string][]*outputNode{}
	for i, value := range values {
		concreteName, concrete, err := resolveType(value)
		if err != nil {
			destinations[i].fail(err)
			return nil
		}
		if concreteName == "" {
			destinations[i].fill(nil)
			continue
		}
		if _, ok := types[concreteName]; !ok {
			destinations[i].fail(fmt.Errorf("%s resolved to %s, which is not one of its types", name, concreteName))
			return nil
		}
		byType[concreteName] = append(byType[concreteName], concrete)
		destinationsByType[concreteName] = append(destinationsByType[concreteName], destinations[i])
	}

	var units []*unit
	for concreteName, values := range byType {
		units = append(units, e.completeObject(ctx, values, types[concreteName], selections, destinationsByType[concreteName])...)
	}
	return units
}

func (e *executor) completeObject(ctx context.Context, values []any, typ *Object, selectionSet *SelectionSet, destinations []*outputNode) []*unit {
	selections, err := Flatten(selectionSet, typ)
	if err != nil {
		destinations[0].fail(err)
		return nil
	}

	var parents []any
	var objects []*outputNode
	var fieldsByParent []map[string]any
	for i, value := range values {
		if v := reflect.ValueOf(value); !v.IsValid() || (v.Kind() == reflect.Ptr && v.IsNil()) {
			destinations[i].fill(nil)
			continue
		}
		fields := make(map[string]any, len(selections))
		destinations[i].fill(fields)
		parents = append(parents, value)
		objects = append(objects, destinations[i])
		fieldsByParent = append(fieldsByParent, fields)
	}
	if len(parents) == 0 {
		return nil
	}

	var units []*unit
	add := func(alias string, field *Field, selection *Selection) {
		writers := make([]*outputNode, len(parents))
		for i, fields := range fieldsByParent {
			writers[i] = objects[i].child(alias)
			fields[alias] = writers[i]
		}
		u := &unit{
			ctx:          ctx,
			field:        field,
			selection:    selection,
			objectName:   typ.Name,
			sources:      parents,
			destinations: writers,
		}
		switch {
		case field.ResolveBatch != nil:
			units = append(units, u)
		case field.Inline:
			units = append(units, e.resolve(u)...)
		default:
			for i := range parents {
				units = append(units, &unit{
					ctx:          ctx,
					field:        field,
					selection:    selection,
					objectName:   typ.Name,
					sources:      parents[i : i+1],
					destinations: writers[i : i+1],
				})
			}
		}
	}

	for _, selection := range selections {
		if selection.Name == "__typename" {
			for _, fields := range fieldsByParent {
				fields[selection.Alias] = typ.Name
			}
			continue
		}
		add(selection.Alias, typ.Fields[selection.Name], selection)
	}
	if typ.KeyField != nil && wantsKeys(ctx) {
		add("__key", typ.KeyField, &Selection{})
	}
	return units
}

func unwrap(value any) any {
	v := reflect.ValueOf(value)
	for v.Kind() == reflect.Ptr && !v.IsNil() {
		v = v.Elem()
	}
	if !v.IsValid() || (v.Kind() == reflect.Ptr && v.IsNil()) {
		return nil
	}
	return v.Interface()
}
