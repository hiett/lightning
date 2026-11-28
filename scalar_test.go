package lightning_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/stretchr/testify/require"
)

type JSON json.RawMessage

func registerJSON(b *lightning.Builder) {
	lightning.Scalar(b, "JSON",
		func(j JSON) (any, error) {
			var v any
			return v, json.Unmarshal(j, &v)
		},
		func(v any) (JSON, error) {
			raw, err := json.Marshal(v)
			return JSON(raw), err
		})
}

type Job struct {
	Args  JSON
	Extra *JSON
	Steps []JSON
}

type RunJobInput struct {
	Args *JSON
}

type echoJSONArgs struct {
	Args JSON
}

type runJobArgs struct {
	Input RunJobInput
}

func runWith(t *testing.T, schema *graphql.Schema, query string, variables map[string]any) map[string]any {
	t.Helper()
	op, err := schema.Prepare(graphql.Request{Query: query, Variables: variables})
	require.NoError(t, err)
	result, err := op.Execute(context.Background())
	require.NoError(t, err)
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(encoded, &out))
	return out
}

func TestASliceScalarFieldIsTheScalar(t *testing.T) {
	b := lightning.New()
	registerJSON(b)
	lightning.Object[Job](b)
	b.Query().Field("job", func(ctx context.Context, _ *lightning.Root) (*Job, error) {
		extra := JSON(`[1, 2]`)
		return &Job{Args: JSON(`{"a": 1}`), Extra: &extra, Steps: []JSON{JSON(`"one"`), JSON(`{"two": true}`)}}, nil
	})
	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "scalar JSON")
	require.Contains(t, sdl, "  args: JSON!\n")
	require.Contains(t, sdl, "  extra: JSON\n")
	require.Contains(t, sdl, "  steps: [JSON!]!\n")

	got := run(t, schema, `{ job { args extra steps } }`)
	require.Equal(t, map[string]any{
		"args":  map[string]any{"a": 1.0},
		"extra": []any{1.0, 2.0},
		"steps": []any{"one", map[string]any{"two": true}},
	}, got["job"])
}

func TestASliceScalarArgumentDecodesThroughTheScalar(t *testing.T) {
	b := lightning.New()
	registerJSON(b)
	b.Query().FieldArgs("echo", func(ctx context.Context, _ *lightning.Root, args echoJSONArgs) (string, error) {
		return string(args.Args), nil
	})
	b.Query().FieldArgs("run", func(ctx context.Context, _ *lightning.Root, args runJobArgs) (string, error) {
		return string(*args.Input.Args), nil
	})
	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "args: JSON!")
	require.Contains(t, sdl, "input RunJobInput {\n  args: JSON\n}")

	got := runWith(t, schema, `query ($args: JSON!, $input: RunJobInput!) { echo(args: $args) run(input: $input) }`, map[string]any{
		"args":  map[string]any{"a": 1},
		"input": map[string]any{"args": map[string]any{"b": []any{true}}},
	})
	require.Equal(t, `{"a":1}`, got["echo"])
	require.Equal(t, `{"b":[true]}`, got["run"])
}

type Tags []string

type taggedArgs struct {
	Tags Tags
}

type Tagged struct {
	Tags Tags
}

func TestAScalarShapeClaimingASliceIsTheScalar(t *testing.T) {
	b := lightning.New()
	b.ScalarShapes(func(goType reflect.Type) *lightning.ScalarBinding {
		if goType != reflect.TypeFor[Tags]() {
			return nil
		}
		return &lightning.ScalarBinding{
			Name:   "Tags",
			Encode: func(v any) (any, error) { return strings.Join(v.(Tags), ","), nil },
			Decode: func(v any) (any, error) { return Tags(strings.Split(v.(string), ",")), nil },
		}
	})
	lightning.Object[Tagged](b)
	b.Query().Field("tagged", func(ctx context.Context, _ *lightning.Root) (*Tagged, error) {
		return &Tagged{Tags: Tags{"a", "b"}}, nil
	})
	b.Query().FieldArgs("count", func(ctx context.Context, _ *lightning.Root, args taggedArgs) (int, error) {
		return len(args.Tags), nil
	})
	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "  tags: Tags!\n")
	require.Contains(t, sdl, "count(tags: Tags!): Int!")

	got := run(t, schema, `{ tagged { tags } count(tags: "x,y,z") }`)
	require.Equal(t, map[string]any{"tags": "a,b"}, got["tagged"])
	require.Equal(t, 3.0, got["count"])
}

type Lists struct {
	Raw   []byte
	Names []string
	Tasks []*Task
}

type listArgs struct {
	Raw   []byte
	Names []string
}

func TestUnregisteredSlicesAreStillListsAndBytes(t *testing.T) {
	b := lightning.New()
	registerJSON(b)
	lightning.Object[Task](b)
	lightning.Object[Lists](b)
	b.Query().Field("lists", func(ctx context.Context, _ *lightning.Root) (*Lists, error) {
		return &Lists{Raw: []byte("hi"), Names: []string{"a"}, Tasks: []*Task{{Title: "t"}, nil}}, nil
	})
	b.Query().FieldArgs("echo", func(ctx context.Context, _ *lightning.Root, args listArgs) (string, error) {
		return string(args.Raw) + strings.Join(args.Names, ""), nil
	})
	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "  raw: Bytes!\n")
	require.Contains(t, sdl, "  names: [String!]!\n")
	require.Contains(t, sdl, "  tasks: [Task]!\n")
	require.Contains(t, sdl, "echo(names: [String!]!, raw: Bytes!): String!")

	got := run(t, schema, `{ lists { raw names tasks { title } } echo(raw: "aGk=", names: ["!", "?"]) }`)
	require.Equal(t, map[string]any{"raw": "aGk=", "names": []any{"a"}, "tasks": []any{map[string]any{"title": "t"}, nil}}, got["lists"])
	require.Equal(t, "hi!?", got["echo"])
}
