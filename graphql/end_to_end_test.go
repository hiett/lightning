package graphql_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/hiett/lightning/internal"
	"github.com/hiett/lightning/internal/testgraphql"
	"github.com/stretchr/testify/assert"
)

// pathInner and pathExpensive nest deeply enough for an error to have a path
// worth printing.
type pathInner struct {
	lightning.Meta `graphql:"inner"`
}

type pathExpensive struct {
	lightning.Meta `graphql:"expensive"`
}

func TestPathError(t *testing.T) {
	b := lightning.New()

	inner := lightning.Object[pathInner](b)
	inner.Field("expensive", func(ctx context.Context, _ *pathInner) (pathExpensive, error) {
		return pathExpensive{}, nil
	})
	inner.Field("inners", func(ctx context.Context, _ *pathInner) ([]pathInner, error) {
		return []pathInner{{}}, nil
	})

	nested := lightning.Object[pathExpensive](b)
	nested.Field("expensives", func(ctx context.Context, _ *pathExpensive) ([]pathExpensive, error) {
		return []pathExpensive{{}}, nil
	})
	nested.Field("err", func(ctx context.Context, _ *pathExpensive) (bool, error) {
		return false, errors.New("no good, bad")
	})

	query := b.Query()
	query.Field("inner", func(ctx context.Context, _ *lightning.Root) (pathInner, error) {
		return pathInner{}, nil
	})
	query.Field("safe", func(ctx context.Context, _ *lightning.Root) (bool, error) {
		return false, graphql.NewSafeError("safe safe")
	})

	builtSchema := b.MustBuild()

	q := graphql.MustParse(`
		{
			inner { inners { expensive { expensives { err } } } }
        }`, nil)

	if err := graphql.PrepareQuery(context.Background(), builtSchema.Query, q.SelectionSet); err != nil {
		t.Error(err)
	}

	e := testgraphql.NewExecutorWrapper(t)
	_, err := e.Execute(context.Background(), builtSchema.Query, nil, q)
	if err == nil || err.Error() != "inner.inners.0.expensive.expensives.0.err: no good, bad" {
		t.Errorf("bad error: %v", err)
	}

	q = graphql.MustParse(`
		{
			safe
		}`, nil)

	if err := graphql.PrepareQuery(context.Background(), builtSchema.Query, q.SelectionSet); err != nil {
		t.Error(err)
	}

	e = testgraphql.NewExecutorWrapper(t)
	_, err = e.Execute(context.Background(), builtSchema.Query, nil, q)
	// A client-safe error is decorated with its path like any other, so that a
	// client can tell which field failed; the message is recoverable from it.
	if err == nil || err.Error() != "safe: safe safe" {
		t.Errorf("bad error: %v", err)
	}
	if !graphql.IsSanitized(err) {
		t.Errorf("safe not safe")
	}
	if got := graphql.SanitizeError(err); got != "safe safe" {
		t.Errorf("sanitized message should survive the path decoration, got %q", got)
	}

}

