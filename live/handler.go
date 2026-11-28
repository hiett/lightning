package live

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hiett/lightning/graphql"
)

// Option configures a Handler.
type Option func(*handler)

// WithMinInterval sets the least time between two runs of one live query, so a
// burst of changes costs one run. The default is no limit.
func WithMinInterval(d time.Duration) Option {
	return func(h *handler) { h.minInterval = d }
}

// WithOriginCheck decides which origins may connect. By default only the
// server's own origin may.
func WithOriginCheck(allow func(*http.Request) bool) Option {
	return func(h *handler) { h.upgrader.CheckOrigin = allow }
}

// Handler serves live queries and mutations over a websocket.
//
// The client sends JSON envelopes {id, type, message}: "subscribe" with a
// GraphQL request runs it live, "unsubscribe" stops it, "mutate" runs a
// mutation, and "echo" is answered in kind. The server replies "update" with
// a diff against the last result it sent for that id, "result" with a
// mutation's result, or "error" with a message, after which that id is done.
//
// Resolvers see the request's context, so authentication middleware wrapping
// the handler reaches them.
func Handler(schema *graphql.Schema, options ...Option) http.Handler {
	h := &handler{schema: schema}
	for _, option := range options {
		option(h)
	}
	return h
}

type handler struct {
	schema      *graphql.Schema
	upgrader    websocket.Upgrader
	minInterval time.Duration
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	socket, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer socket.Close()

	ctx, cancel := context.WithCancel(r.Context())
	c := &conn{
		handler:       h,
		ctx:           ctx,
		socket:        socket,
		subscriptions: map[string]*subscription{},
		mutations:     make(chan envelope, 16),
	}
	defer func() {
		cancel()
		c.wg.Wait()
	}()

	c.wg.Add(1)
	go c.runMutations()
	c.read()
}

type envelope struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Message json.RawMessage `json:"message,omitempty"`
}

type reply struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Message any    `json:"message,omitempty"`
}

type subscription struct {
	cancel  context.CancelFunc
	watcher *watcher
}

type conn struct {
	*handler
	ctx    context.Context
	socket *websocket.Conn
	wg     sync.WaitGroup

	writeMu sync.Mutex

	mu            sync.Mutex
	subscriptions map[string]*subscription

	mutations chan envelope
}

func (c *conn) read() {
	defer close(c.mutations)
	for {
		var in envelope
		if err := c.socket.ReadJSON(&in); err != nil {
			return
		}
		switch in.Type {
		case "subscribe":
			c.subscribe(in)
		case "unsubscribe":
			c.unsubscribe(in.ID)
		case "mutate":
			c.mutations <- in
		case "echo":
			c.send(reply{Type: "echo"})
		default:
			c.fail(in.ID, graphql.NewClientError("unknown message type %q", in.Type))
		}
	}
}

func (c *conn) prepare(in envelope) (*graphql.Operation, error) {
	var req graphql.Request
	if err := json.Unmarshal(in.Message, &req); err != nil {
		return nil, graphql.NewClientError("malformed request: %s", err)
	}
	return c.schema.Prepare(req)
}

func (c *conn) subscribe(in envelope) {
	op, err := c.prepare(in)
	if err == nil && op.Kind == "mutation" {
		err = graphql.NewClientError("send a mutation with mutate, not subscribe")
	}
	if err != nil {
		c.fail(in.ID, err)
		return
	}

	ctx, cancel := context.WithCancel(c.ctx)
	sub := &subscription{cancel: cancel, watcher: newWatcher()}

	c.mu.Lock()
	if _, taken := c.subscriptions[in.ID]; taken {
		c.mu.Unlock()
		cancel()
		c.fail(in.ID, graphql.NewClientError("subscription %q already exists", in.ID))
		return
	}
	c.subscriptions[in.ID] = sub
	c.mu.Unlock()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer sub.watcher.reset()
		c.run(ctx, in.ID, op, sub.watcher)
	}()
}

func (c *conn) run(ctx context.Context, id string, op *graphql.Operation, w *watcher) {
	ctx = context.WithValue(ctx, watcherKey{}, w)
	var previous any
	for first := true; ; first = false {
		started := time.Now()
		w.reset()
		result, err := op.Execute(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.unsubscribe(id)
			c.fail(id, err)
			return
		}

		if changes := diff(previous, result); changes != nil || first {
			if changes == nil {
				changes = map[string]any{}
			}
			c.send(reply{ID: id, Type: "update", Message: changes})
		}
		previous = result

		select {
		case <-ctx.Done():
			return
		case <-w.stale:
		}
		if wait := c.minInterval - time.Since(started); wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}
}

func (c *conn) unsubscribe(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if sub, ok := c.subscriptions[id]; ok {
		sub.cancel()
		delete(c.subscriptions, id)
	}
}

func (c *conn) runMutations() {
	defer c.wg.Done()
	for in := range c.mutations {
		op, err := c.prepare(in)
		if err == nil && op.Kind != "mutation" {
			err = graphql.NewClientError("send a query with subscribe, not mutate")
		}
		if err != nil {
			c.fail(in.ID, err)
			continue
		}

		result, err := op.Execute(c.ctx)
		if err != nil {
			c.fail(in.ID, err)
			continue
		}
		c.send(reply{ID: in.ID, Type: "result", Message: diff(nil, result)})

		c.mu.Lock()
		for _, sub := range c.subscriptions {
			sub.watcher.poke()
		}
		c.mu.Unlock()
	}
}

func (c *conn) fail(id string, err error) {
	c.send(reply{ID: id, Type: "error", Message: graphql.SanitizeError(err)})
}

func (c *conn) send(r reply) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.socket.WriteJSON(r); err != nil {
		c.socket.Close()
	}
}
