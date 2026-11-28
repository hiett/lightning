// Package request holds state that lives for one execution of one operation.
package request

import (
	"context"
	"sync"
	"time"
)

type key struct{}

type state struct {
	values sync.Map
	batch  *Batch
}

// With returns a context carrying a fresh request store, and the Batch the
// executor reports its work to.
func With(ctx context.Context) (context.Context, *Batch) {
	batch := &Batch{}
	return context.WithValue(ctx, key{}, &state{batch: batch}), batch
}

// Value returns the value stored under k, creating it on first use. It reports
// false when ctx carries no request store.
func Value[V any](ctx context.Context, k any, create func() V) (V, bool) {
	s, ok := ctx.Value(key{}).(*state)
	if !ok {
		var zero V
		return zero, false
	}
	if v, ok := s.values.Load(k); ok {
		return v.(V), true
	}
	v, _ := s.values.LoadOrStore(k, create())
	return v.(V), true
}

// BatchOf returns the Batch for the request ctx belongs to, or nil.
func BatchOf(ctx context.Context) *Batch {
	if s, ok := ctx.Value(key{}).(*state); ok {
		return s.batch
	}
	return nil
}

// window bounds how long queued work waits for the rest of the request to go
// idle.
const window = time.Millisecond

// Batch decides when queued loads run. The executor reports the work it
// starts and finishes; a loader queues a flush and waits. Queued flushes run
// as soon as everything running is waiting, or after a short window if
// something keeps working.
type Batch struct {
	mu      sync.Mutex
	active  int
	waiting int
	queued  []func()
	timer   *time.Timer
}

// Start records n units of work about to run.
func (b *Batch) Start(n int) {
	b.mu.Lock()
	b.active += n
	b.mu.Unlock()
}

// Done records a unit of work finishing.
func (b *Batch) Done() {
	b.mu.Lock()
	b.active--
	flushes := b.takeIfIdle()
	b.mu.Unlock()
	run(flushes)
}

// Queue schedules flush to run with the next batch.
func (b *Batch) Queue(flush func()) {
	b.mu.Lock()
	b.queued = append(b.queued, flush)
	if b.timer == nil {
		b.timer = time.AfterFunc(window, b.dispatch)
	}
	b.mu.Unlock()
}

// Wait runs wait, counting the caller as idle while it blocks.
func (b *Batch) Wait(wait func()) {
	b.mu.Lock()
	b.waiting++
	flushes := b.takeIfIdle()
	b.mu.Unlock()
	run(flushes)

	wait()

	b.mu.Lock()
	b.waiting--
	b.mu.Unlock()
}

func (b *Batch) dispatch() {
	b.mu.Lock()
	flushes := b.take()
	b.mu.Unlock()
	run(flushes)
}

func (b *Batch) takeIfIdle() []func() {
	if b.waiting < b.active || len(b.queued) == 0 {
		return nil
	}
	return b.take()
}

func (b *Batch) take() []func() {
	flushes := b.queued
	b.queued = nil
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	return flushes
}

func run(flushes []func()) {
	for _, flush := range flushes {
		flush()
	}
}
