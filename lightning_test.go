package lightning_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/stretchr/testify/require"
)

type Task struct {
	lightning.Meta `graphql:"Task" description:"A unit of work."`

	Key   string  `graphql:"-"`
	Title string  `description:"What needs doing."`
	Done  bool    `description:"Whether it has been done."`
	Notes *string `description:"Anything else worth saying."`
}

type User struct {
	lightning.Meta `description:"A person."`

	Key  string `graphql:"-"`
	Name string `description:"Their display name."`
}

func run(t *testing.T, schema *graphql.Schema, query string) map[string]any {
	t.Helper()

	op, err := schema.Prepare(graphql.Request{Query: query})
	require.NoError(t, err)
	result, err := op.Execute(context.Background())
	require.NoError(t, err)

	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(encoded, &out))
	return out
}

func TestPlainTypeNeedsNoFieldDeclarations(t *testing.T) {
	b := lightning.New()
	lightning.Object[Task](b)

	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
		return &Task{Key: "t1", Title: "Write the schema", Done: true}, nil
	})

	schema := b.MustBuild()

	sdl, err := graphql.PrintSchema(schema)
	require.NoError(t, err)

	require.Contains(t, sdl, "A unit of work.")
	require.Contains(t, sdl, "What needs doing.")
	require.Contains(t, sdl, "title: String!")
	require.Contains(t, sdl, "done: Boolean!")
	require.Contains(t, sdl, "notes: String\n", "a *string field is nullable")
	require.NotContains(t, sdl, "key:", "a graphql:\"-\" field is not exposed")

	got := run(t, schema, `{ task { title done } }`)
	require.Equal(t, map[string]any{"task": map[string]any{"title": "Write the schema", "done": true}}, got)
}

func TestNullabilityFollowsTheGoType(t *testing.T) {
	type Shapes struct {
		Plain    string    `description:"non-null"`
		Pointer  *string   `description:"nullable"`
		List     []string  `description:"non-null list of non-null"`
		PtrElems []*string `description:"non-null list of nullable"`
		PtrList  *[]string `description:"nullable list of non-null"`
	}

	b := lightning.New()
	lightning.Object[Shapes](b)
	b.Query().Field("shapes", func(ctx context.Context, _ *lightning.Root) (*Shapes, error) {
		return &Shapes{}, nil
	})

	sdl, err := graphql.PrintSchema(b.MustBuild())
	require.NoError(t, err)

	for _, want := range []string{
		"plain: String!",
		"pointer: String",
		"list: [String!]!",
		"ptrElems: [String]!",
		"ptrList: [String!]",
	} {
		require.Contains(t, sdl, want, "printed schema:\n%s", sdl)
	}
}

func TestFieldTypeComesFromTheResolver(t *testing.T) {
	b := lightning.New()
	user := lightning.Object[User](b)
	lightning.Object[Task](b)

	user.Field("topTask", func(ctx context.Context, u *User) (*Task, error) {
		return &Task{Title: "top"}, nil
	})
	user.Field("tasks", func(ctx context.Context, u *User) ([]*Task, error) {
		return []*Task{{Title: "one"}, {Title: "two"}}, nil
	})
	user.Attr("shoutName", func(u *User) string { return strings.ToUpper(u.Name) })

	b.Query().Field("viewer", func(ctx context.Context, _ *lightning.Root) (*User, error) {
		return &User{Key: "u1", Name: "Ada"}, nil
	})

	schema := b.MustBuild()

	sdl, err := graphql.PrintSchema(schema)
	require.NoError(t, err)
	require.Contains(t, sdl, "topTask: Task\n")
	require.Contains(t, sdl, "tasks: [Task]!")
	require.Contains(t, sdl, "shoutName: String!")

	got := run(t, schema, `{ viewer { name shoutName topTask { title } tasks { title } } }`)
	viewer := got["viewer"].(map[string]any)
	require.Equal(t, "Ada", viewer["name"])
	require.Equal(t, "ADA", viewer["shoutName"])
	require.Equal(t, map[string]any{"title": "top"}, viewer["topTask"])
	require.Len(t, viewer["tasks"], 2)
}

func TestUnregisteredTypeIsNamed(t *testing.T) {
	b := lightning.New()
	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
		return nil, nil
	})

	_, err := b.Build()
	require.Error(t, err)
	require.Contains(t, err.Error(), "Task is not registered")
	require.Contains(t, err.Error(), "lightning.Object")
}

