// Command server runs the example on :8080, with GraphiQL at /.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/hiett/lightning/example/schema"
	"github.com/hiett/lightning/graphql"
	"github.com/hiett/lightning/graphql/graphiql"
	"github.com/hiett/lightning/graphql/introspection"
	"github.com/hiett/lightning/live"
)

func main() {
	addr := flag.String("addr", ":8080", "the address to listen on")
	flag.Parse()

	built := schema.Build(schema.NewStore())
	introspection.AddIntrospectionToSchema(built)

	anyOrigin := func(*http.Request) bool { return true }

	http.Handle("/graphql", cors(graphql.Handler(built)))
	http.Handle("/graphql/live", live.Handler(built, live.WithOriginCheck(anyOrigin)))
	http.Handle("/", graphiql.HandlerForEndpoint("/graphql"))

	log.Printf("listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}

// cors lets the example web app, served from another port, call the API.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			return
		}
		next.ServeHTTP(w, r)
	})
}
