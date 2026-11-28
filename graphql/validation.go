package graphql

import (
	"errors"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
	_ "github.com/vektah/gqlparser/v2/validator/rules"
)

// parse parses source and validates it against the schema.
func (s *Schema) parse(source string, vars map[string]any, operationName string) (*query, error) {
	s.once.Do(func() { s.ast, s.err = buildASTSchema(s) })
	if s.err != nil {
		return nil, s.err
	}

	document, err := parser.ParseQuery(&ast.Source{Input: source})
	if err != nil {
		var list gqlerror.List
		var one *gqlerror.Error
		switch {
		case errors.As(err, &list):
		case errors.As(err, &one):
			list = gqlerror.List{one}
		default:
			list = gqlerror.List{gqlerror.Wrap(err)}
		}
		return nil, validationError(list)
	}
	if errs := validator.Validate(s.ast, document); len(errs) > 0 {
		return nil, validationError(errs)
	}
	return convert(document, vars, operationName)
}

func validationError(errs gqlerror.List) error {
	out := &multiError{}
	for _, err := range errs {
		converted := &responseError{Message: err.Message, Extensions: err.Extensions}
		for _, location := range err.Locations {
			converted.Locations = append(converted.Locations, errorLocation{Line: location.Line, Column: location.Column})
		}
		for _, segment := range err.Path {
			switch segment := segment.(type) {
			case ast.PathName:
				converted.Path = append(converted.Path, string(segment))
			case ast.PathIndex:
				converted.Path = append(converted.Path, int(segment))
			}
		}
		out.Errors = append(out.Errors, converted)
	}
	return out
}