func TestFieldNameDerivation(t *testing.T) {
	type Names struct {
		Title      string
		OwnerID    string
		ID         string
		HTTPServer string
		URL        string
	}

	b := lightning.New()
	lightning.Object[Names](b)
	b.Query().Field("names", func(ctx context.Context, _ *lightning.Root) (*Names, error) {
		return nil, nil
	})

	sdl, err := graphql.PrintSchema(b.MustBuild())
	require.NoError(t, err)

	for _, want := range []string{"title:", "ownerId:", "id:", "httpServer:", "url:"} {
		require.Contains(t, sdl, want, "printed schema:\n%s", sdl)
	}
	require.NotContains(t, sdl, "ownerID:", "OwnerID used to become ownerID, which is neither Go's spelling nor GraphQL's")
}

func TestFieldNameSpellings(t *testing.T) {
	type Spellings struct {
		Title      string
		OwnerID    string
		ID         string
		HTTPServer string
		URL        string
		UserURL    string
		A          string
		IDs        string
	}

	b := lightning.New()
	lightning.Object[Spellings](b)
	b.Query().Field("s", func(ctx context.Context, _ *lightning.Root) (*Spellings, error) { return nil, nil })

	sdl, err := graphql.PrintSchema(b.MustBuild())
	require.NoError(t, err)

	for _, want := range []string{
		"title: String!", "ownerId: String!", "id: String!",
		"httpServer: String!", "url: String!", "userUrl: String!",
		"a: String!", "iDs: String!",
	} {
		require.Contains(t, sdl, want, "printed schema:\n%s", sdl)
	}
}

func runErr(t *testing.T, schema *graphql.Schema, query string) (any, error) {
	t.Helper()

	op, err := schema.Prepare(graphql.Request{Query: query})
	if err != nil {
		return nil, err
	}
	return op.Execute(context.Background())
}

func printSchema(t *testing.T, schema *graphql.Schema) string {
	t.Helper()

	sdl, err := graphql.PrintSchema(schema)
	require.NoError(t, err)
	return sdl
}

func TestNullableListsResolveToNull(t *testing.T) {
	b := lightning.New()
	lightning.Object[Task](b)

	query := b.Query()
	query.Field("maybeTitles", func(ctx context.Context, _ *lightning.Root) (*[]string, error) {
		return nil, nil
	})
	query.Field("titles", func(ctx context.Context, _ *lightning.Root) (*[]string, error) {
		titles := []string{"one", "two"}
		return &titles, nil
	})
	query.Field("maybeTasks", func(ctx context.Context, _ *lightning.Root) (*[]*Task, error) {
		return nil, nil
	})

	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "maybeTitles: [String!]\n")
	require.Contains(t, sdl, "maybeTasks: [Task]\n")

	got := run(t, schema, `{ maybeTitles titles maybeTasks { title } }`)
	require.Nil(t, got["maybeTitles"])
	require.Equal(t, []any{"one", "two"}, got["titles"])
	require.Nil(t, got["maybeTasks"])
}

func TestReservedFieldNamesAreRejected(t *testing.T) {
	for _, name := range []string{"__typename"} {
		t.Run(name, func(t *testing.T) {
			b := lightning.New()
			lightning.Object[Task](b).Attr(name, func(t *Task) string { return "nope" })
			b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
				return nil, nil
			})

			_, err := b.Build()
			require.ErrorContains(t, err, "which is reserved")
		})
	}
}

type Timestamps struct {
	CreatedBy string
	Revision  int32
}

// Recorded embeds Timestamps after a field of its own, so their indexes differ.
type Recorded struct {
	lightning.Meta `graphql:"Recorded"`

	Name string
	Timestamps
	Note string
}

func TestEmbeddedFieldsArePromoted(t *testing.T) {
	b := lightning.New()
	lightning.Object[Recorded](b)
	b.Query().Field("recorded", func(ctx context.Context, _ *lightning.Root) (*Recorded, error) {
		return &Recorded{
			Name:       "the name",
			Timestamps: Timestamps{CreatedBy: "ada", Revision: 7},
			Note:       "the note",
		}, nil
	})

	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "createdBy: String!")
	require.Contains(t, sdl, "revision: Int!")

	got := run(t, schema, `{ recorded { name createdBy revision note } }`)
	require.Equal(t, map[string]any{
		"name":      "the name",
		"createdBy": "ada",
		"revision":  float64(7),
		"note":      "the note",
	}, got["recorded"])
}

