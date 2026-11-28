// Package schema is the example application: an in-memory store and the
// GraphQL schema over it.
package schema

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/live"
)

type Task struct {
	lightning.Meta `description:"A unit of work."`

	Key     string    `graphql:"-"`
	Title   string    `description:"What needs doing."`
	Done    bool      `description:"Whether it has been done."`
	Added   time.Time `description:"When it was added."`
	OwnerID string    `graphql:"-"`
}

func (t *Task) NodeID() string { return t.Key }

type User struct {
	lightning.Meta `description:"A person."`

	Key   string `graphql:"-"`
	Name  string `description:"Their display name."`
	Email string `description:"Where to reach them."`
}

func (u *User) NodeID() string      { return u.Key }
func (u *User) DisplayName() string { return u.Name }

type Team struct {
	lightning.Meta `description:"A group of people."`

	Key     string `graphql:"-"`
	Name    string `description:"The team's display name."`
	Members int32  `description:"How many people are on it."`
}

func (t *Team) NodeID() string      { return t.Key }
func (t *Team) DisplayName() string { return t.Name }

// Actor is whoever a task belongs to.
type Actor interface {
	DisplayName() string
}

type Status int32

const (
	StatusTodo Status = iota
	StatusDone
)

// Store keeps everything in memory. Reads say which keys they depend on and
// writes say which keys they changed, which is all a live query needs.
type Store struct {
	changes *live.Invalidator

	mu    sync.RWMutex
	tasks map[string]*Task
	users map[string]*User
	teams map[string]*Team
	next  int
}

func NewStore() *Store {
	s := &Store{
		changes: live.NewInvalidator(),
		tasks:   map[string]*Task{},
		users: map[string]*User{
			"u1": {Key: "u1", Name: "Ada", Email: "ada@example.com"},
			"u2": {Key: "u2", Name: "Grace", Email: "grace@example.com"},
		},
		teams: map[string]*Team{
			"t1": {Key: "t1", Name: "Platform", Members: 4},
		},
	}

	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, seed := range []struct {
		title, owner string
		done         bool
	}{
		{"Write the schema", "u1", true},
		{"Export schema.graphql", "u1", true},
		{"Wire up relay-compiler", "u2", false},
		{"Paginate the task list", "t1", false},
		{"Make it live", "u2", false},
	} {
		s.insert(&Task{Title: seed.title, OwnerID: seed.owner, Done: seed.done, Added: start.Add(time.Duration(i) * time.Hour)})
	}
	return s
}

func (s *Store) insert(task *Task) *Task {
	s.next++
	task.Key = fmt.Sprintf("task%d", s.next)
	s.tasks[task.Key] = task
	copied := *task
	return &copied
}

// Tasks returns every task, oldest first.
func (s *Store) Tasks(ctx context.Context) ([]*Task, error) {
	s.changes.Depend(ctx, "tasks")
	s.mu.RLock()
	defer s.mu.RUnlock()

	tasks := make([]*Task, 0, len(s.tasks))
	for _, task := range s.tasks {
		copied := *task
		tasks = append(tasks, &copied)
	}
	slices.SortFunc(tasks, func(a, b *Task) int { return a.Added.Compare(b.Added) })
	return tasks, nil
}

func (s *Store) TasksByID(ctx context.Context, ids []string) (map[string]*Task, error) {
	return byID(s, ctx, "task:", s.tasks, ids), nil
}

func (s *Store) UsersByID(ctx context.Context, ids []string) (map[string]*User, error) {
	return byID(s, ctx, "user:", s.users, ids), nil
}

func (s *Store) TeamsByID(ctx context.Context, ids []string) (map[string]*Team, error) {
	return byID(s, ctx, "team:", s.teams, ids), nil
}

func byID[T any](s *Store, ctx context.Context, prefix string, table map[string]*T, ids []string) map[string]*T {
	for _, id := range ids {
		s.changes.Depend(ctx, prefix+id)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[string]*T, len(ids))
	for _, id := range ids {
		if row, ok := table[id]; ok {
			copied := *row
			out[id] = &copied
		}
	}
	return out
}

func (s *Store) AddTask(ctx context.Context, title, ownerID string) (*Task, error) {
	s.mu.Lock()
	defer s.changes.Invalidate("tasks")
	defer s.mu.Unlock()

	if s.users[ownerID] == nil && s.teams[ownerID] == nil {
		return nil, fmt.Errorf("no owner %q", ownerID)
	}
	return s.insert(&Task{Title: title, OwnerID: ownerID, Added: time.Now().UTC()}), nil
}

func (s *Store) SetTaskDone(ctx context.Context, id string, done bool) (*Task, error) {
	s.mu.Lock()
	defer s.changes.Invalidate("tasks", "task:"+id)
	defer s.mu.Unlock()

	task, ok := s.tasks[id]
	if !ok {
		return nil, fmt.Errorf("no task %q", id)
	}
	task.Done = done
	copied := *task
	return &copied, nil
}
