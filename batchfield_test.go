package lightning_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/stretchr/testify/require"
)

type Owner struct {
	lightning.Meta `description:"Someone a task belongs to."`

	Name string `description:"Their name."`
}

func listSchema(t *testing.T, declare func(task *lightning.Type[Task])) *lightning.Builder {
	t.Helper()

	b := lightning.New()
	lightning.Object[Owner](b)
	task := lightning.Object[Task](b)
	declare(task)

	b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]*Task, error) {
		return []*Task{
			{Key: "t1", Title: "One"},
			{Key: "t2", Title: "Two"},
			{Key: "t3", Title: "Three"},
		}, nil
	})

	return b
}

func TestBatchResolvesEveryParentAtOnce(t *testing.T) {
	var calls atomic.Int32

	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.Batch("owner", func(ctx context.Context, tasks []*Task) ([]*Owner, error) {
			calls.Add(1)
			out := make([]*Owner, len(tasks))
			for i, task := range tasks {
				out[i] = &Owner{Name: "owner of " + task.Key}
			}
			return out, nil
		}).Describe("Who it belongs to.")
	})

	schema := b.MustBuild()

	got := run(t, schema, `{ tasks { key: title owner { name } } }`)
	tasks := got["tasks"].([]any)
	require.Len(t, tasks, 3)
	for i, want := range []string{"owner of t1", "owner of t2", "owner of t3"} {
		owner := tasks[i].(map[string]any)["owner"].(map[string]any)
		require.Equal(t, want, owner["name"])
	}

	require.Equal(t, int32(1), calls.Load(), "three parents should have cost one call")
}

func TestBatchTakesItsTypeFromTheResolver(t *testing.T) {
	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.Batch("nullableOwner", func(ctx context.Context, tasks []*Task) ([]*Owner, error) {
			return make([]*Owner, len(tasks)), nil
		})
		task.Batch("wordCount", func(ctx context.Context, tasks []*Task) ([]int32, error) {
			return make([]int32, len(tasks)), nil
		})
	})

	sdl := printSchema(t, b.MustBuild())
	require.Contains(t, sdl, "nullableOwner: Owner\n")
	require.Contains(t, sdl, "wordCount: Int!\n")
}

func TestBatchFillsNullsForMissingResults(t *testing.T) {
	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.Batch("owner", func(ctx context.Context, tasks []*Task) ([]*Owner, error) {
			out := make([]*Owner, len(tasks))
			for i, task := range tasks {
				if task.Key == "t2" {
					continue
				}
				out[i] = &Owner{Name: task.Key}
			}
			return out, nil
		})
	})

	got := run(t, b.MustBuild(), `{ tasks { owner { name } } }`)
	tasks := got["tasks"].([]any)
	require.Equal(t, "t1", tasks[0].(map[string]any)["owner"].(map[string]any)["name"])
	require.Nil(t, tasks[1].(map[string]any)["owner"])
	require.Equal(t, "t3", tasks[2].(map[string]any)["owner"].(map[string]any)["name"])
}

func TestLoadDeduplicatesKeys(t *testing.T) {
	var asked [][]string

	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.Load("owner",
			func(t *Task) string {
				if t.Key == "t3" {
					return "someone-else"
				}
				return "shared"
			},
			lightning.NewLoader(func(ctx context.Context, keys []string) (map[string]*Owner, error) {
				asked = append(asked, keys)
				out := map[string]*Owner{}
				for _, key := range keys {
					out[key] = &Owner{Name: key}
				}
				return out, nil
			}))
	})

	got := run(t, b.MustBuild(), `{ tasks { owner { name } } }`)
	tasks := got["tasks"].([]any)

	require.Equal(t, [][]string{{"shared", "someone-else"}}, asked)
	require.Equal(t, "shared", tasks[0].(map[string]any)["owner"].(map[string]any)["name"])
	require.Equal(t, "shared", tasks[1].(map[string]any)["owner"].(map[string]any)["name"])
	require.Equal(t, "someone-else", tasks[2].(map[string]any)["owner"].(map[string]any)["name"])
}

