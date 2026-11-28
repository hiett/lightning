package relay

import (
	"fmt"
	"reflect"

	"github.com/hiett/lightning"
	"github.com/hiett/lightning/graphql"
)

// ID is a global identifier that must name a T. It travels as an ID and
// arrives decoded; an identifier of another type is a client error.
//
//	type SetDoneArgs struct {
//	    ID   relay.ID[Task]
//	    Done bool
//	}
type ID[T any] struct {
	Local string
}

func (i ID[T]) String() string { return i.Local }

func (ID[T]) nodeGoType() reflect.Type {
	goType := reflect.TypeFor[T]()
	for goType.Kind() == reflect.Ptr {
		goType = goType.Elem()
	}
	return goType
}

func (i *ID[T]) setLocal(local string) { i.Local = local }

type typedID interface {
	nodeGoType() reflect.Type
	setLocal(string)
}

func (r *Relay) claimTypedIDs(b *lightning.Builder) {
	b.ScalarShapes(func(goType reflect.Type) *lightning.ScalarBinding {
		if goType.Kind() != reflect.Struct || !reflect.PointerTo(goType).Implements(reflect.TypeFor[typedID]()) {
			return nil
		}
		nodeGoType := reflect.New(goType).Interface().(typedID).nodeGoType()

		return &lightning.ScalarBinding{
			Name: "ID",
			Encode: func(value any) (any, error) {
				name, err := r.nodeName(nodeGoType)
				if err != nil {
					return nil, err
				}
				return r.codec.Encode(name, fmt.Sprint(value))
			},
			Decode: func(value any) (any, error) {
				want, err := r.nodeName(nodeGoType)
				if err != nil {
					return nil, err
				}
				typeName, local, err := r.decode(value)
				if err != nil {
					return nil, err
				}
				if typeName != want {
					return nil, graphql.NewClientError("expected the global id of a %s, but this one names a %s", want, typeName)
				}
				out := reflect.New(goType)
				out.Interface().(typedID).setLocal(local)
				return out.Elem().Interface(), nil
			},
		}
	})
}

func (r *Relay) nodeName(goType reflect.Type) (string, error) {
	node, ok := r.nodes[goType]
	if !ok {
		return "", fmt.Errorf("relay.ID[%s]: %s is not registered with relay.Node", goType, goType)
	}
	if node.name == "" {
		return "", fmt.Errorf("relay.ID[%s]: %s is not declared with lightning.Object", goType, goType)
	}
	return node.name, nil
}
