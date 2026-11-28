// Package live serves live queries: a query that runs again whenever the data
// it read changes, pushing the client only what changed.
//
// Install the plugin, so every query field can also be subscribed to, and
// serve the handler:
//
//	b := lightning.New(relay.Plugin(), live.Plugin())
//	http.Handle("/graphql/live", live.Handler(b.MustBuild()))
//
// Resolvers say what they read and writers say what they changed, in keys of
// your choosing:
//
//	changes := live.NewInvalidator()
//
//	func (s *Store) Tasks(ctx context.Context) ([]*Task, error) {
//	    changes.Depend(ctx, "tasks")
//	    ...
//	}
//
//	func (s *Store) AddTask(ctx context.Context, title string) (*Task, error) {
//	    ...
//	    changes.Invalidate("tasks")
//	}
package live

import (
	"context"
	"sync"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
)

// Plugin gives the schema a Subscription root with every query field, which
// is how a Relay client asks for a live query.
func Plugin() lightning.Plugin { return plugin{} }

type plugin struct{}

func (plugin) PluginName() string { return "live" }

func (plugin) AfterBuild(_ *lightning.Builder, schema *graphql.Schema) error {
	query := schema.Query.(*graphql.Object)
	fields := make(map[string]*graphql.Field, len(query.Fields))
	for name, field := range query.Fields {
		fields[name] = field
	}
	schema.Subscription = &graphql.Object{
		Name:        "Subscription",
		Description: "Every query field, kept up to date as its data changes.",
		Fields:      fields,
		Interfaces:  map[string]*graphql.Interface{},
	}
	return nil
}

// Invalidator connects what live queries read to what changes it.
//
// To keep several servers in step, publish every key you invalidate and call
// Invalidate with the keys each server receives.
type Invalidator struct {
	mu       sync.Mutex
	watchers map[string]map[*watcher]struct{}
}

// NewInvalidator returns an empty Invalidator.
func NewInvalidator() *Invalidator {
	return &Invalidator{watchers: map[string]map[*watcher]struct{}{}}
}

// Depend records that the live query running in ctx read the data behind
// keys. Call it before reading, so a change made while reading is not missed.
// Outside a live query it does nothing.
func (i *Invalidator) Depend(ctx context.Context, keys ...string) {
	w, ok := ctx.Value(watcherKey{}).(*watcher)
	if !ok {
		return
	}
	i.mu.Lock()
	for _, key := range keys {
		if i.watchers[key] == nil {
			i.watchers[key] = map[*watcher]struct{}{}
		}
		i.watchers[key][w] = struct{}{}
	}
	i.mu.Unlock()
	w.track(i, keys)
}

// Invalidate re-runs every live query that depends on any of keys.
func (i *Invalidator) Invalidate(keys ...string) {
	i.mu.Lock()
	var stale []*watcher
	for _, key := range keys {
		for w := range i.watchers[key] {
			stale = append(stale, w)
		}
	}
	i.mu.Unlock()
	for _, w := range stale {
		w.poke()
	}
}

func (i *Invalidator) forget(w *watcher, keys []string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	for _, key := range keys {
		delete(i.watchers[key], w)
		if len(i.watchers[key]) == 0 {
			delete(i.watchers, key)
		}
	}
}

type watcherKey struct{}

// watcher is one live query's view of what it depends on.
type watcher struct {
	stale chan struct{}

	mu   sync.Mutex
	deps map[*Invalidator][]string
}

func newWatcher() *watcher {
	return &watcher{stale: make(chan struct{}, 1)}
}

func (w *watcher) poke() {
	select {
	case w.stale <- struct{}{}:
	default:
	}
}

func (w *watcher) track(i *Invalidator, keys []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.deps == nil {
		w.deps = map[*Invalidator][]string{}
	}
	w.deps[i] = append(w.deps[i], keys...)
}

// reset forgets every dependency, ahead of a run that records them afresh.
func (w *watcher) reset() {
	select {
	case <-w.stale:
	default:
	}
	w.mu.Lock()
	deps := w.deps
	w.deps = nil
	w.mu.Unlock()
	for i, keys := range deps {
		i.forget(w, keys)
	}
}
