package lightning_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hiett/lightning"
	"github.com/stretchr/testify/require"
)

type fetchLog struct {
	mu    sync.Mutex
	calls [][]string
}

func (f *fetchLog) users(ctx context.Context, ids []string) (map[string]*User, error) {
	f.mu.Lock()
	f.calls = append(f.calls, slices.Sorted(slices.Values(ids)))
	f.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	out := map[string]*User{}
	for _, id := range ids {
		if id != "missing" {
			out[id] = &User{Key: id, Name: "user " + id}
		}
	}
	return out, nil
}

func TestLoaderSharesFetchesAcrossFields(t *testing.T) {
	var log fetchLog
	users := lightning.NewLoader(log.users)

	b := lightning.New()
	lightning.Object[User](b)
	task := lightning.Object[Task](b)
	task.Load("owner", func(t *Task) string { return t.Key }, users)
	task.Load("reviewer", func(*Task) string { return "a" }, users)
	b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]*Task, error) {
		return []*Task{{Key: "a"}, {Key: "b"}, {Key: "a"}}, nil
	})

	got := post(t, b.MustBuild(), `{ tasks { owner { name } reviewer { name } } }`)

	require.JSONEq(t, `{"data":{"tasks":[
		{"owner":{"name":"user a"},"reviewer":{"name":"user a"}},
		{"owner":{"name":"user b"},"reviewer":{"name":"user a"}},
		{"owner":{"name":"user a"},"reviewer":{"name":"user a"}}
	]}}`, got)
	require.ElementsMatch(t, [][]string{{"a", "b"}}, log.calls)
}

func TestLoaderFetchesAKeyOnceWhileItIsInFlight(t *testing.T) {
	var log fetchLog
	users := lightning.NewLoader(log.users)

	b := lightning.New()
	lightning.Object[User](b)
	viewer := func(ctx context.Context, _ *lightning.Root) (*User, error) {
		return users.Load(ctx, "a")
	}
	b.Query().Field("first", viewer)
	b.Query().Field("second", viewer)

	got := post(t, b.MustBuild(), `{ first { name } second { name } }`)

	require.JSONEq(t, `{"data":{"first":{"name":"user a"},"second":{"name":"user a"}}}`, got)
	require.Equal(t, [][]string{{"a"}}, log.calls)
}

func TestLoaderCachesOnlyForOneRequest(t *testing.T) {
	var log fetchLog
	users := lightning.NewLoader(log.users)

	b := lightning.New()
	lightning.Object[User](b)
	b.Query().Field("viewer", func(ctx context.Context, _ *lightning.Root) (*User, error) {
		return users.Load(ctx, "a")
	})
	schema := b.MustBuild()

	post(t, schema, `{ viewer { name } }`)
	post(t, schema, `{ viewer { name } }`)

	require.Equal(t, [][]string{{"a"}, {"a"}}, log.calls)
}

func TestLoaderReturnsTheZeroValueForAMissingKey(t *testing.T) {
	var log fetchLog
	users := lightning.NewLoader(log.users)

	b := lightning.New()
	lightning.Object[User](b)
	b.Query().Field("nobody", func(ctx context.Context, _ *lightning.Root) (*User, error) {
		return users.Load(ctx, "missing")
	})

	require.JSONEq(t, `{"data":{"nobody":null}}`, post(t, b.MustBuild(), `{ nobody { name } }`))
}

func TestLoaderErrorsReachEveryCaller(t *testing.T) {
	broken := lightning.NewLoader(func(ctx context.Context, ids []string) (map[string]*User, error) {
		return nil, errors.New("the user store is down")
	})

	b := lightning.New()
	lightning.Object[User](b)
	task := lightning.Object[Task](b)
	task.Load("owner", func(t *Task) string { return t.Key }, broken)
	b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]*Task, error) {
		return []*Task{{Key: "a"}, {Key: "b"}}, nil
	})

	got := post(t, b.MustBuild(), `{ tasks { owner { name } } }`)

	require.Contains(t, got, "Internal server error")
	require.Contains(t, got, `"data":null`)
}

func TestLoaderWorksOutsideARequest(t *testing.T) {
	var log fetchLog
	users := lightning.NewLoader(log.users)

	user, err := users.Load(context.Background(), "a")

	require.NoError(t, err)
	require.Equal(t, "user a", user.Name)
}

func TestLoaderBatchesLoadsFromEachParentsResolver(t *testing.T) {
	var log fetchLog
	users := lightning.NewLoader(log.users)

	b := lightning.New()
	lightning.Object[User](b)
	lightning.Object[Task](b).Field("owner", func(ctx context.Context, t *Task) (*User, error) {
		return users.Load(ctx, t.Key)
	})
	b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]*Task, error) {
		return []*Task{{Key: "a"}, {Key: "b"}, {Key: "c"}, {Key: "a"}}, nil
	})

	post(t, b.MustBuild(), `{ tasks { owner { name } } }`)

	require.Equal(t, [][]string{{"a", "b", "c"}}, log.calls)
}

func TestASlowResolverDoesNotHoldBackLoads(t *testing.T) {
	var log fetchLog
	users := lightning.NewLoader(log.users)
	var loadedAt, slowDoneAt time.Time

	b := lightning.New()
	lightning.Object[User](b)
	b.Query().Field("viewer", func(ctx context.Context, _ *lightning.Root) (*User, error) {
		defer func() { loadedAt = time.Now() }()
		return users.Load(ctx, "a")
	})
	b.Query().Field("slow", func(ctx context.Context, _ *lightning.Root) (bool, error) {
		time.Sleep(200 * time.Millisecond)
		slowDoneAt = time.Now()
		return true, nil
	})

	post(t, b.MustBuild(), `{ viewer { name } slow }`)

	require.True(t, loadedAt.Before(slowDoneAt))
}
