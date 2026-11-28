// Package relay adds Relay's conventions to a lightning schema: the Node
// interface, global identifiers and cursor connections.
//
//	b := lightning.New(relay.Plugin())
//	lightning.Object[Task](b)
//	relay.Node(b, tasks)
//	relay.Connection(b.Query(), "tasks", store.Tasks)
package relay

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
)

// Identified is a type that knows its own local identifier.
type Identified interface {
	NodeID() string
}

// Codec converts between a type name with a local identifier and the opaque
// global identifier a client sees.
type Codec interface {
	Encode(typeName, localID string) (string, error)
	Decode(globalID string) (typeName, localID string, err error)
}

// Base64Codec encodes "TypeName:localID" as base64, Relay's convention. It
// obscures identifiers but does not protect them.
type Base64Codec struct{}

func (Base64Codec) Encode(typeName, localID string) (string, error) {
	if strings.Contains(typeName, ":") {
		return "", fmt.Errorf("a type name may not contain a colon: %q", typeName)
	}
	return base64.StdEncoding.EncodeToString([]byte(typeName + ":" + localID)), nil
}

func (Base64Codec) Decode(globalID string) (string, string, error) {
	decoded, err := base64.StdEncoding.DecodeString(globalID)
	if err != nil {
		return "", "", errors.New("malformed global id")
	}
	typeName, localID, ok := strings.Cut(string(decoded), ":")
	if !ok || typeName == "" {
		return "", "", errors.New("malformed global id")
	}
	return typeName, localID, nil
}

// Relay is the plugin.
type Relay struct {
	codec       Codec
	maxPageSize int32

	nodes           map[reflect.Type]*nodeType
	byName          map[string]*nodeType
	connectionTypes map[string]graphql.Type
}

type nodeType struct {
	goType  reflect.Type
	name    string
	localID func(value any) (string, error)
	load    func(ctx context.Context, localIDs []string) ([]any, error)
}

// Option configures the plugin.
type Option func(*Relay)

// WithCodec replaces the global identifier format.
func WithCodec(codec Codec) Option {
	return func(r *Relay) { r.codec = codec }
}

// WithMaxPageSize caps how many edges a connection returns. The default is 500.
func WithMaxPageSize(n int32) Option {
	return func(r *Relay) { r.maxPageSize = n }
}

// Plugin returns the Relay plugin.
func Plugin(options ...Option) *Relay {
	r := &Relay{
		codec:           Base64Codec{},
		maxPageSize:     500,
		nodes:           map[reflect.Type]*nodeType{},
		byName:          map[string]*nodeType{},
		connectionTypes: map[string]graphql.Type{},
	}
	for _, option := range options {
		option(r)
	}
	return r
}

func (r *Relay) PluginName() string { return "relay" }

// Codec returns the codec in use.
func (r *Relay) Codec() Codec { return r.codec }

func (r *Relay) Install(b *lightning.Builder) error {
	lightning.ScalarAs[GID](b, "ID",
		func(id GID) (any, error) { return r.codec.Encode(id.Type, id.Local) },
		func(value any) (GID, error) {
			typeName, local, err := r.decode(value)
			return GID{Type: typeName, Local: local}, err
		})
	r.claimTypedIDs(b)
	return nil
}

func (r *Relay) decode(value any) (typeName, localID string, err error) {
	text, err := asID(value)
	if err != nil {
		return "", "", err
	}
	typeName, localID, err = r.codec.Decode(text)
	if err != nil {
		return "", "", graphql.NewClientError("%s", err)
	}
	return typeName, localID, nil
}

func find(b *lightning.Builder) (*Relay, error) {
	for _, p := range b.Plugins() {
		if r, ok := p.(*Relay); ok {
			return r, nil
		}
	}
	return nil, errors.New("the relay plugin is not installed; pass relay.Plugin() to lightning.New")
}

// Node registers T as a Relay node, identified by its NodeID method and loaded
// by loader. T is a pointer type, such as *Task.
//
//	func (t *Task) NodeID() string { return t.Key }
//
//	relay.Node(b, lightning.NewLoader(store.TasksByID))
//
// T gains an id field, joins the Node interface, and can be fetched with
// node(id:) and nodes(ids:).
func Node[T Identified](b *lightning.Builder, loader *lightning.Loader[string, T]) {
	NodeFunc(b, func(value T) string { return value.NodeID() }, loader)
}