func TestBatchArgsPassesTheSelectionsArguments(t *testing.T) {
	type PrefixArgs struct {
		Prefix string `description:"What to put in front."`
	}

	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.BatchArgs("label", func(ctx context.Context, tasks []*Task, args PrefixArgs) ([]string, error) {
			out := make([]string, len(tasks))
			for i, task := range tasks {
				out[i] = args.Prefix + task.Key
			}
			return out, nil
		})
	})

	got := run(t, b.MustBuild(), `{ tasks { label(prefix: "#") } }`)
	tasks := got["tasks"].([]any)
	require.Equal(t, "#t1", tasks[0].(map[string]any)["label"])
	require.Equal(t, "#t3", tasks[2].(map[string]any)["label"])
}

func TestBatchReportsAMisalignedResult(t *testing.T) {
	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.Batch("owner", func(ctx context.Context, tasks []*Task) ([]*Owner, error) {
			return []*Owner{{Name: "only one"}}, nil
		})
	})

	_, err := runErr(t, b.MustBuild(), `{ tasks { owner { name } } }`)
	require.ErrorContains(t, err, "Task.owner: the batch resolver was given 3 parents and returned 1 results")
}

func TestBatchErrorsReachTheCaller(t *testing.T) {
	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.Batch("owner", func(ctx context.Context, tasks []*Task) ([]*Owner, error) {
			return nil, fmt.Errorf("the owner store is down")
		})
	})

	_, err := runErr(t, b.MustBuild(), `{ tasks { owner { name } } }`)
	require.ErrorContains(t, err, "the owner store is down")
}

// bothWays runs query against listSchema with the field declare adds.
func bothWays(t *testing.T, declare func(task *lightning.Type[Task]) *lightning.Field, query string) map[string]any {
	t.Helper()

	build := func(batched bool) *graphql.Schema {
		b := listSchema(t, func(task *lightning.Type[Task]) {
			declare(task)
		})
		return b.MustBuild()
	}

	return run(t, build(true), query)
}

func bothWaysErr(t *testing.T, declare func(task *lightning.Type[Task]) *lightning.Field, query string) error {
	t.Helper()

	build := func(batched bool) *graphql.Schema {
		b := listSchema(t, func(task *lightning.Type[Task]) {
			declare(task)
		})
		return b.MustBuild()
	}

	_, err := runErr(t, build(true), query)
	require.Error(t, err)
	return err
}

func TestBatchPanicBecomesAnError(t *testing.T) {
	err := bothWaysErr(t, func(task *lightning.Type[Task]) *lightning.Field {
		return task.Batch("probe", func(ctx context.Context, tasks []*Task) ([]string, error) {
			panic("bad times")
		})
	}, `{ tasks { probe } }`)
	require.ErrorContains(t, err, "bad times")
}

func TestBatchNullableResults(t *testing.T) {
	got := bothWays(t, func(task *lightning.Type[Task]) *lightning.Field {
		return task.Batch("probe", func(ctx context.Context, tasks []*Task) ([]*string, error) {
			out := make([]*string, len(tasks))
			for i, task := range tasks {
				if task.Key == "t2" {
					continue
				}
				value := "probed " + task.Key
				out[i] = &value
			}
			return out, nil
		})
	}, `{ tasks { probe } }`)

	tasks := got["tasks"].([]any)
	require.Equal(t, "probed t1", tasks[0].(map[string]any)["probe"])
	require.Nil(t, tasks[1].(map[string]any)["probe"])
	require.Equal(t, "probed t3", tasks[2].(map[string]any)["probe"])
}

type probeStatus int32

const (
	probeOK probeStatus = iota
	probeBad
)

