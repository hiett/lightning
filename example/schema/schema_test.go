package schema_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hiett/lightning/example/schema"
	"github.com/hiett/lightning/graphql"
	"github.com/hiett/lightning/graphql/introspection"
	"github.com/hiett/lightning/live"
	"github.com/stretchr/testify/require"
)

type object = map[string]any

func post(t *testing.T, built *graphql.Schema, query string, variables object) (object, string) {
	t.Helper()
	body, err := json.Marshal(object{"query": query, "variables": variables})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	graphql.Handler(built).ServeHTTP(recorder, httptest.NewRequest("POST", "/graphql", bytes.NewReader(body)))

	var response struct {
		Data object `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	return response.Data, recorder.Body.String()
}

func query(t *testing.T, built *graphql.Schema, query string, variables object) object {
	t.Helper()
	data, body := post(t, built, query, variables)
	require.NotContains(t, body, `"errors"`)
	return data
}

func nodes(connection any) []object {
	var out []object
	for _, edge := range connection.(object)["edges"].([]any) {
		out = append(out, edge.(object)["node"].(object))
	}
	return out
}

func TestNodeRefetch(t *testing.T) {
	built := schema.Build(schema.NewStore())

	task := nodes(query(t, built, `{ tasks(first: 1) { edges { node { id title } } } }`, nil)["tasks"])[0]
	refetched := query(t, built, `query ($id: ID!) { node(id: $id) { __typename ... on Task { id title } } }`, object{"id": task["id"]})

	require.Equal(t, object{"__typename": "Task", "id": task["id"], "title": task["title"]}, refetched["node"])
}

func TestOwnersResolveToTheirConcreteType(t *testing.T) {
	built := schema.Build(schema.NewStore())

	tasks := nodes(query(t, built, `{
		tasks { edges { node { owner { __typename displayName ... on User { email } ... on Team { members } } } } }
	}`, nil)["tasks"])

	seen := map[string]bool{}
	for _, task := range tasks {
		owner := task["owner"].(object)
		seen[owner["__typename"].(string)] = true
		_, hasEmail := owner["email"]
		require.Equal(t, owner["__typename"] == "User", hasEmail)
	}
	require.Equal(t, map[string]bool{"User": true, "Team": true}, seen)
}

func TestSetTaskDone(t *testing.T) {
	built := schema.Build(schema.NewStore())

	var id any
	for _, task := range nodes(query(t, built, `{ tasks { edges { node { id done } } } }`, nil)["tasks"]) {
		if task["done"] == false {
			id = task["id"]
		}
	}

	query(t, built, `mutation ($id: ID!) { setTaskDone(id: $id, done: true) { id } }`, object{"id": id})
	refetched := query(t, built, `query ($id: ID!) { node(id: $id) { ... on Task { done } } }`, object{"id": id})

	require.Equal(t, true, refetched["node"].(object)["done"])
}

func TestSetTaskDoneRefusesAnotherTypesID(t *testing.T) {
	built := schema.Build(schema.NewStore())
	user := query(t, built, `{ viewer { id } }`, nil)["viewer"].(object)["id"]

	_, body := post(t, built, `mutation ($id: ID!) { setTaskDone(id: $id, done: true) { id } }`, object{"id": user})

	require.Contains(t, body, "expected the global id of a Task, but this one names a User")
}

func TestIntrospection(t *testing.T) {
	built := schema.Build(schema.NewStore())
	introspection.AddIntrospectionToSchema(built)

	data := query(t, built, `{ __schema { queryType { name } subscriptionType { name } } }`, nil)

	require.Equal(t, object{"queryType": object{"name": "Query"}, "subscriptionType": object{"name": "Subscription"}}, data["__schema"])
}

func TestTasksAreLive(t *testing.T) {
	store := schema.NewStore()
	server := httptest.NewServer(live.Handler(schema.Build(store)))
	defer server.Close()

	socket, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer socket.Close()

	read := func() string {
		t.Helper()
		require.NoError(t, socket.SetReadDeadline(time.Now().Add(5*time.Second)))
		_, message, err := socket.ReadMessage()
		require.NoError(t, err)
		return string(message)
	}

	require.NoError(t, socket.WriteJSON(object{
		"id":      "1",
		"type":    "subscribe",
		"message": object{"query": `subscription { tasks { edges { node { id title done } } } }`},
	}))
	require.Contains(t, read(), "Write the schema")

	added, err := store.AddTask(context.Background(), "Feed the cat", "u2")
	require.NoError(t, err)
	require.Contains(t, read(), "Feed the cat")

	_, err = store.SetTaskDone(context.Background(), added.Key, true)
	require.NoError(t, err)
	require.Contains(t, read(), `"done":true`)
}
