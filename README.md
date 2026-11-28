# lightning

GraphQL for Go, with the schema written in Go.

```go
type Task struct {
    lightning.Meta `description:"A unit of work."`

    Key   string `graphql:"-"`
    Title string `description:"What needs doing."`
    Done  bool
}

b := lightning.New()
lightning.Object[Task](b)

b.Query().Field("tasks", func(ctx context.Context, _ *lightning.Root) ([]*Task, error) {
    return store.Tasks(ctx)
})

http.Handle("/graphql", graphql.Handler(b.MustBuild()))
```

A struct's exported fields become GraphQL fields. A resolver's Go signature
decides its field's type, nullability and arguments, so a resolver of the wrong
shape doesn't compile.

On top of the core:

- **Loaders** batch and cache lookups for each request.
- **Concurrency**: fields resolve in parallel across every core.
- **Relay**: `Node`, global IDs and connections, as a plugin.
- **Live queries**: a query re-runs when its data changes, and the client is
  sent only the difference.

Requires Go 1.27 or newer.

```
go get github.com/hiett/lightning
```

## Types

`lightning.Object[T]` declares a struct as an object type. Its name comes from
the embedded `lightning.Meta`, or from the Go type's name if it has none.

| Tag | Meaning |
|---|---|
| `graphql:"name"` | the field's name; `graphql:"-"` hides it |
| `description:"..."` | documentation |
| `deprecated:"reason"` | marks the field deprecated |
| `default:"20"` | default value, for arguments |

Field names are camel-cased: `OwnerID` becomes `ownerId`.

The Go type decides nullability:

| Go | GraphQL |
|---|---|
| `string` | `String!` |
| `*string` | `String` |
| `[]string` | `[String!]!` |
| `[]*Task` | `[Task]!` |
| `*[]string` | `[String!]` |
| an interface | nullable |

Scalars:

| Go | GraphQL |
|---|---|
| `string` | `String` |
| `bool` | `Boolean` |
| `int`, `int32`, `int16`, `int8`, `uint16`, `uint8` | `Int` |
| `int64`, `uint`, `uint32`, `uint64` | `Int64`, sent as a string |
| `float64`, `float32` | `Float` |
| `lightning.ID` | `ID` |
| `time.Time` | `Time`, RFC 3339 |
| `[]byte` | `Bytes`, base64 |
| anything with `MarshalText` | `String` |

An `int` outside 32 bits is an error, because a GraphQL `Int` is 32-bit. Use
`int64` when you need the range.

Register your own scalar with `lightning.Scalar`:

```go
lightning.Scalar(b, "Money",
    func(m Money) (any, error) { return m.String(), nil },
    func(v any) (Money, error) { return ParseMoney(fmt.Sprint(v)) })
```

A registered scalar takes precedence over slice handling, so a named slice type
such as `type JSON json.RawMessage` can be a scalar rather than a list.

### Fields

Declare fields beyond the struct's own on the type handle:

```go
task := lightning.Object[Task](b)

task.Attr("shout", func(t *Task) string { return strings.ToUpper(t.Title) })

task.Field("owner", func(ctx context.Context, t *Task) (*User, error) {
    return users.Load(ctx, t.OwnerID)
}).Describe("Whoever the task belongs to.")
```

| Method | Resolver | Runs |
|---|---|---|
| `Attr` | `func(*T) R` | inline |
| `Field` | `func(ctx, *T) (R, error)` | concurrently, once per parent |
| `FieldArgs` | `func(ctx, *T, A) (R, error)` | concurrently, once per parent |
| `Batch` | `func(ctx, []*T) ([]R, error)` | once for every parent |
| `BatchArgs` | `func(ctx, []*T, A) ([]R, error)` | once for every parent |
| `Load` | a key function and a `Loader` | once for every parent |

Each returns a `*lightning.Field` with `Describe`, `Deprecate`, `NonNull`,
`Nullable` and `Meta`.

### Arguments

Arguments are a struct. A pointer field is optional; any other field is
required unless it has a default.

```go
type SearchArgs struct {
    Term  string `description:"What to look for."`
    Limit int32  `default:"20"`
    Owner *string
}

b.Query().FieldArgs("search", func(ctx context.Context, _ *lightning.Root, args SearchArgs) ([]*Task, error) {
    return store.Search(ctx, args.Term, args.Limit)
})
```

A struct reached through an argument becomes an input type.

### Enums

```go
type Status int32

lightning.Enum(b, "Status", map[string]Status{
    "TODO": StatusTodo,
    "DONE": StatusDone,
}).Describe("How far along a task is.")
```

Any field of type `Status` is then that enum.

### Interfaces and unions

An interface is a Go interface. Membership is declared with a function that
only compiles if the type satisfies the interface:

```go
type Actor interface{ DisplayName() string }

actor := lightning.Interface[Actor](b)
actor.Attr("displayName", Actor.DisplayName)

lightning.Implements(actor, lightning.Object[User](b), func(u *User) Actor { return u })
lightning.Implements(actor, lightning.Object[Team](b), func(t *Team) Actor { return t })
```

A field returning `Actor` resolves to whichever type the value is. Members
inherit the interface's fields. `lightning.Union[I]` works the same way for a Go
interface with no methods.

## Loaders

A `Loader` fetches values by key. Within one request, it collects keys from
every resolver that asks, fetches them in one call, and remembers the result.

```go
users := lightning.NewLoader(func(ctx context.Context, ids []string) (map[string]*User, error) {
    return store.UsersByID(ctx, ids)
})
```

Call it from any resolver:

```go
task.Field("owner", func(ctx context.Context, t *Task) (*User, error) {
    return users.Load(ctx, t.OwnerID)
})
```

or declare the field with `Load`:

