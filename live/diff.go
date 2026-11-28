package live

import (
	"bytes"
	"reflect"
	"strconv"
)

// diff describes how to turn old into new. It returns nil when they are equal.
//
// A changed scalar is its new value. Any other replaced value is wrapped in a
// one-element list, and a removed field is an empty list. A changed object is
// a map of its changed fields. A changed list is a map of changed indices,
// plus, if items moved, "$": where each item came from, as old indices, runs
// of [start, length], or -1 for a new item. Items are matched by their id, or
// failing that their cursor, so a list that grows at the front sends only the
// new item.
func diff(old, new any) any {
	switch old := old.(type) {
	case map[string]any:
		return diffObject(old, new)
	case []any:
		return diffList(old, new)
	case []byte:
		if new, ok := new.([]byte); ok && bytes.Equal(old, new) {
			return nil
		}
		return replaced(new)
	default:
		if old != new {
			return replaced(new)
		}
		return nil
	}
}

func replaced(value any) any {
	switch value.(type) {
	case bool, string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return value
	default:
		return []any{value}
	}
}

func diffObject(old map[string]any, newValue any) any {
	new, ok := newValue.(map[string]any)
	if !ok || identity(old) != identity(new) {
		return replaced(newValue)
	}

	changes := map[string]any{}
	for k := range old {
		if _, ok := new[k]; !ok {
			changes[k] = []any{}
		}
	}
	for k, v := range new {
		previous, ok := old[k]
		if !ok {
			changes[k] = replaced(v)
		} else if d := diff(previous, v); d != nil {
			changes[k] = d
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return changes
}

func diffList(old []any, newValue any) any {
	new, ok := newValue.([]any)
	if !ok {
		return replaced(newValue)
	}

	from := origins(old, new)
	changes := map[string]any{}
	if moved(from, len(old)) {
		changes["$"] = compress(from)
	}
	for i, item := range new {
		var previous any
		if from[i] >= 0 {
			previous = old[from[i]]
		}
		if d := diff(previous, item); d != nil {
			changes[strconv.Itoa(i)] = d
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return changes
}

// identity is what an item is matched by across two versions of a list.
func identity(item any) any {
	if object, ok := item.(map[string]any); ok {
		if id, ok := object["id"]; ok {
			return id
		}
		return object["cursor"]
	}
	if item != nil && reflect.TypeOf(item).Comparable() {
		return item
	}
	return nil
}

// origins gives, for each new item, the index of the old item it matches, or
// -1.
func origins(old, new []any) []int {
	available := map[any][]int{}
	for i, item := range old {
		key := identity(item)
		available[key] = append(available[key], i)
	}
	from := make([]int, len(new))
	for i, item := range new {
		key := identity(item)
		if candidates := available[key]; len(candidates) > 0 {
			from[i] = candidates[0]
			available[key] = candidates[1:]
		} else {
			from[i] = -1
		}
	}
	return from
}

func moved(from []int, oldLen int) bool {
	if len(from) != oldLen {
		return true
	}
	for i, j := range from {
		if i != j {
			return true
		}
	}
	return false
}

func compress(from []int) []any {
	out := []any{}
	for i := 0; i < len(from); {
		if from[i] == -1 {
			out = append(out, -1)
			i++
			continue
		}
		j := i + 1
		for j < len(from) && from[j] == from[i]+(j-i) {
			j++
		}
		if j-i == 1 {
			out = append(out, from[i])
		} else {
			out = append(out, [2]int{from[i], j - i})
		}
		i = j
	}
	return out
}
