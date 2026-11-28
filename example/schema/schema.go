package schema

import (
	"context"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
	"github.com/hiett/lightning/live"
	"github.com/hiett/lightning/relay"
)

type AddTaskArgs struct {
	Title   string    `description:"What needs doing."`
	OwnerID relay.GID `graphql:"ownerId" description:"The user or team it belongs to."`
}

type SetTaskDoneArgs struct {
	ID   relay.ID[Task] `graphql:"id" description:"The task."`
	Done bool           `description:"Whether it is done."`
}

// Build returns the example schema over store.
func Build(store *Store) *graphql.Schema {
	b := lightning.New(relay.Plugin(), live.Plugin())

	lightning.Enum(b, "TaskStatus", map[string]Status{
		"TODO": StatusTodo,
		"DONE": StatusDone,
	}).Describe("How far along a task is.")

	actor := lightning.Interface[Actor](b).Describe("A person or a team.")
	actor.Attr("displayName", Actor.DisplayName).Describe("The name to show.")

	user := lightning.Object[User](b)
	team := lightning.Object[Team](b)
	task := lightning.Object[Task](b)
	lightning.Implements(actor, user, func(u *User) Actor { return u })
	lightning.Implements(actor, team, func(t *Team) Actor { return t })

	users := lightning.NewLoader(store.UsersByID)
	teams := lightning.NewLoader(store.TeamsByID)
	relay.Node(b, users)
	relay.Node(b, teams)
	relay.Node(b, lightning.NewLoader(store.TasksByID))

	task.Field("owner", func(ctx context.Context, t *Task) (Actor, error) {
		if user, err := users.Load(ctx, t.OwnerID); err != nil || user != nil {
			return user, err
		}
		return teams.Load(ctx, t.OwnerID)
	}).Describe("Whoever the task belongs to.")

	task.Attr("status", func(t *Task) Status {
		if t.Done {
			return StatusDone
		}
		return StatusTodo
	}).Describe("How far along the task is.")

	q := b.Query()
	q.Field("viewer", func(ctx context.Context, _ *lightning.Root) (*User, error) {
		return users.Load(ctx, "u1")
	}).Describe("The signed-in user, who is always Ada.")

	relay.Connection(q, "tasks", func(ctx context.Context, _ *lightning.Root, _ relay.Page) ([]*Task, error) {
		return store.Tasks(ctx)
	}).Describe("Every task, oldest first.")

	m := b.Mutation()
	m.FieldArgs("addTask", func(ctx context.Context, _ *lightning.Root, args AddTaskArgs) (*Task, error) {
		return store.AddTask(ctx, args.Title, args.OwnerID.Local)
	}).Describe("Adds a task.")

	m.FieldArgs("setTaskDone", func(ctx context.Context, _ *lightning.Root, args SetTaskDoneArgs) (*Task, error) {
		return store.SetTaskDone(ctx, args.ID.Local, args.Done)
	}).Describe("Marks a task done or not done.")

	return b.MustBuild()
}
