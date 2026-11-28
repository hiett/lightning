package lightning_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/stretchr/testify/require"
)

// stamp wraps every string a schema resolves in open and close.
type stamp struct {
	open, close string
	rootField   string

	seen  []string
	calls atomic.Int32
}

func (s *stamp) PluginName() string { return "stamp:" + s.open }

func (s *stamp) Install(b *lightning.Builder) error {
	lightning.Object[PluginInfo](b)
	return nil
}

func (s *stamp) Field(b *lightning.Builder, typeName string, info lightning.FieldInfo, field *graphql.Field) error {
	s.seen = append(s.seen, typeName+"."+info.Name())

	if quiet, _ := info.Meta("stamp.quiet"); quiet == true {
		return nil
	}

	inner := field.Resolve
	field.Resolve = func(ctx context.Context, source, args any) (any, error) {
		s.calls.Add(1)
		result, err := inner(ctx, source, args)
		if text, ok := result.(string); ok {
			return s.open + text + s.close, nil
		}
		return result, err
	}
	return nil
}

func (s *stamp) BeforeBuild(b *lightning.Builder) error {
	names := make([]string, 0, len(b.DeclaredTypes()))
	for _, declared := range b.DeclaredTypes() {
		if declared.IsObject() {
			names = append(names, declared.Name())
			declared.SetMeta("stamp.stamped", true)
		}
	}

	built, err := b.BuiltType(reflect.TypeFor[PluginInfo]())
	if err != nil {
		return err
	}

	b.RootField(lightning.QueryRoot, s.rootField, &graphql.Field{
		Type:        built,
		Description: "What the stamp plugin saw.",
		ParseArguments: func(any) (any, error) {
			return nil, nil
		},
		Resolve: func(ctx context.Context, source, args any) (any, error) {
			return &PluginInfo{Note: strings.Join(names, ",")}, nil
		},
	})
	return nil
}

func (s *stamp) AfterBuild(b *lightning.Builder, schema *graphql.Schema) error {
	if _, ok := schema.Query.(*graphql.Object).Fields[s.rootField]; !ok {
		return fmt.Errorf("the root field this plugin added is missing")
	}
	return nil
}

type PluginInfo struct {
	lightning.Meta `graphql:"PluginInfo" description:"Contributed by a plugin."`

	Note string `description:"Every object type the plugin saw."`
}

type picky struct{ forbidden string }

func (p *picky) PluginName() string { return "picky" }

func (p *picky) BeforeBuild(b *lightning.Builder) error {
	for _, declared := range b.DeclaredTypes() {
		if declared.HasField(p.forbidden) {
			b.Errorf("%s declares %s, which this schema does not allow", declared.Name(), p.forbidden)
		}
	}
	return nil
}

func TestPluginSeam(t *testing.T) {
	first := &stamp{open: "<", close: ">", rootField: "pluginInfo"}
	second := &stamp{open: "[", close: "]", rootField: "otherPluginInfo"}

	b := lightning.New(first, second)

	task := lightning.Object[Task](b)
	task.Attr("shout", func(t *Task) string { return t.Title })
	task.Attr("quiet", func(t *Task) string { return t.Title }).Meta("stamp.quiet", true)

	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
		return &Task{Key: "t1", Title: "One"}, nil
	})

	schema := b.MustBuild()

	sdl := printSchema(t, schema)
	require.Contains(t, sdl, "Contributed by a plugin.")

	got := run(t, schema, `{ pluginInfo { note } task { title shout quiet } }`)

	names := got["pluginInfo"].(map[string]any)["note"].(string)
	require.Contains(t, names, "Task")
	require.Contains(t, names, "PluginInfo")

	task0 := got["task"].(map[string]any)

	// The last plugin installed wraps outermost.
	require.Equal(t, "[<One>]", task0["title"])
	require.Equal(t, "[<One>]", task0["shout"])
	require.Equal(t, "One", task0["quiet"])

	require.Contains(t, first.seen, "Task.title")
	require.Contains(t, first.seen, "Task.shout")
	require.Contains(t, first.seen, "Query.task")
	require.Greater(t, first.calls.Load(), int32(0))
}

func TestPluginCanRefuseASchema(t *testing.T) {
	b := lightning.New(&picky{forbidden: "title"})
	lightning.Object[Task](b)
	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
		return nil, nil
	})

	_, err := b.Build()
	require.ErrorContains(t, err, "Task declares title, which this schema does not allow")
}

func TestPluginErrorsNameThePlugin(t *testing.T) {
	b := lightning.New(&broken{})
	lightning.Object[Task](b)
	b.Query().Field("task", func(ctx context.Context, _ *lightning.Root) (*Task, error) {
		return nil, nil
	})

	_, err := b.Build()
	require.ErrorContains(t, err, "plugin broken")
	require.ErrorContains(t, err, "cannot do its job")
}

type broken struct{}

func (b *broken) PluginName() string                   { return "broken" }
func (b *broken) BeforeBuild(*lightning.Builder) error { return fmt.Errorf("cannot do its job") }
