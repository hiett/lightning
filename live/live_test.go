package live

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hiett/lightning"
	"github.com/stretchr/testify/require"
)

type object = map[string]any

type item struct {
	ID    string
	Title string
}

type world struct {
	changes *Invalidator
	mu      sync.Mutex
	items   []*item
}

func (w *world) list(ctx context.Context, _ *lightning.Root) ([]*item, error) {
	w.changes.Depend(ctx, "items")
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]*item, len(w.items))
	for i, it := range w.items {
		copied := *it
		out[i] = &copied
	}
	return out, nil
}

type addArgs struct{ Title string }

func (w *world) add(ctx context.Context, _ *lightning.Root, args addArgs) (*item, error) {
	w.mu.Lock()
	it := &item{ID: strconv.Itoa(len(w.items) + 1), Title: args.Title}
	w.items = append([]*item{it}, w.items...)
	w.mu.Unlock()
	return it, nil
}

type client struct {
	t      *testing.T
	socket *websocket.Conn
}

func connect(t *testing.T, w *world) *client {
	b := lightning.New(Plugin())
	lightning.Object[item](b)
	b.Query().Field("items", w.list)
	b.Mutation().FieldArgs("add", w.add)

	server := httptest.NewServer(Handler(b.MustBuild()))
	t.Cleanup(server.Close)
	socket, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { socket.Close() })
	return &client{t: t, socket: socket}
}

func (c *client) send(id, kind, query string) {
	require.NoError(c.t, c.socket.WriteJSON(object{"id": id, "type": kind, "message": object{"query": query}}))
}

func (c *client) read() object {
	require.NoError(c.t, c.socket.SetReadDeadline(time.Now().Add(5*time.Second)))
	var message object
	require.NoError(c.t, c.socket.ReadJSON(&message))
	return message
}

func TestALiveQueryIsPushedWhatChanged(t *testing.T) {
	w := &world{changes: NewInvalidator(), items: []*item{{ID: "1", Title: "one"}}}
	c := connect(t, w)

	c.send("live", "subscribe", `subscription { items { id title } }`)
	first := c.read()
	require.Equal(t, object{"id": "live", "type": "update", "message": []any{object{"items": []any{object{"id": "1", "title": "one"}}}}}, first)

	w.mu.Lock()
	w.items = append([]*item{{ID: "2", Title: "two"}}, w.items...)
	w.mu.Unlock()
	w.changes.Invalidate("items")

	second := c.read()
	require.Equal(t, object{"items": object{"$": []any{-1.0, 0.0}, "0": []any{object{"id": "2", "title": "two"}}}}, second["message"])
}

func TestAMutationRerunsTheConnectionsLiveQueries(t *testing.T) {
	w := &world{changes: NewInvalidator()}
	c := connect(t, w)

	c.send("live", "subscribe", `subscription { items { title } }`)
	c.read()

	c.send("m", "mutate", `mutation { add(title: "new") { id } }`)
	require.Equal(t, object{"id": "m", "type": "result", "message": []any{object{"add": object{"id": "1"}}}}, c.read())
	require.Equal(t, "update", c.read()["type"])
}

func TestAQueryCanBeRunOverTheSocket(t *testing.T) {
	c := connect(t, &world{changes: NewInvalidator()})

	c.send("q", "subscribe", `{ items { title } }`)

	require.Equal(t, object{"id": "q", "type": "update", "message": []any{object{"items": []any{}}}}, c.read())
}

func TestAnInvalidQueryIsAnError(t *testing.T) {
	c := connect(t, &world{changes: NewInvalidator()})

	c.send("bad", "subscribe", `subscription { nope }`)

	message := c.read()
	require.Equal(t, "error", message["type"])
	require.Contains(t, message["message"], "nope")
}

