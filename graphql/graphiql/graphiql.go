// Package graphiql serves the GraphiQL IDE, loading its assets from a CDN.
package graphiql

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"
)

//go:embed index.html
var page string

// Handler serves GraphiQL pointed at the GraphQL endpoint path, such as
// "/graphql".
func Handler(endpoint string) http.Handler {
	quoted, _ := json.Marshal(endpoint)
	html := []byte(strings.Replace(page, "__LIGHTNING_GRAPHQL_ENDPOINT__", string(quoted), 1))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method == http.MethodGet {
			w.Write(html)
		}
	})
}
