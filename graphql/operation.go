package graphql

import (
	"context"
	"sync"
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
	query *Query
}

// Schema is an executable GraphQL schema.
type Schema struct {
	Query        Type
	Mutation     Type
	Subscription Type

	once      sync.Once
	validator *Validator
	err       error
}

// Prepare parses and validates a request.
func (s *Schema) Prepare(req Request) (*Operation, error) {
	s.once.Do(func() { s.validator, s.err = NewValidator(s) })
	if s.err != nil {
		return nil, s.err
	}

	query, err := s.validator.Parse(req.Query, req.Variables, req.OperationName)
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
	if err := PrepareQuery(context.Background(), op.root, query.SelectionSet); err != nil {
		return nil, err
	}
	return op, nil
}

// Execute runs the operation, returning its data.
func (op *Operation) Execute(ctx context.Context) (any, error) {
	return Execute(ctx, op.root, nil, op.query)
}
