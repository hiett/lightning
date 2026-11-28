package testgraphql

import (
	"context"
	"testing"

	"github.com/hiett/lightning/graphql"
	"github.com/hiett/lightning/internal/snapshotter"
	"github.com/stretchr/testify/require"
)

type Snapshotter struct {
	*snapshotter.Snapshotter
	t      *testing.T
	schema *graphql.Schema
}

func NewSnapshotter(t *testing.T, schema *graphql.Schema) *Snapshotter {
	return &Snapshotter{
		t:           t,
		Snapshotter: snapshotter.New(t),
		schema:      schema,
	}
}

type Option func(*instanceOption)

// Don't fail on error, snapshot it instead.
func RecordError(o *instanceOption) { o.recordError = true }

type instanceOption struct{ recordError bool }

func applyOpts(opts []Option) instanceOption {
	var option instanceOption
	for _, opt := range opts {
		opt(&option)
	}
	return option
}

func (s *Snapshotter) SnapshotQuery(name, query string, opts ...Option) {
	opt := applyOpts(opts)

	q := graphql.MustParse(query, nil)
	err := graphql.PrepareQuery(context.Background(), s.schema.Query, q.SelectionSet)
	if err != nil && opt.recordError {
		s.Snapshot(name, struct{ Error string }{err.Error()})
		return
	}
	require.NoError(s.t, err)

	output, err := graphql.Execute(graphql.WithKeys(context.Background()), s.schema.Query, nil, q)
	name = "batchExecutor:" + name
	if err != nil && opt.recordError {
		s.Snapshot(name, struct{ Error string }{err.Error()})
		return
	}
	require.NoError(s.t, err)
	s.Snapshot(name, output)
}
