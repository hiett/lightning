package graphql

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

var builtinScalars = map[string]bool{
	"String":  true,
	"Int":     true,
	"Float":   true,
	"Boolean": true,
	"ID":      true,
}

func isReservedName(name string) bool {
	return strings.HasPrefix(name, "__")
}

// PrintSchema renders a schema as GraphQL SDL.
func PrintSchema(schema *Schema) (string, error) {
	p := &sdlPrinter{types: map[string]Type{}, anonymousNames: map[*InputObject]string{}}

	if err := p.collect(schema.Query); err != nil {
		return "", err
	}
	if err := p.collect(schema.Mutation); err != nil {
		return "", err
	}
	if err := p.collect(schema.Subscription); err != nil {
		return "", err
	}

	return p.print(schema)
}

func buildASTSchema(schema *Schema) (*ast.Schema, error) {
	sdl, err := PrintSchema(schema)
	if err != nil {
		return nil, err
	}

	astSchema, err := gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: sdl})
	if err != nil {
		return nil, fmt.Errorf("loading printed schema: %w", err)
	}
	return astSchema, nil
}

type sdlPrinter struct {
	types          map[string]Type
	anonymousNames map[*InputObject]string
}

func (p *sdlPrinter) record(name string, typ Type) (bool, error) {
	existing, seen := p.types[name]
	if !seen {
		p.types[name] = typ
		return true, nil
	}
	if existing == typ || sameLeafType(existing, typ) {
		return false, nil
	}
	return false, fmt.Errorf("two different types are both named %s (%T and %T); a GraphQL schema has one namespace for type names", name, existing, typ)
}

func sameLeafType(a, b Type) bool {
	switch a := a.(type) {
	case *Scalar:
		b, ok := b.(*Scalar)
		return ok && a.Type == b.Type

	case *Enum:
		b, ok := b.(*Enum)
		if !ok || a.Type != b.Type || len(a.Values) != len(b.Values) {
			return false
		}
		seen := make(map[string]bool, len(a.Values))
		for _, value := range a.Values {
			seen[value] = true
		}
		for _, value := range b.Values {
			if !seen[value] {
				return false
			}
		}
		return true

	default:
		return false
	}
}

func (p *sdlPrinter) typeName(typ Type) (string, error) {
	switch typ := typ.(type) {
	case *Scalar:
		return typ.Type, nil
	case *Enum:
		return typ.Type, nil
	case *Object:
		return typ.Name, nil
	case *Union:
		return typ.Name, nil
	case *Interface:
		return typ.Name, nil
	case *InputObject:
		if typ.Name != "" {
			return typ.Name, nil
		}
		return p.anonymousName(typ), nil
	default:
		return "", fmt.Errorf("type %T has no name", typ)
	}
}

func (p *sdlPrinter) anonymousName(typ *InputObject) string {
	if name, ok := p.anonymousNames[typ]; ok {
		return name
	}

	fields := make([]string, 0, len(typ.InputFields))
	for name := range typ.InputFields {
		fields = append(fields, name)
	}
	sort.Strings(fields)

	sum := sha256.Sum256([]byte(strings.Join(fields, ",")))
	name := fmt.Sprintf("AnonymousInput_%x", sum[:4])

	if p.anonymousNames == nil {
		p.anonymousNames = make(map[*InputObject]string)
	}
	p.anonymousNames[typ] = name
	return name
}

