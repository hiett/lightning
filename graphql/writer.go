package graphql

import "context"

type keysWantedKey struct{}

func WithKeys(ctx context.Context) context.Context {
	return context.WithValue(ctx, keysWantedKey{}, true)
}

func wantsKeys(ctx context.Context) bool {
	wanted, _ := ctx.Value(keysWantedKey{}).(bool)
	return wanted
}

type outputNode struct {
	e       *executor
	parent  *outputNode
	segment any
	value   any
}

func (e *executor) root() *outputNode {
	return &outputNode{e: e}
}

func (n *outputNode) child(segment any) *outputNode {
	return &outputNode{e: n.e, parent: n, segment: segment}
}

func (n *outputNode) fill(value any) {
	n.value = value
}

func (n *outputNode) fail(err error) {
	var path []any
	for node := n; node.parent != nil; node = node.parent {
		path = append(path, node.segment)
	}
	n.e.fail(nestPathErrorMulti(path, err))
}

func outputToJSON(value any) any {
	switch value := value.(type) {
	case *outputNode:
		return outputToJSON(value.value)
	case map[string]*outputNode:
		out := make(map[string]any, len(value))
		for key, node := range value {
			out[key] = outputToJSON(node)
		}
		return out
	case map[string]any:
		for key, v := range value {
			value[key] = outputToJSON(v)
		}
		return value
	case []any:
		for i, v := range value {
			value[i] = outputToJSON(v)
		}
		return value
	default:
		return value
	}
}
