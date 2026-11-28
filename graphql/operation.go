// Package graphql executes GraphQL against a schema and serves it over HTTP.
// Schemas are built with the lightning package; this package runs them.
package graphql

import (
	"context"
	"sync"

	"github.com/vektah/gqlparser/v2/ast"
)

// Request is a GraphQL request as a client sends it.
type Request struct {
	Query         string         `json:"query"`
	OperationName string         `json:"operationName"`
	Variables     map[string]any `json:"variables"`
}

// Operation is a request parsed, validated and ready to execute.
type Operation struct {
	Name string
	Kind string

	root  Type
	query *query
}

// Schema is an executable GraphQL schema.
type Schema struct {
	Query        Type
	Mutation     Type
	Subscription Type

	once sync.Once
	ast  *ast.Schema
	err  error
}

// Prepare parses and validates a request.
func (s *Schema) Prepare(req Request) (*Operation, error) {
	query, err := s.parse(req.Query, req.Variables, req.OperationName)
	if err != nil {
		return nil, err
	}

	op := &Operation{Name: query.Name, Kind: query.Kind, query: query}
	switch query.Kind {
	case "mutation":
		op.root = s.Mutation
	case "subscription":
		op.root = s.Subscription
	default:
		op.root = s.Query
	}
	if err := prepare(op.root, query.SelectionSet); err != nil {
		return nil, err
	}
	return op, nil
}

// Execute runs the operation, returning its data.
func (op *Operation) Execute(ctx context.Context) (any, error) {
	return execute(ctx, op.root, nil, op.query)
}
