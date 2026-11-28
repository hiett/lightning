package graphql

import (
	"context"
	"testing"

	"github.com/hiett/lightning/internal/snapshotter"
	"github.com/stretchr/testify/require"
)

type (
	Query         = query
	Selection     = selection
	SelectionSet  = selectionSet
	Fragment      = fragment
	Directive     = directive
	Response      = response
	ResponseError = responseError
	MultiError    = multiError
	PathError     = pathError
)

var (
	Parse                   = parse
	MustParse               = mustParse
	ParseOperation          = parseOperation
	PrepareQuery            = prepareQuery
	Execute                 = execute
	FlattenAll              = flattenAll
	ASTSchema               = buildASTSchema
	NewResponse             = newResponse
	NewRequestErrorResponse = newRequestErrorResponse
	AsResponseErrors        = asResponseErrors
	IsSanitized             = isSanitized
	NewSafeError            = newSafeError
	WrapAsSafeError         = wrapAsSafeError
)

func PathErrorInit(inner error, path []any) error {
	return &pathError{inner: inner, path: path}
}

type Validator struct{ schema *Schema }

func NewValidator(schema *Schema) (*Validator, error) {
	schema.once.Do(func() { schema.ast, schema.err = buildASTSchema(schema) })
	return &Validator{schema: schema}, schema.err
}

func (v *Validator) Parse(source string, vars map[string]any, operationName string) (*Query, error) {
	return v.schema.parse(source, vars, operationName)
}

type ExecutorWrapper struct{}

func NewExecutorWrapper(*testing.T) *ExecutorWrapper { return &ExecutorWrapper{} }

func NewExecutorWrapperWithoutExactErrorMatch(*testing.T) *ExecutorWrapper {
	return &ExecutorWrapper{}
}

func (*ExecutorWrapper) Execute(ctx context.Context, typ Type, source any, q *Query) (any, error) {
	return execute(ctx, typ, source, q)
}

type Snapshotter struct {
	*snapshotter.Snapshotter
	t      *testing.T
	schema *Schema
}

func NewSnapshotter(t *testing.T, schema *Schema) *Snapshotter {
	return &Snapshotter{Snapshotter: snapshotter.New(t), t: t, schema: schema}
}

type SnapshotOption func(*bool)

func RecordError(record *bool) { *record = true }

func (s *Snapshotter) SnapshotQuery(name, source string, opts ...SnapshotOption) {
	var recordError bool
	for _, opt := range opts {
		opt(&recordError)
	}

	q := mustParse(source, nil)
	err := prepareQuery(context.Background(), s.schema.Query, q.SelectionSet)
	if err != nil && recordError {
		s.Snapshot(name, struct{ Error string }{err.Error()})
		return
	}
	require.NoError(s.t, err)

	output, err := execute(context.Background(), s.schema.Query, nil, q)
	name = "batchExecutor:" + name
	if err != nil && recordError {
		s.Snapshot(name, struct{ Error string }{err.Error()})
		return
	}
	require.NoError(s.t, err)
	s.Snapshot(name, output)
}
