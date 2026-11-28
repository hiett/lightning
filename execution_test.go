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
