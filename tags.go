package lightning

import (
	"cmp"
	"reflect"
	"strings"
	"unicode"
)

// Meta is embedded in a struct to name and describe its GraphQL type.
//
//	type Task struct {
//	    lightning.Meta `graphql:"Task" description:"A unit of work."`
//	}
type Meta struct{}

// DefaultDeprecationReason is used when something is deprecated without a reason.
const DefaultDeprecationReason = "No longer supported"

type typeDocs struct {
	name        string
	description string
}

func readTypeDocs(goType reflect.Type) typeDocs {
	if goType.Kind() != reflect.Struct {
		return typeDocs{}
	}
	for i := range goType.NumField() {
		if field := goType.Field(i); isMeta(field) {
			return typeDocs{name: field.Tag.Get("graphql"), description: field.Tag.Get("description")}
		}
	}
	return typeDocs{}
}

func isMeta(field reflect.StructField) bool {
	return field.Anonymous && field.Type == reflect.TypeFor[Meta]()
}

type fieldDocs struct {
	name        string
	description string
	deprecated  string
	defaultText string
	hasDefault  bool
	skip        bool
}

func readFieldDocs(field reflect.StructField) fieldDocs {
	name, _, _ := strings.Cut(field.Tag.Get("graphql"), ",")
	if name == "-" {
		return fieldDocs{skip: true}
	}
	if name == "" {
		name = fieldName(field.Name)
	}

	docs := fieldDocs{name: name, description: field.Tag.Get("description")}
	if reason, ok := field.Tag.Lookup("deprecated"); ok {
		docs.deprecated = cmp.Or(reason, DefaultDeprecationReason)
	}
	docs.defaultText, docs.hasDefault = field.Tag.Lookup("default")
	return docs
}

// fieldName converts a Go name to GraphQL's spelling, treating a run of
// capitals as one word: OwnerID becomes ownerId, HTTPServer httpServer.
func fieldName(goName string) string {
	runes := []rune(goName)
	out := make([]rune, 0, len(runes))

	for i := 0; i < len(runes); {
		if !unicode.IsUpper(runes[i]) {
			out = append(out, runes[i])
			i++
			continue
		}

		j := i
		for j < len(runes) && unicode.IsUpper(runes[j]) {
			j++
		}
		if j-i > 1 && j < len(runes) {
			j--
		}

		out = append(out, runes[i])
		for _, r := range runes[i+1 : j] {
			out = append(out, unicode.ToLower(r))
		}
		i = j
	}

	if len(out) > 0 {
		out[0] = unicode.ToLower(out[0])
	}
	return string(out)
}