func TestBatchEnumResults(t *testing.T) {
	build := func(batched bool) *graphql.Schema {
		b := lightning.New()
		lightning.Enum(b, "ProbeStatus", map[string]probeStatus{"ok": probeOK, "bad": probeBad})
		task := lightning.Object[Task](b)
		task.Batch("probe", func(ctx context.Context, tasks []*Task) ([]probeStatus, error) {
			out := make([]probeStatus, len(tasks))
			for i, task := range tasks {
				if task.Key == "t2" {
					out[i] = probeBad
				}
			}
			return out, nil
		})
		b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]*Task, error) {
			return []*Task{{Key: "t1"}, {Key: "t2"}}, nil
		})
		return b.MustBuild()
	}

	for _, batched := range []bool{true} {
		got := run(t, build(batched), `{ tasks { probe } }`)
		tasks := got["tasks"].([]any)
		require.Equal(t, "ok", tasks[0].(map[string]any)["probe"])
		require.Equal(t, "bad", tasks[1].(map[string]any)["probe"])
	}
}

func TestBatchObjectAndListResults(t *testing.T) {
	got := bothWays(t, func(task *lightning.Type[Task]) *lightning.Field {
		return task.Batch("probe", func(ctx context.Context, tasks []*Task) ([]*Owner, error) {
			out := make([]*Owner, len(tasks))
			for i, task := range tasks {
				out[i] = &Owner{Name: task.Key}
			}
			return out, nil
		})
	}, `{ tasks { probe { name } } }`)
	require.Equal(t, "t1", got["tasks"].([]any)[0].(map[string]any)["probe"].(map[string]any)["name"])

	got = bothWays(t, func(task *lightning.Type[Task]) *lightning.Field {
		return task.Batch("labels", func(ctx context.Context, tasks []*Task) ([][]string, error) {
			out := make([][]string, len(tasks))
			for i, task := range tasks {
				out[i] = []string{task.Key, task.Title}
			}
			return out, nil
		})
	}, `{ tasks { labels } }`)
	require.Equal(t, []any{"t1", "One"}, got["tasks"].([]any)[0].(map[string]any)["labels"])
}

func TestBatchIsNotCalledForAnEmptyList(t *testing.T) {
	build := func(batched bool) *graphql.Schema {
		b := lightning.New()
		task := lightning.Object[Task](b)
		task.Batch("probe", func(ctx context.Context, tasks []*Task) ([]string, error) {
			require.Fail(t, "the resolver should not have been called")
			return nil, nil
		})
		b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]*Task, error) {
			return []*Task{}, nil
		})
		return b.MustBuild()
	}

	for _, batched := range []bool{true} {
		got := run(t, build(batched), `{ tasks { probe } }`)
		require.Empty(t, got["tasks"])
	}
}

func TestBatchOverAValueList(t *testing.T) {
	b := lightning.New()
	task := lightning.Object[Task](b)
	task.Batch("probe", func(ctx context.Context, tasks []*Task) ([]string, error) {
		out := make([]string, len(tasks))
		for i, task := range tasks {
			out[i] = "probed " + task.Title
		}
		return out, nil
	})
	b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]Task, error) {
		return []Task{{Key: "t1", Title: "One"}, {Key: "t2", Title: "Two"}}, nil
	})

	got := run(t, b.MustBuild(), `{ tasks { probe } }`)
	tasks := got["tasks"].([]any)
	require.Equal(t, "probed One", tasks[0].(map[string]any)["probe"])
	require.Equal(t, "probed Two", tasks[1].(map[string]any)["probe"])
}

func TestBatchNonNullOverride(t *testing.T) {
	b := listSchema(t, func(task *lightning.Type[Task]) {
		task.Batch("probe", func(ctx context.Context, tasks []*Task) ([]*Owner, error) {
			return make([]*Owner, len(tasks)), nil
		}).NonNull()
	})

	sdl := printSchema(t, b.MustBuild())
	require.Contains(t, sdl, "probe: Owner!\n")
}