func (p *sdlPrinter) collect(typ Type) error {
	switch typ := typ.(type) {
	case nil:
		return nil

	case *List:
		return p.collect(typ.Type)

	case *NonNull:
		return p.collect(typ.Type)

	case *Scalar, *Enum:
		name, err := p.typeName(typ)
		if err != nil {
			return err
		}
		if _, err := p.record(name, typ); err != nil {
			return err
		}
		return nil

	case *Object:
		if isReservedName(typ.Name) {
			return nil
		}
		fresh, err := p.record(typ.Name, typ)
		if err != nil {
			return err
		}
		if !fresh {
			return nil
		}

		for name, field := range typ.Fields {
			if isReservedName(name) {
				continue
			}
			if err := p.collect(field.Type); err != nil {
				return err
			}
			for _, arg := range field.Args {
				if err := p.collect(arg); err != nil {
					return err
				}
			}
		}
		for _, iface := range typ.Interfaces {
			if err := p.collect(iface); err != nil {
				return err
			}
		}
		return nil

	case *Interface:
		fresh, err := p.record(typ.Name, typ)
		if err != nil {
			return err
		}
		if !fresh {
			return nil
		}

		for name, field := range typ.Fields {
			if isReservedName(name) {
				continue
			}
			if err := p.collect(field.Type); err != nil {
				return err
			}
			for _, arg := range field.Args {
				if err := p.collect(arg); err != nil {
					return err
				}
			}
		}
		for _, possible := range typ.PossibleTypes {
			if err := p.collect(possible); err != nil {
				return err
			}
		}
		return nil

	case *Union:
		fresh, err := p.record(typ.Name, typ)
		if err != nil {
			return err
		}
		if !fresh {
			return nil
		}
		for _, member := range typ.Types {
			if err := p.collect(member); err != nil {
				return err
			}
		}
		return nil

	case *InputObject:
		name, err := p.typeName(typ)
		if err != nil {
			return err
		}
		fresh, err := p.record(name, typ)
		if err != nil {
			return err
		}
		if !fresh {
			return nil
		}
		for _, field := range typ.InputFields {
			if err := p.collect(field); err != nil {
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("cannot print unknown type %T", typ)
	}
}

func (p *sdlPrinter) ref(typ Type) (string, error) {
	switch typ := typ.(type) {
	case *NonNull:
		inner, err := p.ref(typ.Type)
		if err != nil {
			return "", err
		}
		return inner + "!", nil
	case *List:
		inner, err := p.ref(typ.Type)
		if err != nil {
			return "", err
		}
		return "[" + inner + "]", nil
	default:
		return p.typeName(typ)
	}
}

func (p *sdlPrinter) print(schema *Schema) (string, error) {
	var b strings.Builder

	rootNames, err := p.printRoots(&b, schema)
	if err != nil {
		return "", err
	}

	names := make([]string, 0, len(p.types))
	for name := range p.types {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if rootNames[name] && !p.hasFields(p.types[name]) {
			continue
		}
		if err := p.printType(&b, name, p.types[name]); err != nil {
			return "", err
		}
	}

	return b.String(), nil
}

func (p *sdlPrinter) printRoots(b *strings.Builder, schema *Schema) (map[string]bool, error) {
	roots := map[string]bool{}

	var lines []string
	for _, root := range []struct {
		operation string
		typ       Type
	}{
		{"query", schema.Query},
		{"mutation", schema.Mutation},
		{"subscription", schema.Subscription},
	} {
		if root.typ == nil {
			continue
		}
		name, err := p.typeName(root.typ)
		if err != nil {
			return nil, err
		}
		roots[name] = true

		if !p.hasFields(root.typ) {
			continue
		}
		lines = append(lines, fmt.Sprintf("  %s: %s", root.operation, name))
	}

	if len(lines) == 0 {
		return nil, fmt.Errorf("schema has no root operation type with any fields")
	}

	b.WriteString("schema {\n")
	for _, line := range lines {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString("}\n\n")

	return roots, nil
}

func (p *sdlPrinter) hasFields(typ Type) bool {
	object, ok := typ.(*Object)
	if !ok {
		return true
	}
	for name := range object.Fields {
		if !isReservedName(name) {
			return true
		}
	}
	return false
}

func (p *sdlPrinter) printType(b *strings.Builder, name string, typ Type) error {
	switch typ := typ.(type) {
	case *Scalar:
		if builtinScalars[name] {
			return nil
		}
		writeDescription(b, "", scalarDescription(typ))
		fmt.Fprintf(b, "scalar %s\n\n", name)
		return nil

	case *Enum:
		writeDescription(b, "", typ.Description)
		fmt.Fprintf(b, "enum %s {\n", name)
		values := append([]string(nil), typ.Values...)
		sort.Strings(values)
		for _, value := range values {
			if !isValidEnumValue(value) {
				return fmt.Errorf("enum %s has value %q, which is not a legal GraphQL enum value", name, value)
			}
			writeDescription(b, "  ", typ.Descriptions[value])
			fmt.Fprintf(b, "  %s%s\n", value, deprecationSuffix(typ.DeprecationReasons[value]))
		}
		b.WriteString("}\n\n")
		return nil

	case *Union:
		writeDescription(b, "", typ.Description)
		members := make([]string, 0, len(typ.Types))
		for member := range typ.Types {
			members = append(members, member)
		}
		sort.Strings(members)
		if len(members) == 0 {
			return fmt.Errorf("union %s has no member types", name)
		}
		fmt.Fprintf(b, "union %s = %s\n\n", name, strings.Join(members, " | "))
		return nil

	case *Interface:
		writeDescription(b, "", typ.Description)
		fmt.Fprintf(b, "interface %s {\n", name)
		if err := p.printFields(b, typ.Fields); err != nil {
			return fmt.Errorf("interface %s: %w", name, err)
		}
		b.WriteString("}\n\n")
		return nil

	case *Object:
		writeDescription(b, "", typ.Description)
		fmt.Fprintf(b, "type %s", name)
		if len(typ.Interfaces) > 0 {
			ifaceNames := make([]string, 0, len(typ.Interfaces))
			for _, iface := range typ.Interfaces {
				ifaceNames = append(ifaceNames, iface.Name)
			}
			sort.Strings(ifaceNames)
			fmt.Fprintf(b, " implements %s", strings.Join(ifaceNames, " & "))
		}
		b.WriteString(" {\n")
		if err := p.printFields(b, typ.Fields); err != nil {
			return fmt.Errorf("type %s: %w", name, err)
		}
		b.WriteString("}\n\n")
		return nil

	case *InputObject:
		writeDescription(b, "", typ.Description)
		fmt.Fprintf(b, "input %s {\n", name)

		fieldNames := make([]string, 0, len(typ.InputFields))
		for fieldName := range typ.InputFields {
			fieldNames = append(fieldNames, fieldName)
		}
		sort.Strings(fieldNames)
		if len(fieldNames) == 0 {
			return fmt.Errorf("input %s has no fields", name)
		}
		for _, fieldName := range fieldNames {
			ref, err := p.ref(typ.InputFields[fieldName])
			if err != nil {
				return fmt.Errorf("input %s field %s: %w", name, fieldName, err)
			}
			writeDescription(b, "  ", typ.FieldDescriptions[fieldName])
			fmt.Fprintf(b, "  %s: %s\n", fieldName, ref)
		}
		b.WriteString("}\n\n")
		return nil

	default:
		return fmt.Errorf("cannot print type %T", typ)
	}
}

func (p *sdlPrinter) printFields(b *strings.Builder, fields map[string]*Field) error {
	names := make([]string, 0, len(fields))
	for name := range fields {
		if isReservedName(name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	if len(names) == 0 {
		return fmt.Errorf("has no fields")
	}

	for _, name := range names {
		field := fields[name]

		ref, err := p.ref(field.Type)
		if err != nil {
			return fmt.Errorf("field %s: %w", name, err)
		}

		args, err := p.printArgs(field)
		if err != nil {
			return fmt.Errorf("field %s: %w", name, err)
		}

		writeDescription(b, "  ", field.Description)
		fmt.Fprintf(b, "  %s%s: %s%s\n", name, args, ref, deprecationSuffix(field.DeprecationReason))
	}
	return nil
}

func (p *sdlPrinter) printArgs(field *Field) (string, error) {
	args := field.Args
	if len(args) == 0 {
		return "", nil
	}

	names := make([]string, 0, len(args))
	for name := range args {
		names = append(names, name)
	}
	sort.Strings(names)

	documented := false
	for _, name := range names {
		if field.ArgDescriptions[name] != "" {
			documented = true
			break
		}
	}

	if !documented {
		parts := make([]string, 0, len(names))
		for _, name := range names {
			ref, err := p.ref(args[name])
			if err != nil {
				return "", fmt.Errorf("arg %s: %w", name, err)
			}
			parts = append(parts, fmt.Sprintf("%s: %s", name, ref))
		}
		return "(" + strings.Join(parts, ", ") + ")", nil
	}

	var b strings.Builder
	b.WriteString("(\n")
	for _, name := range names {
		ref, err := p.ref(args[name])
		if err != nil {
			return "", fmt.Errorf("arg %s: %w", name, err)
		}
		writeDescription(&b, "    ", field.ArgDescriptions[name])
		fmt.Fprintf(&b, "    %s: %s\n", name, ref)
	}
	b.WriteString("  )")
	return b.String(), nil
}

func deprecationSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return fmt.Sprintf(" @deprecated(reason: %s)", quoteGraphQLString(reason))
}

func scalarDescription(s *Scalar) string {
	return s.Description
}

func writeDescription(b *strings.Builder, indent, description string) {
	if description == "" {
		return
	}

	description = strings.ReplaceAll(description, `"""`, `\"""`)

	b.WriteString(indent)
	b.WriteString(`"""`)
	b.WriteString("\n")
	for _, line := range strings.Split(description, "\n") {
		b.WriteString(indent)
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString(indent)
	b.WriteString(`"""`)
	b.WriteString("\n")
}

func quoteGraphQLString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func isValidEnumValue(name string) bool {
	switch name {
	case "true", "false", "null":
		return false
	}
	return isValidGraphQLName(name)
}

func isValidGraphQLName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_':
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}
