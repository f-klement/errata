package devloop

import (
	"fmt"

	"github.com/f-klement/errata/internal/extract/core"
)

// Skaffold and DevSpace each parse a configuration strictly into their
// types: a key its type does not have fails the read, as a typo does. The
// plugin holds a file to the keys of each tool's published schema, which
// schema_keys.go holds, generated from the schemas (schema_test.go).

// schemaTypes is the types of a tool's schema whose keys the plugin
// checks, by name. A type it does not hold, such as a map of strings or a
// value the schema leaves open, takes any key.
type schemaTypes map[string]keySet

// keySet is the keys a type takes, each with the type of its value.
type keySet map[string]valueType

// valueType is the type of a key's value: a type of the schema by name,
// or a list of them, or with mapOf a map whose every value is one; or ""
// for a value whose keys are not checked. With lax, the type takes any
// key, at it and below it, as Skaffold reads it leniently. kind is the
// shape of node its Go type holds and item the shape of each item of a
// list or value of a map, which checkShapes holds a Skaffold file to;
// a DevSpace type leaves both shapeAny.
type valueType struct {
	name       string
	mapOf, lax bool
	kind, item shape
}

// unknownKey is the path and the node of the first key, in n or below it,
// that its type, typ of types, does not take, or "" and nil when there is
// none. n of a list is each of its items. A value that is no mapping or
// list is not checked here: its tool refuses it by its type, which
// checkTypes and the tools' readers hold to where the plugin reads it.
func unknownKey(types schemaTypes, typ string, n *core.Node, path string) (string, *core.Node) {
	keys, checked := types[typ]
	switch {
	case !checked || n == nil:
		return "", nil
	case isSequence(n):
		return unknownItem(types, typ, n, path)
	case !isMapping(n):
		return "", nil
	}
	for i, k := range n.Keys {
		p := joinKey(path, k)
		v, ok := keys[k]
		if !ok {
			return p, n.Vals[i]
		}
		if bad, at := unknownValue(types, v, n.Vals[i], p); at != nil {
			return bad, at
		}
	}
	return "", nil
}

// unknownItem is unknownKey for each item of the list n.
func unknownItem(types schemaTypes, typ string, n *core.Node, path string) (string, *core.Node) {
	for i, item := range n.Items {
		if p, bad := unknownKey(types, typ, item, fmt.Sprintf("%s[%d]", path, i)); bad != nil {
			return p, bad
		}
	}
	return "", nil
}

// unknownValue is unknownKey for a value of the type v at path.
func unknownValue(types schemaTypes, v valueType, n *core.Node, path string) (string, *core.Node) {
	if v.lax {
		return "", nil
	}
	if !v.mapOf {
		return unknownKey(types, v.name, n, path)
	}
	if !isMapping(n) {
		return "", nil
	}
	for i, k := range n.Keys {
		if p, bad := unknownKey(types, v.name, n.Vals[i], joinKey(path, k)); bad != nil {
			return p, bad
		}
	}
	return "", nil
}

// joinKey is the path of the key k below path.
func joinKey(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

// keyLine is the line of the key whose value is n: its KeyLine, or its
// Line where the reader sets none.
func keyLine(n *core.Node) int {
	if n.KeyLine > 0 {
		return int(n.KeyLine)
	}
	return n.Line
}

// checkKeys refuses n, of the type root at path in a configuration of
// tool, when a key in it is none of the schema types' for its type.
func checkKeys(file, tool, schema string, types schemaTypes, root string, n *core.Node, path string) error {
	path, bad := unknownKey(types, root, n, path)
	if bad == nil {
		return nil
	}
	return fmt.Errorf("%s:%d: %s is no key of %s's schema for %s, so %s refuses the file", file, keyLine(bad), core.Quote(path), tool, schema, tool)
}
