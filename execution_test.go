package lightning_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/stretchr/testify/require"
)

type concurrency struct {
	mu            sync.Mutex
	running, peak int
}

func (c *concurrency) enter() func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running++
	c.peak = max(c.peak, c.running)
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.running--
	}
}

func post(t *testing.T, schema *graphql.Schema, query string) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"query": query})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	graphql.HTTPHandler(schema).ServeHTTP(rec, httptest.NewRequest("POST", "/", bytes.NewReader(body)))
	return rec.Body.String()
}

func TestMutationFieldsRunOneAtATime(t *testing.T) {
	var c concurrency
	b := lightning.New()
	b.Query().Attr("ok", func(*lightning.Root) bool { return true })
	b.Mutation().Field("touch", func(ctx context.Context, _ *lightning.Root) (bool, error) {
		defer c.enter()()
		time.Sleep(10 * time.Millisecond)
		return true, nil
	})

	got := post(t, b.MustBuild(), `mutation { a: touch b: touch c: touch }`)

	require.JSONEq(t, `{"data":{"a":true,"b":true,"c":true}}`, got)
	require.Equal(t, 1, c.peak)
}

type parent struct {
	Key string `graphql:"-"`
}

func parents(n int) []*parent {
	out := make([]*parent, n)
	for i := range out {
		out[i] = &parent{Key: string(rune('a' + i))}
	}
	return out
}

func TestFieldsResolveEachParentConcurrently(t *testing.T) {
	var c concurrency
	b := lightning.New()
	lightning.Object[parent](b).Field("slow", func(ctx context.Context, p *parent) (string, error) {
		defer c.enter()()
		time.Sleep(10 * time.Millisecond)
		return p.Key, nil
	})
	b.Query().Field("parents", func(ctx context.Context, _ *lightning.Root) ([]*parent, error) {
		return parents(10), nil
	})

	post(t, b.MustBuild(), `{ parents { slow } }`)

	require.Equal(t, 10, c.peak)
}

func TestSiblingFieldsResolveConcurrently(t *testing.T) {
	var c concurrency
	b := lightning.New()
	slow := func(ctx context.Context, _ *lightning.Root) (bool, error) {
		defer c.enter()()
		time.Sleep(10 * time.Millisecond)
		return true, nil
	}
	b.Query().Field("a", slow)
	b.Query().Field("b", slow)
	b.Query().Field("c", slow)

	post(t, b.MustBuild(), `{ a b c }`)

	require.Equal(t, 3, c.peak)
}

func TestBatchResolvesEveryParentInOneCall(t *testing.T) {
	var calls [][]string
	b := lightning.New()
	lightning.Object[parent](b).Batch("upper", func(ctx context.Context, ps []*parent) ([]string, error) {
		keys := make([]string, len(ps))
		for i, p := range ps {
			keys[i] = p.Key
		}
		calls = append(calls, keys)
		return keys, nil
	})
	b.Query().Field("parents", func(ctx context.Context, _ *lightning.Root) ([]*parent, error) {
		return parents(3), nil
	})

	got := post(t, b.MustBuild(), `{ parents { upper } }`)

	require.JSONEq(t, `{"data":{"parents":[{"upper":"a"},{"upper":"b"},{"upper":"c"}]}}`, got)
	require.Equal(t, [][]string{{"a", "b", "c"}}, calls)
}

func TestAnErrorCancelsTheRestOfTheQuery(t *testing.T) {
	b := lightning.New()
	b.Query().Field("fails", func(ctx context.Context, _ *lightning.Root) (bool, error) {
		return false, graphql.NewClientError("no")
	})
	b.Query().Field("waits", func(ctx context.Context, _ *lightning.Root) (bool, error) {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(5 * time.Second):
			return true, nil
		}
	})

	start := time.Now()
	got := post(t, b.MustBuild(), `{ fails waits }`)

	require.JSONEq(t, `{"data":null,"errors":[{"message":"no","path":["fails"]}]}`, got)
	require.Less(t, time.Since(start), time.Second)
}
