package graphql

// prepare parses the arguments of every selection into the Go value its
// resolver takes. A selection reached through an interface or union is parsed
// once for each object type it can resolve against.
func prepare(typ Type, set *selectionSet) error {
	if set == nil {
		return nil
	}
	switch typ := typ.(type) {
	case *NonNull:
		return prepare(typ.Type, set)
	case *List:
		return prepare(typ.Type, set)
	case *Object:
		return prepareObject(typ, set)
	case *Interface:
		for _, object := range typ.PossibleTypes {
			if err := prepareObject(object, set); err != nil {
				return err
			}
		}
	case *Union:
		for _, object := range typ.Types {
			if err := prepareObject(object, set); err != nil {
				return err
			}
		}
	}
	return nil
}

func prepareObject(object *Object, set *selectionSet) error {
	for _, s := range set.Selections {
		if s.Name == "__typename" {
			continue
		}
		field, ok := object.Fields[s.Name]
		if !ok {
			return NewClientError(`unknown field "%s"`, s.Name)
		}
		if _, done := s.argsByType[object.Name]; !done {
			args, err := field.ParseArguments(s.UnparsedArgs)
			if err != nil {
				return NewClientError(`error parsing args for "%s": %s`, s.Name, err)
			}
			s.setArgsFor(object.Name, args)
		}
		if err := prepare(field.Type, s.SelectionSet); err != nil {
			return err
		}
	}
	for _, f := range set.Fragments {
		if fragmentApplies(f.On, object) {
			if err := prepareObject(object, f.SelectionSet); err != nil {
				return err
			}
		}
	}
	return nil
}
