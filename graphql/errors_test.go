package graphql_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hiett/lightning/graphql"
	"github.com/stretchr/testify/require"
)

func TestClientErrorsKeepTheirMessage(t *testing.T) {
	require.Equal(t, "no task 7", graphql.SanitizeError(graphql.NewClientError("no task %d", 7)))
}

func TestWrappedClientErrorsKeepTheirMessage(t *testing.T) {
	err := fmt.Errorf("loading: %w", graphql.NewClientError("no task"))
	require.Equal(t, "no task", graphql.SanitizeError(err))
}

func TestOtherErrorsAreHidden(t *testing.T) {
	require.Equal(t, "Internal server error", graphql.SanitizeError(errors.New("pq: connection refused")))
}
