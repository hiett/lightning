package testgraphql

import (
	"context"
	"testing"

	"github.com/hiett/lightning/graphql"
)

type ExecutorWrapper struct{}

func NewExecutorWrapper(*testing.T) *ExecutorWrapper { return &ExecutorWrapper{} }

func NewExecutorWrapperWithoutExactErrorMatch(*testing.T) *ExecutorWrapper {
	return &ExecutorWrapper{}
}

func (*ExecutorWrapper) Execute(ctx context.Context, typ graphql.Type, source any, query *graphql.Query) (any, error) {
	return graphql.Execute(graphql.WithKeys(ctx), typ, source, query)
}
