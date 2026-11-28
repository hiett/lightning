package graphql

import (
	"context"
)

// checkTypenameSelection validates a __typename selection, which is legal on
// every composite type and takes no arguments and no sub-selection.
func checkTypenameSelection(selection *selection) error {
	if !isNilArgs(selection.UnparsedArgs) {
		return NewClientError(`error parsing args for "__typename": no args expected`)
	}
	if selection.SelectionSet != nil {
		return NewClientError(`scalar field "__typename" must have no selection`)
	}
	return nil
}

func isNilArgs(args interface{}) bool {
	m, ok := args.(map[string]interface{})
	return args == nil || (ok && len(m) == 0)
}

// PrepareQuery checks that the given selectionSet matches the schema typ, and
// parses the args in selectionSet
func prepareQuery(ctx context.Context, typ Type, selectionSet *selectionSet) error {
	switch typ := typ.(type) {
	case *Scalar:
		if selectionSet != nil {
			return NewClientError("scalar field must have no selections")
		}
		return nil
	case *Enum:
		if selectionSet != nil {
			return NewClientError("enum field must have no selections")
		}
		return nil
	case *Union:
		if selectionSet == nil {
			return NewClientError("object field must have selections")
		}

		for _, fragment := range selectionSet.Fragments {
			for _, graphqlTyp := range typ.Types {
				if !fragmentApplies(fragment.On, graphqlTyp) {
					continue
				}
				if err := prepareQuery(ctx, graphqlTyp, fragment.SelectionSet); err != nil {
					return err
				}
			}
		}
		for _, selection := range selectionSet.Selections {
			if selection.Name == "__typename" {
				// A union has no fields of its own; __typename is answered by
				// the concrete type, which the executor reaches by flattening
				// this selection set against it.
				if err := checkTypenameSelection(selection); err != nil {
					return err
				}
				continue
			}
			return NewClientError(`unknown field "%s"`, selection.Name)
		}
		return nil

	case *Interface:
		if selectionSet == nil {
			return NewClientError("object field must have selections")
		}

		// Selections made directly on the interface must be interface fields.
		// Their arguments are parsed against the interface's declaration, which
		// every implementing type is required to match.
		for _, selection := range selectionSet.Selections {
			if selection.Name == "__typename" {
				if err := checkTypenameSelection(selection); err != nil {
					return err
				}
				continue
			}

			field, ok := typ.Fields[selection.Name]
			if !ok {
				return NewClientError(`unknown field "%s"`, selection.Name)
			}

			// Arguments are parsed once per implementing type, not once
			// overall: each implementation has its own Go argument struct, and
			// the interface's declaration only guarantees they agree about the
			// GraphQL shape.
			for name, object := range typ.PossibleTypes {
				implementation, ok := object.Fields[selection.Name]
				if !ok {
					return NewClientError(`type "%s" does not implement interface field "%s"`, name, selection.Name)
				}
				parsed, err := implementation.ParseArguments(selection.UnparsedArgs)
				if err != nil {
					return NewClientError(`error parsing args for "%s": %s`, selection.Name, err)
				}
				selection.setArgsFor(name, parsed)
			}

			if !selection.parsed {
				selection.parsed = true
				parsed, err := field.ParseArguments(selection.UnparsedArgs)
				if err != nil {
					return NewClientError(`error parsing args for "%s": %s`, selection.Name, err)
				}
				selection.Args = parsed
			}

			if err := prepareQuery(ctx, field.Type, selection.SelectionSet); err != nil {
				return err
			}
		}

		for _, fragment := range selectionSet.Fragments {
			// A fragment naming the interface itself, or naming nothing, is
			// still an interface-level selection.
			if fragment.On == "" || fragment.On == typ.Name {
				if err := prepareQuery(ctx, typ, fragment.SelectionSet); err != nil {
					return err
				}
				continue
			}

			// Otherwise it narrows to whichever implementing types it matches.
			matched := false
			for _, object := range typ.PossibleTypes {
				if !fragmentApplies(fragment.On, object) {
					continue
				}
				matched = true
				if err := prepareQuery(ctx, object, fragment.SelectionSet); err != nil {
					return err
				}
			}
			if !matched {
				return NewClientError(`fragment on "%s" can never match interface "%s"`, fragment.On, typ.Name)
			}
		}
		return nil
	case *Object:
		if selectionSet == nil {
			return NewClientError("object field must have selections")
		}
		for _, selection := range selectionSet.Selections {
			if selection.Name == "__typename" {
				if err := checkTypenameSelection(selection); err != nil {
					return err
				}
				continue
			}

			field, ok := typ.Fields[selection.Name]
			if !ok {
				return NewClientError(`unknown field "%s"`, selection.Name)
			}

			// Only parse args once for a given selection.
			if !selection.parsed {
				selection.parsed = true
				parsed, err := field.ParseArguments(selection.UnparsedArgs)
				if err != nil {
					return NewClientError(`error parsing args for "%s": %s`, selection.Name, err)
				}
				selection.Args = parsed
			}

			if err := prepareQuery(ctx, field.Type, selection.SelectionSet); err != nil {
				return err
			}
		}
		for _, fragment := range selectionSet.Fragments {
			// A fragment whose type condition cannot match this object is not
			// prepared against it: the executor will drop it when it flattens
			// the selection set, and preparing it here would report its fields
			// as unknown. Schema validation rejects a fragment that can never
			// match anywhere, which is the right place for that error.
			if !fragmentApplies(fragment.On, typ) {
				continue
			}
			if err := prepareQuery(ctx, typ, fragment.SelectionSet); err != nil {
				return err
			}
		}
		return nil

	case *List:
		return prepareQuery(ctx, typ.Type, selectionSet)

	case *NonNull:
		return prepareQuery(ctx, typ.Type, selectionSet)

	default:
		panic("unknown type kind")
	}
}