```go
task.Load("owner", func(t *Task) string { return t.OwnerID }, users)
```

Either way, a hundred tasks cost one `UsersByID` call. Every field and every
`relay.Node` using the same loader shares the batch and the cache.

A batch is sent once every running resolver is waiting on a loader, or after a
millisecond if one is still busy. Keys missing from the returned map load as
the zero value.

## Execution

Resolvers run on goroutines, so a query uses every core:

- `Attr` and struct fields run inline. They're cheap.
- `Field` and `FieldArgs` run each parent on its own goroutine, alongside sibling
  fields.
- `Batch`, `BatchArgs` and `Load` run once for every parent of a field at the
  same depth.
- Root mutation fields run one at a time, in order.

The first error cancels the request's context, and the response has
`"data": null`. An error's message reaches the client only if it was made with
`graphql.NewClientError`. Anything else is reported as "Internal server error".

## Relay

```go
func (t *Task) NodeID() string { return t.Key }
```

```go
b := lightning.New(relay.Plugin())
lightning.Object[Task](b)
relay.Node(b, lightning.NewLoader(store.TasksByID))
```

`relay.Node` gives `Task` an `id: ID!` holding its global identifier and makes
it a `Node`. It also adds `node(id:)` and `nodes(ids:)`, which load through
the loader. `relay.NodeFunc` takes the local identifier as a function instead
of a `NodeID` method.

Global identifiers are base64 of `Type:localID`. That hides IDs but doesn't
protect them; to sign them, pass a `relay.Codec` with `relay.WithCodec`.

An argument of type `relay.ID[Task]` arrives decoded, and an identifier for any
other type is rejected. `relay.GID` accepts an identifier of any type.

```go
type SetDoneArgs struct {
    ID   relay.ID[Task]
    Done bool
}
```

### Connections

```go
relay.Connection(b.Query(), "tasks", func(ctx context.Context, _ *lightning.Root, p relay.Page) ([]*Task, error) {
    return store.Tasks(ctx)
})
```

The resolver returns the whole list, and the plugin pages it. That adds
`TaskConnection` and `TaskEdge`, `first`, `last`, `after` and `before`,
`pageInfo` and `totalCount`. Cursors name items rather than positions, so they
stay valid as the list changes.

To page in the database, use `relay.ManualConnection`. Its resolver returns
exactly the page, with a `relay.PageResult`. `ConnectionArgs` and
`ManualConnectionArgs` add arguments of your own.

## Live queries

```go
b := lightning.New(relay.Plugin(), live.Plugin())
...
http.Handle("/graphql/live", live.Handler(schema))
```

`live.Plugin` makes every query field available as a subscription. A
subscription runs like a query, then runs again whenever the data it read
changes, and the client is sent a JSON diff of the result.

Resolvers say what they read, and writers say what they changed:

```go
changes := live.NewInvalidator()

func (s *Store) Tasks(ctx context.Context) ([]*Task, error) {
    changes.Depend(ctx, "tasks")
    ...
}

func (s *Store) AddTask(ctx context.Context, title string) (*Task, error) {
    ...
    changes.Invalidate("tasks")
}
```

Keys are strings of your choosing. Call `Depend` before reading, so a change
made while reading isn't missed. To keep a fleet of servers in step, publish
each invalidated key and call `Invalidate` with the keys each server receives.

The handler also runs queries and mutations. A mutation re-runs the live
queries on the same connection. `live.WithMinInterval` limits how often one live
query runs, and `live.WithOriginCheck` allows cross-origin clients.

The TypeScript package in [`js/`](js) is a Relay network layer for this
protocol.

## Serving

```go
schema := b.MustBuild()
introspection.Enable(schema)

http.Handle("/graphql", graphql.Handler(schema))
http.Handle("/graphql/live", live.Handler(schema))
http.Handle("/", graphiql.Handler("/graphql"))
```

`introspection.Enable` lets GraphiQL and other tools read the schema.

To serve another way, prepare and execute requests yourself:

```go
op, err := schema.Prepare(graphql.Request{Query: query, Variables: vars})
data, err := op.Execute(ctx)
```

Resolvers receive the request's context, so authentication middleware wrapping
the handler reaches them.

For relay-compiler and other tools, write the schema to a file as part of the
build:

```go
//go:generate go run ./cmd/schema

func main() {
    if err := graphql.WriteSchemaFile(schema.Build(), "schema.graphql"); err != nil {
        log.Fatal(err)
    }
}
```

## Plugins

A plugin is a value passed to `lightning.New` that implements any of:

```go
type InstallPlugin interface     { Plugin; Install(*lightning.Builder) error }
type FieldPlugin interface       { Plugin; Field(*lightning.Builder, string, lightning.FieldInfo, *graphql.Field) error }
type BeforeBuildPlugin interface { Plugin; BeforeBuild(*lightning.Builder) error }
type AfterBuildPlugin interface  { Plugin; AfterBuild(*lightning.Builder, *graphql.Schema) error }
```

`FieldPlugin` sees every field as it's built and can wrap its resolver, which
is how authorization, tracing or error logging are added. A field opts in with
`.Meta(key, value)`, and the plugin reads it from `FieldInfo.Meta`. A field
resolves through `ResolveBatch` if it has one, and `Resolve` otherwise, so a
wrapper should wrap whichever is set. `relay` and `live` are plugins built
only on these interfaces.

## Example

[`example/`](example) is a task tracker with interfaces, nodes, a connection,
mutations and live queries, plus a Relay app in [`example/web`](example/web).

```
cd example && go run ./cmd/server
```

GraphiQL is at http://localhost:8080.

## Development

```
go test -race ./...
cd js && npm test
```

## Licence

MIT, inherited from [thunder](https://github.com/samsarahq/thunder), which
lightning is forked from.
