package lightning

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/hiett/lightning/internal/request"
)

// Loader fetches values by key, batching and caching within a request.
//
// Keys asked for while a query runs are collected and fetched together once
// every running resolver is waiting on a loader. A key is fetched at most once
// per request.
//
//	users := lightning.NewLoader(func(ctx context.Context, ids []string) (map[string]*User, error) {
//	    return store.UsersByID(ctx, ids)
//	})
//
// A key missing from the map loads as the zero value.
type Loader[K comparable, V any] struct {
	fetch func(ctx context.Context, keys []K) (map[K]V, error)
}

// NewLoader returns a Loader backed by fetch.
func NewLoader[K comparable, V any](fetch func(ctx context.Context, keys []K) (map[K]V, error)) *Loader[K, V] {
	return &Loader[K, V]{fetch: fetch}
}

// Load returns the value for one key.
func (l *Loader[K, V]) Load(ctx context.Context, key K) (V, error) {
	values, err := l.LoadMany(ctx, []K{key})
	if err != nil {
		var zero V
		return zero, err
	}
	return values[0], nil
}

// LoadMany returns the values for keys, in the same order.
func (l *Loader[K, V]) LoadMany(ctx context.Context, keys []K) ([]V, error) {
	batch := request.BatchOf(ctx)
	cache, ok := request.Value(ctx, l, newCache[K, V])
	if !ok {
		cache = newCache[K, V]()
	}

	entries, queue := cache.claim(ctx, keys)
	wait := func() {
		for _, e := range entries {
			select {
			case <-e.done:
			case <-ctx.Done():
				return
			}
		}
	}
	switch {
	case batch == nil:
		if queue {
			l.flush(cache)
		}
		wait()
	default:
		if queue {
			batch.Queue(func() { go l.flush(cache) })
		}
		batch.Wait(wait)
	}

	out := make([]V, len(keys))
	for i, e := range entries {
		select {
		case <-e.done:
		default:
			return nil, context.Cause(ctx)
		}
		if e.err != nil {
			return nil, e.err
		}
		out[i] = e.value
	}
	return out, nil
}

func (l *Loader[K, V]) flush(cache *cache[K, V]) {
	ctx, keys := cache.takePending()
	values, err := l.safeFetch(ctx, keys)
	cache.complete(keys, values, err)
}

func (l *Loader[K, V]) safeFetch(ctx context.Context, keys []K) (values map[K]V, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("lightning: loader panic: %v\n%s", r, debug.Stack())
		}
	}()
	return l.fetch(ctx, keys)
}

type cache[K comparable, V any] struct {
	mu      sync.Mutex
	entries map[K]*entry[V]
	pending []K
	ctx     context.Context
}

type entry[V any] struct {
	done  chan struct{}
	value V
	err   error
}

func newCache[K comparable, V any]() *cache[K, V] {
	return &cache[K, V]{entries: map[K]*entry[V]{}}
}

// claim returns an entry for every key, and reports whether a flush must be
// queued for keys nobody has asked for yet.
func (c *cache[K, V]) claim(ctx context.Context, keys []K) (entries []*entry[V], queue bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	wasIdle := len(c.pending) == 0
	entries = make([]*entry[V], len(keys))
	for i, k := range keys {
		e, ok := c.entries[k]
		if !ok {
			e = &entry[V]{done: make(chan struct{})}
			c.entries[k] = e
			c.pending = append(c.pending, k)
		}
		entries[i] = e
	}
	if wasIdle && len(c.pending) > 0 {
		c.ctx = ctx
		return entries, true
	}
	return entries, false
}

func (c *cache[K, V]) takePending() (context.Context, []K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := c.pending
	c.pending = nil
	return c.ctx, keys
}

func (c *cache[K, V]) complete(keys []K, values map[K]V, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		e := c.entries[k]
		e.value, e.err = values[k], err
		close(e.done)
	}
}
