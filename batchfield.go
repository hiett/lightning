package lightning

import (
	"context"
	"fmt"
	"reflect"
)

// Batch declares a field resolved for every parent at once. It returns one
// result per parent, in order; R is the type of one result.
//
//	task.Batch("owner", func(ctx context.Context, tasks []*Task) ([]*User, error) {
//	    return store.OwnersOf(ctx, tasks)
//	})
func (t *Type[T]) Batch[R any](name string, resolve func(ctx context.Context, parents []*T) ([]R, error)) *Field {
	return declareBatch(t, name, nil, func(ctx context.Context, parents []*T, _ any) ([]R, error) {
		return resolve(ctx, parents)
	})
}

// BatchArgs is Batch for a field that takes arguments.
func (t *Type[T]) BatchArgs[R, A any](name string, resolve func(ctx context.Context, parents []*T, args A) ([]R, error)) *Field {
	return declareBatch(t, name, reflect.TypeFor[A](), func(ctx context.Context, parents []*T, args any) ([]R, error) {
		return resolve(ctx, parents, args.(A))
	})
}

// Load declares a field fetched through a loader. key reads each parent's key,
// and every parent's key is loaded in one call.
//
//	users := lightning.NewLoader(store.UsersByID)
//	task.Load("owner", func(t *Task) string { return t.OwnerID }, users)
func (t *Type[T]) Load[K comparable, R any](name string, key func(parent *T) K, loader *Loader[K, R]) *Field {
	return declareBatch(t, name, nil, func(ctx context.Context, parents []*T, _ any) ([]R, error) {
		keys := make([]K, len(parents))
		for i, parent := range parents {
			keys[i] = key(parent)
		}
		return loader.LoadMany(ctx, keys)
	})
}

func declareBatch[T, R any](t *Type[T], name string, goArgs reflect.Type, resolve func(ctx context.Context, parents []*T, args any) ([]R, error)) *Field {
	field := t.declare(name, reflect.TypeFor[R](), goArgs, nil)
	field.decl.resolveBatch = func(ctx context.Context, sources []any, args any) ([]any, error) {
		parents := make([]*T, 0, len(sources))
		at := make([]int, 0, len(sources))
		for i, source := range sources {
			if parent, ok := sourceAs[T](source); ok {
				parents = append(parents, parent)
				at = append(at, i)
			}
		}

		results, err := resolve(ctx, parents, args)
		if err != nil {
			return nil, err
		}
		if len(results) != len(parents) {
			return nil, fmt.Errorf("%s.%s: the batch resolver was given %d parents and returned %d results", t.decl.name, name, len(parents), len(results))
		}

		out := make([]any, len(sources))
		for i, idx := range at {
			out[idx] = results[i]
		}
		return out, nil
	}
	return field
}