type Money struct {
	Pence int64
}

type Priced struct {
	lightning.Meta `graphql:"Priced"`

	Cost  Money
	Spare *Money
}

type priceArgs struct {
	Cost Money
}

func TestCustomScalar(t *testing.T) {
	b := lightning.New()
	lightning.Scalar[Money](b, "Money",
		func(m Money) (any, error) { return fmt.Sprintf("£%d.%02d", m.Pence/100, m.Pence%100), nil },
		func(value any) (Money, error) {
			text, ok := value.(string)
			if !ok {
				return Money{}, graphql.NewClientError("a Money is written as a string of pence")
			}
			pence, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return Money{}, graphql.NewClientError("%q is not a whole number of pence", text)
			}
			return Money{Pence: pence}, nil
		})

	lightning.Object[Priced](b)
	query := b.Query()
	query.Field("priced", func(ctx context.Context, _ *lightning.Root) (*Priced, error) {
		return &Priced{Cost: Money{Pence: 1250}}, nil
	})
	query.FieldArgs("echo", func(ctx context.Context, _ *lightning.Root, args priceArgs) (Money, error) {
		return args.Cost, nil
	})

	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "scalar Money")
	require.Contains(t, sdl, "cost: Money!")
	require.Contains(t, sdl, "spare: Money\n")

	got := run(t, schema, `{ priced { cost spare } echo(cost: "99") }`)
	require.Equal(t, map[string]any{"cost": "£12.50", "spare": nil}, got["priced"])
	require.Equal(t, "£0.99", got["echo"])

	_, err := schema.Prepare(graphql.Request{Query: `{ echo(cost: "ninety-nine") }`})
	require.Error(t, err)
	require.Contains(t, graphql.SanitizeError(err), `"ninety-nine" is not a whole number of pence`)
}

func TestScalarCannotAlsoBeAType(t *testing.T) {
	b := lightning.New()
	lightning.Object[Priced](b)
	lightning.Scalar[Priced](b, "Priced",
		func(Priced) (any, error) { return nil, nil },
		func(any) (Priced, error) { return Priced{}, nil })
	b.Query().Field("priced", func(ctx context.Context, _ *lightning.Root) (*Priced, error) { return nil, nil })

	_, err := b.Build()
	require.ErrorContains(t, err, "is declared as a type and cannot also be a scalar")
}

func TestHideRemovesStructFields(t *testing.T) {
	b := lightning.New()
	lightning.Object[Task](b).Hide("Done", "Notes")
	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
		return &Task{Title: "One", Done: true}, nil
	})

	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "title: String!")
	require.NotContains(t, sdl, "done:")
	require.NotContains(t, sdl, "notes:")
}

func TestHidingAFieldThatIsNotThereIsReported(t *testing.T) {
	b := lightning.New()
	lightning.Object[Task](b).Hide("done")
	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) { return nil, nil })

	_, err := b.Build()
	require.ErrorContains(t, err, "Task has no field named done to hide")
}

func TestTypeDescriptionAndNameReachTheSchema(t *testing.T) {
	b := lightning.New()
	task := lightning.Object[Task](b).Name("Chore").Describe("Something to get done.")
	require.Equal(t, "Chore", task.GraphQLName())

	b.Query().Field("chore", func(ctx context.Context, _ *lightning.Root) (*Task, error) { return nil, nil })

	sdl := printSchema(t, b.MustBuild())
	require.Contains(t, sdl, "type Chore {")
	require.Contains(t, sdl, "Something to get done.")
	require.NotContains(t, sdl, "type Task {")
}

func TestNullableOverridesTheGoType(t *testing.T) {
	b := lightning.New()
	lightning.Object[Task](b).
		Attr("maybeTitle", func(t *Task) string { return t.Title }).
		Nullable()
	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
		return &Task{Title: "One"}, nil
	})

	schema := b.MustBuild()
	require.Contains(t, printSchema(t, schema), "maybeTitle: String\n")
	require.Equal(t, "One", run(t, schema, `{ task { maybeTitle } }`)["task"].(map[string]any)["maybeTitle"])
}
