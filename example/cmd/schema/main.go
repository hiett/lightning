// Command schema writes the example's schema.graphql.
package main

import (
	"flag"
	"log"

	"github.com/hiett/lightning/example/schema"
	"github.com/hiett/lightning/graphql"
)

func main() {
	out := flag.String("out", "schema.graphql", "where to write the schema")
	flag.Parse()

	if err := graphql.WriteSchemaFile(schema.Build(schema.NewStore()), *out); err != nil {
		log.Fatal(err)
	}
}