func TestUnsubscribeStopsUpdates(t *testing.T) {
	w := &world{changes: NewInvalidator()}
	c := connect(t, w)

	c.send("live", "subscribe", `subscription { items { title } }`)
	c.read()
	c.send("live", "unsubscribe", "")
	c.send("", "echo", "")
	require.Equal(t, object{"type": "echo"}, c.read())

	w.changes.Invalidate("items")
	c.send("", "echo", "")
	require.Equal(t, object{"type": "echo"}, c.read())
}

func TestDependOutsideALiveQueryDoesNothing(t *testing.T) {
	changes := NewInvalidator()
	changes.Depend(context.Background(), "items")
	changes.Invalidate("items")
	require.Empty(t, changes.watchers)
}

func TestDiffRoundTrips(t *testing.T) {
	a := object{"id": "a", "n": 1.0}
	b := object{"id": "b", "n": 2.0}
	c := object{"id": "c", "n": 3.0}

	for _, tc := range []struct {
		name     string
		old, new any
	}{
		{"insert at the front", []any{a, b}, []any{c, a, b}},
		{"remove from the middle", []any{a, b, c}, []any{a, c}},
		{"reverse", []any{a, b, c}, []any{c, b, a}},
		{"change in place", []any{a, b}, []any{a, object{"id": "b", "n": 9.0}}},
		{"field removed", object{"x": 1.0, "y": 2.0}, object{"x": 1.0}},
		{"field added", object{"x": 1.0}, object{"x": 1.0, "y": object{"z": true}}},
		{"null to object", object{"x": nil}, object{"x": object{"y": 1.0}}},
		{"repeated scalars", []any{"x", "x", "y"}, []any{"y", "x", "x", "x"}},
		{"edges by cursor", []any{object{"cursor": "1"}}, []any{object{"cursor": "0"}, object{"cursor": "1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.new, merge(t, tc.old, diff(tc.old, tc.new)))
		})
	}
}

func TestDiffOfEqualValuesIsNil(t *testing.T) {
	value := object{"items": []any{object{"id": "1", "tags": []any{"x"}}}, "bytes": []byte("b")}
	require.Nil(t, diff(value, object{"items": []any{object{"id": "1", "tags": []any{"x"}}}, "bytes": []byte("b")}))
}

func TestDiffSendsOnlyTheInsertedItem(t *testing.T) {
	old := []any{object{"id": "a", "title": "long"}, object{"id": "b", "title": "long"}}
	new := []any{object{"id": "c", "title": "new"}, old[0], old[1]}

	require.Equal(t, object{"$": []any{-1, [2]int{0, 2}}, "0": []any{new[0]}}, diff(old, new))
}

// merge applies a diff the way a client does.
func merge(t *testing.T, old, changes any) any {
	encoded, err := json.Marshal(changes)
	require.NoError(t, err)
	var d any
	require.NoError(t, json.Unmarshal(encoded, &d))
	return apply(old, d)
}

func apply(old, d any) any {
	switch d := d.(type) {
	case nil:
		return old
	case []any:
		if len(d) == 0 {
			return nil
		}
		return d[0]
	case map[string]any:
		if list, ok := old.([]any); ok || d["$"] != nil {
			return applyList(list, d)
		}
		out := object{}
		for k, v := range old.(object) {
			out[k] = v
		}
		for k, v := range d {
			if removed, ok := v.([]any); ok && len(removed) == 0 {
				delete(out, k)
			} else {
				out[k] = apply(out[k], v)
			}
		}
		return out
	default:
		return d
	}
}

func applyList(old []any, d map[string]any) any {
	out := append([]any(nil), old...)
	if order, ok := d["$"].([]any); ok {
		out = nil
		for _, entry := range order {
			switch entry := entry.(type) {
			case float64:
				if entry < 0 {
					out = append(out, nil)
				} else {
					out = append(out, old[int(entry)])
				}
			case []any:
				start, length := int(entry[0].(float64)), int(entry[1].(float64))
				out = append(out, old[start:start+length]...)
			}
		}
	}
	for k, v := range d {
		if i, err := strconv.Atoi(k); err == nil {
			out[i] = apply(out[i], v)
		}
	}
	return out
}
