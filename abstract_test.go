package lightning_test

import (
	"context"
	"strings"
	"testing"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/stretchr/testify/require"
)

type Actor interface {
	DisplayName() string
}

type Person struct {
	lightning.Meta `description:"A person."`

	Name  string `description:"Their name."`
	Email string `description:"Where to reach them."`
}

type Squad struct {
	lightning.Meta `description:"A group of people."`

	Name    string `description:"The squad's name."`
	Members int32  `description:"How many people are in it."`
}

func (p *Person) DisplayName() string { return p.Name }
func (s *Squad) DisplayName() string  { return s.Name }

func actorSchema(t *testing.T) *graphql.Schema {
	t.Helper()

	b := lightning.New()

	actor := lightning.Interface[Actor](b)
	actor.Describe("Whoever a task belongs to.")
	actor.Field("displayName", func(ctx context.Context, a Actor) (string, error) {
		return a.DisplayName(), nil
	}).Describe("The name to show.")

	person := lightning.Object[Person](b)
	squad := lightning.Object[Squad](b)

	lightning.Implements(actor, person, func(p *Person) Actor { return p })
	lightning.Implements(actor, squad, func(s *Squad) Actor { return s })

	b.Query().Field("owner", func(ctx context.Context, _ *lightning.Root) (Actor, error) {
		return &Person{Name: "Ada", Email: "ada@example.com"}, nil
	})
	b.Query().Field("owners", func(ctx context.Context, _ *lightning.Root) ([]Actor, error) {
		return []Actor{
			&Person{Name: "Ada", Email: "ada@example.com"},
			&Squad{Name: "Platform", Members: 4},
		}, nil
	})

	return b.MustBuild()
}

func TestInterfaceIsAGoInterface(t *testing.T) {
	schema := actorSchema(t)

	sdl, err := graphql.PrintSchema(schema)
	require.NoError(t, err)
	require.Contains(t, sdl, "interface Actor {")
	require.Contains(t, sdl, "type Person implements Actor {")
	require.Contains(t, sdl, "type Squad implements Actor {")

	got := run(t, schema, `{ owner { __typename displayName ... on Person { email } } }`)
	require.Equal(t, map[string]any{"owner": map[string]any{
		"__typename":  "Person",
		"displayName": "Ada",
		"email":       "ada@example.com",
	}}, got)
}

func TestInterfaceFragments(t *testing.T) {
	schema := actorSchema(t)

	got := run(t, schema, `
	{
		owners {
			__typename
			displayName
			...PersonBits
			... on Squad { members }
		}
	}
	fragment PersonBits on Person { email }`)

	owners := got["owners"].([]any)
	require.Len(t, owners, 2)

	first := owners[0].(map[string]any)
	require.Equal(t, "Person", first["__typename"])
	require.Equal(t, "ada@example.com", first["email"])
	require.NotContains(t, first, "members")

	second := owners[1].(map[string]any)
	require.Equal(t, "Squad", second["__typename"])
	require.Equal(t, float64(4), second["members"])
	require.NotContains(t, second, "email")
}

func TestInterfaceMembershipIsExplicit(t *testing.T) {
	b := lightning.New()

	actor := lightning.Interface[Actor](b)
	actor.Field("displayName", func(ctx context.Context, a Actor) (string, error) {
		return a.DisplayName(), nil
	})

	person := lightning.Object[Person](b)
	lightning.Implements(actor, person, func(p *Person) Actor { return p })

	// Squad satisfies Actor but is never registered as a member.
	lightning.Object[Squad](b)

	b.Query().Field("owner", func(ctx context.Context, _ *lightning.Root) (Actor, error) {
		return &Squad{Name: "Platform"}, nil
	})
	b.Query().Field("squad", func(ctx context.Context, _ *lightning.Root) (*Squad, error) {
		return nil, nil
	})

	schema := b.MustBuild()

	sdl, err := graphql.PrintSchema(schema)
	require.NoError(t, err)
	require.NotContains(t, sdl, "type Squad implements Actor",
		"satisfying a Go interface by accident must not join a GraphQL interface")

	_, err = runErr(t, schema, `{ owner { displayName } }`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "lightning.Implements")
}

func TestInterfaceFieldIsInherited(t *testing.T) {
	sdl, err := graphql.PrintSchema(actorSchema(t))
	require.NoError(t, err)

	require.Contains(t, sdl, "type Person implements Actor {")
	require.Contains(t, sdl, "type Squad implements Actor {")
	require.Equal(t, 3, strings.Count(sdl, "displayName"),
		"once on the interface and once on each member; printed schema:\n%s", sdl)
}

func TestInterfaceContractIsChecked(t *testing.T) {
	type Badge struct {
		lightning.Meta `description:"Has a displayName of the wrong type."`

		DisplayName int32
	}

	b := lightning.New()

	actor := lightning.Interface[Actor](b)
	actor.Field("displayName", func(ctx context.Context, a Actor) (string, error) {
		return a.DisplayName(), nil
	})

	badge := lightning.Object[Badge](b)
	lightning.Implements(actor, badge, func(x *Badge) Actor { return nil })

	b.Query().Field("owner", func(ctx context.Context, _ *lightning.Root) (Actor, error) { return nil, nil })

	_, err := b.Build()
	require.Error(t, err)
	require.Contains(t, err.Error(), "Badge.displayName is Int!")
	require.Contains(t, err.Error(), "the interface Actor declares it as String!")
}

type Shape interface{ isShape() }

type Circle struct {
	lightning.Meta `description:"A circle."`
	Radius         float64
}
type Rect struct {
	lightning.Meta `description:"A rectangle."`
	W, H           float64
}

func (*Circle) isShape() {}
func (*Rect) isShape()   {}

func TestUnion(t *testing.T) {
	b := lightning.New()

	shape := lightning.Union[Shape](b)
	shape.Describe("Something with an area.")

	circle := lightning.Object[Circle](b)
	rect := lightning.Object[Rect](b)
	lightning.Implements(shape, circle, func(c *Circle) Shape { return c })
	lightning.Implements(shape, rect, func(r *Rect) Shape { return r })

	b.Query().Field("shape", func(ctx context.Context, _ *lightning.Root) (Shape, error) {
		return &Circle{Radius: 2}, nil
	})

	schema := b.MustBuild()

	sdl, err := graphql.PrintSchema(schema)
	require.NoError(t, err)
	require.Contains(t, sdl, "union Shape = Circle | Rect")

	got := run(t, schema, `{ shape { __typename ... on Circle { radius } } }`)
	require.Equal(t, map[string]any{"shape": map[string]any{
		"__typename": "Circle",
		"radius":     float64(2),
	}}, got)
}