func TestEnum(t *testing.T) {
	b := lightning.New()

	lightning.Enum(b, "enumType", map[string]enumType{
		"firstField":  enumType(1),
		"secondField": enumType(2),
		"thirdField":  enumType(3),
	})
	lightning.Enum(b, "enumType2", map[string]enumType2{
		"this": enumType2(1.2),
		"is":   enumType2(3.2),
		"a":    enumType2(4.3),
		"map":  enumType2(5.3),
	})

	query := b.Query()
	query.FieldArgs("inner", func(ctx context.Context, _ *lightning.Root, args enumArgs) (enumType, error) {
		return args.EnumField, nil
	})
	query.FieldArgs("inner2", func(ctx context.Context, _ *lightning.Root, args enum2Args) (enumType2, error) {
		return args.EnumField2, nil
	})
	query.FieldArgs("optional", func(ctx context.Context, _ *lightning.Root, args optionalEnumArgs) (enumType, error) {
		if args.EnumField != nil {
			return *args.EnumField, nil
		}
		return enumType(4), nil
	})
	query.FieldArgs("pointerret", func(ctx context.Context, _ *lightning.Root, args optionalEnumArgs) (*enumType, error) {
		return args.EnumField, nil
	})

	builtSchema := b.MustBuild()

	q := graphql.MustParse(`
		{
			inner(enumField: firstField)
		}
		`, nil)
	if err := graphql.PrepareQuery(context.Background(), builtSchema.Query, q.SelectionSet); err != nil {
		t.Error(err)
	}

	e := testgraphql.NewExecutorWrapper(t)
	val, err := e.Execute(context.Background(), builtSchema.Query, nil, q)
	assert.Nil(t, err)
	assert.Equal(t, map[string]interface{}{
		"inner": "firstField",
	}, internal.AsJSON(val))

	q = graphql.MustParse(`
		{
			inner2(enumField2: this)
		}
		`, nil)
	if err := graphql.PrepareQuery(context.Background(), builtSchema.Query, q.SelectionSet); err != nil {
		t.Error(err)
	}

	e = testgraphql.NewExecutorWrapper(t)
	val, err = e.Execute(context.Background(), builtSchema.Query, nil, q)
	assert.Nil(t, err)
	assert.Equal(t, map[string]interface{}{
		"inner2": "this",
	}, internal.AsJSON(val))

	q = graphql.MustParse(`
		{
			inner(enumField: wrongField)
		}
		`, nil)
	if err := graphql.PrepareQuery(context.Background(), builtSchema.Query, q.SelectionSet); err == nil {
		t.Error(err)
	}

	q = graphql.MustParse(`
		{
			optional(enumField: firstField)
		}
		`, nil)
	if err := graphql.PrepareQuery(context.Background(), builtSchema.Query, q.SelectionSet); err != nil {
		t.Error(err)
	}

	e = testgraphql.NewExecutorWrapper(t)
	val, err = e.Execute(context.Background(), builtSchema.Query, nil, q)
	assert.Nil(t, err)
	assert.Equal(t, map[string]interface{}{
		"optional": "firstField",
	}, internal.AsJSON(val))

	q = graphql.MustParse(`
		{
			pointerret(enumField: firstField)
		}
		`, nil)
	if err := graphql.PrepareQuery(context.Background(), builtSchema.Query, q.SelectionSet); err != nil {
		t.Error(err)
	}

	e = testgraphql.NewExecutorWrapper(t)
	val, err = e.Execute(context.Background(), builtSchema.Query, nil, q)
	assert.Nil(t, err)
	// A pointer to an enum resolves to the enum's name, as the value form does.
	// The old builder gave a *enumType field a plain number type, so the same
	// value came back as 1 through one field and "firstField" through another.
	assert.Equal(t, map[string]interface{}{
		"pointerret": "firstField",
	}, internal.AsJSON(val))

}

type enumType int32
type enumType2 float64

type enumArgs struct{ EnumField enumType }
type enum2Args struct{ EnumField2 enumType2 }
type optionalEnumArgs struct{ EnumField *enumType }

func verifyArgumentOption(t *testing.T, query graphql.Type, queryString string, variables map[string]interface{}, expectedResult string) {
	q := graphql.MustParse(queryString, variables)

	if err := graphql.PrepareQuery(context.Background(), query, q.SelectionSet); err != nil {
		t.Error(err)
	}

	e := testgraphql.NewExecutorWrapper(t)
	result, err := e.Execute(context.Background(), query, nil, q)
	if err != nil {
		t.Error(err)
	}

	if !reflect.DeepEqual(internal.AsJSON(result), internal.ParseJSON(expectedResult)) {
		t.Error(internal.AsJSON(result))
	}
}

// TestArgumentOptionality tests that optional arguments can be omitted from
// query variables and that mandatory arguments must be included.
func TestArgumentOptionality(t *testing.T) {
	b := lightning.New()
	query := b.Query()

	query.FieldArgs("optional", func(ctx context.Context, _ *lightning.Root, args optionalIntArgs) (int64, error) {
		if args.X != nil {
			return *args.X, nil
		}
		return -1, nil
	})
	query.FieldArgs("mandatory", func(ctx context.Context, _ *lightning.Root, args mandatoryIntArgs) (int64, error) {
		return args.X, nil
	})

	builtSchema := b.MustBuild()
	emptyVariables := map[string]interface{}{}
	filledVariables := map[string]interface{}{
		"testArg": float64(5),
	}

	// An optional argument that is passed in returns successfully.
	verifyArgumentOption(t, builtSchema.Query, `
		query getOptional($testArg: Int64) {
			optional(x: $testArg)
		}`, filledVariables, `{"optional": "5"}`)

	// An optional argument that is omitted returns successfully.
	verifyArgumentOption(t, builtSchema.Query, `
			query getOptional($testArg: Int64) {
				optional(x: $testArg)
			}`, emptyVariables, `{"optional": "-1"}`)

	// A mandatory argument that is passed in returns successfully.
	verifyArgumentOption(t, builtSchema.Query, `
		query getMandatory($testArg: Int64!) {
			mandatory(x: $testArg)
		}`, filledVariables, `{"mandatory": "5"}`)
}

type optionalIntArgs struct{ X *int64 }
type mandatoryIntArgs struct{ X int64 }