// NodeFunc is Node for a type without a NodeID method.
func NodeFunc[T any](b *lightning.Builder, localID func(T) string, loader *lightning.Loader[string, T]) {
	r, err := find(b)
	if err != nil {
		b.Errorf("relay.Node: %s", err)
		return
	}
	if reflect.TypeFor[T]().Kind() != reflect.Ptr {
		b.Errorf("relay.Node: %s is not a pointer type", reflect.TypeFor[T]())
		return
	}
	goType := reflect.TypeFor[T]().Elem()
	if _, ok := r.nodes[goType]; ok {
		b.Errorf("relay.Node: %s is registered twice", goType)
		return
	}

	r.nodes[goType] = &nodeType{
		goType: goType,
		localID: func(value any) (string, error) {
			typed, ok := value.(T)
			if !ok {
				if v := reflect.ValueOf(value); v.IsValid() && v.Type() == goType {
					ptr := reflect.New(goType)
					ptr.Elem().Set(v)
					typed, ok = ptr.Interface().(T)
				}
			}
			if !ok || reflect.ValueOf(typed).IsNil() {
				return "", fmt.Errorf("expected a %s, got %T", goType, value)
			}
			return localID(typed), nil
		},
		load: func(ctx context.Context, localIDs []string) ([]any, error) {
			values, err := loader.LoadMany(ctx, localIDs)
			if err != nil {
				return nil, err
			}
			out := make([]any, len(values))
			for i, v := range values {
				if !reflect.ValueOf(v).IsNil() {
					out[i] = v
				}
			}
			return out, nil
		},
	}
}

func (r *Relay) BeforeBuild(b *lightning.Builder) error {
	if len(r.nodes) == 0 {
		return nil
	}

	for _, declared := range b.DeclaredTypes() {
		node, ok := r.nodes[declared.GoType()]
		if !ok {
			continue
		}
		switch {
		case !declared.IsObject():
			return fmt.Errorf("%s is registered as a node but is not an object type", declared.Name())
		case declared.Name() == "Node":
			return fmt.Errorf("the name Node is reserved for the Node interface; give %s another name", declared.GoType())
		case declared.HasField("id"):
			return fmt.Errorf("%s already has an id field, and being a node adds one", declared.Name())
		}
		node.name = declared.Name()
		r.byName[node.name] = node

		declared.AddField("id", r.idField(func(any) (*nodeType, error) { return node, nil }))
		declared.SetKeyField(&graphql.Field{
			Type:           &graphql.NonNull{Type: lightning.ScalarType("String")},
			ParseArguments: noArguments,
			Inline:         true,
			Resolve: func(_ context.Context, source, _ any) (any, error) {
				return node.localID(source)
			},
		})
	}

	for goType, node := range r.nodes {
		if node.name == "" {
			return fmt.Errorf("%s is registered as a node but was never declared with lightning.Object", goType)
		}
	}

	r.addRootFields(b)
	r.addIDToInterfaces(b)
	return nil
}

func (r *Relay) idField(nodeFor func(source any) (*nodeType, error)) *graphql.Field {
	return &graphql.Field{
		Type:           &graphql.NonNull{Type: idScalar()},
		Description:    "A globally unique identifier.",
		ParseArguments: noArguments,
		Inline:         true,
		Resolve: func(_ context.Context, source, _ any) (any, error) {
			node, err := nodeFor(source)
			if err != nil {
				return nil, err
			}
			localID, err := node.localID(source)
			if err != nil {
				return nil, err
			}
			return r.codec.Encode(node.name, localID)
		},
	}
}

// addIDToInterfaces gives an interface an id field when all of its members are
// nodes.
func (r *Relay) addIDToInterfaces(b *lightning.Builder) {
	for _, declared := range b.DeclaredTypes() {
		members := declared.Members()
		if !declared.IsInterface() || len(members) == 0 || declared.HasField("id") {
			continue
		}
		allNodes := true
		for _, member := range members {
			_, isNode := r.nodes[member.GoType()]
			allNodes = allNodes && isNode
		}
		if allNodes {
			declared.AddField("id", r.idField(r.nodeFor))
		}
	}
}

func (r *Relay) AfterBuild(b *lightning.Builder, schema *graphql.Schema) error {
	iface := r.nodeInterface(schema)
	if iface == nil {
		return nil
	}
	for _, node := range r.nodes {
		built, err := b.BuiltType(node.goType)
		if err != nil {
			return err
		}
		object := unwrapNonNull(built).(*graphql.Object)
		iface.PossibleTypes[node.name] = object
		object.Interfaces[iface.Name] = iface
	}
	return nil
}

func idScalar() *graphql.Scalar {
	return &graphql.Scalar{Type: "ID"}
}

func noArguments(args any) (any, error) {
	if m, ok := args.(map[string]any); ok && len(m) > 0 {
		return nil, errors.New("no arguments expected")
	}
	return nil, nil
}
