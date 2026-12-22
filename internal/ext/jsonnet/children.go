package jsonnet

import (
	"reflect"

	"github.com/google/go-jsonnet/ast"
)

// nodeType is the interface every node of go-jsonnet's syntax implements.
var nodeType = reflect.TypeFor[ast.Node]()

// nodeBase and locationRange are the structs that hold no node: a node's
// place and fodder, and a place, whose pointer to its file's lines a walk
// would otherwise read again at every node that holds one.
var (
	nodeBase      = reflect.TypeFor[ast.NodeBase]()
	locationRange = reflect.TypeFor[ast.LocationRange]()
)

// children are every node n holds, at any depth of its own fields, in
// field order: the nodes of its fields, of the structs, pointers and
// slices it holds, such as an object's fields and a function's
// parameters, but not below a node, which is a child of its own.
//
// go-jsonnet's own toolutils.Children leaves out the target of an index
// written with a dot, std.native among them (internal/parser/context.go
// returns nil for an Index with an Id), so a guard walking with it would
// never see a std. This reads every field instead, so a field a later
// go-jsonnet adds is walked without a change here.
func children(n ast.Node) []ast.Node {
	var out []ast.Node
	v := reflect.ValueOf(n)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	for i := range v.NumField() {
		out = collect(v.Field(i), out)
	}
	return out
}

// collect appends the nodes v holds to out.
func collect(v reflect.Value, out []ast.Node) []ast.Node {
	if !v.IsValid() || !v.CanInterface() {
		return out
	}
	if v.Type().Implements(nodeType) {
		return appendNode(v, out)
	}
	return within(v, out)
}

// appendNode appends v, a pointer or an interface that implements
// ast.Node, to out, unless it is nil.
func appendNode(v reflect.Value, out []ast.Node) []ast.Node {
	if v.IsNil() {
		return out
	}
	return append(out, v.Interface().(ast.Node))
}

// within appends the nodes v, which is no node, holds to out.
func within(v reflect.Value, out []ast.Node) []ast.Node {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return out
		}
		return collect(v.Elem(), out)
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			out = collect(v.Index(i), out)
		}
	case reflect.Struct:
		return structFields(v, out)
	default:
		// A scalar, a map, a func or a chan holds no node.
	}
	return out
}

// structFields appends the nodes the fields of the struct v hold to out, unless
// v holds no node by its type.
func structFields(v reflect.Value, out []ast.Node) []ast.Node {
	if t := v.Type(); t == nodeBase || t == locationRange {
		return out
	}
	for i := range v.NumField() {
		out = collect(v.Field(i), out)
	}
	return out
}
