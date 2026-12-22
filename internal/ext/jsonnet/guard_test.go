package jsonnet

import (
	"testing"
)

// std.native is taken only called at once with a literal name and called
// again; then the value is unknown, as calling the null an unregistered
// native is fails. Any other use is refused before it evaluates: a test
// of std.native('x') reads null here and a function under a tool that
// registers it. Planted break: calledAtOnce not asking for the outer
// call, which read the null test as 'no'.
func TestStdNativeIsTakenOnlyAsACall(t *testing.T) {
	fs := files("main.jsonnet", "{\n  v: if std.native('parseYaml') == null then 'no' else 'yes',\n  w: 'x',\n}\n")
	wantContains(t, read(t, specOf("v", opts{}), fs...), "error: ", "main.jsonnet:2", "std.native is taken other than as std.native('name')(...)")
	// The refusal is of the file: every value of it is unknown.
	wantContains(t, read(t, specOf("w", opts{}), fs...), "error: ", "std.native")
	fs = files("main.jsonnet", "{\n  v: std.native('parseYaml')('a: 1'),\n  w: 'x',\n}\n")
	wantContains(t, read(t, specOf("v", opts{}), fs...), "error: ", "main.jsonnet:2")
	want(t, read(t, specOf("w", opts{}), fs...), "main.jsonnet:3=x")
	for _, code := range []string{
		"local f = std.native('x'); { v: f(1) }",
		"local n = 'native'; { v: std[n]('x')(1) }",
		"local s = std; { v: s.native('x')(1) }",
		"{ v: std['native']('x') }",
		"{ v: std.native(std.toString('x'))(1) }",
		"{ v: (std.native('x'))(1) }",
		"{ v: std.thisFile }",
		"{ v: std['nat\\u0069ve'] == null }",
		"{ v: std['this\\x46ile'] }",
	} {
		wantContains(t, read(t, specOf("v", opts{}), files("main.jsonnet", code)...), "error: ", "main.jsonnet:1")
	}
}

// std indexed by a literal name without an escape is a function of std,
// as std.name is. Planted break: stdUse refusing every std['name'].
func TestStdIndexedByALiteralNameIsTaken(t *testing.T) {
	want(t, read(t, specOf("v", opts{}), files("main.jsonnet", "{ v: std['length']([1, 2]) }")...), "main.jsonnet:1=2")
}

// A file an import reads is held to the guard as the entry is.
func TestAnImportedFileIsGuarded(t *testing.T) {
	fs := files("main.jsonnet", "{ v: (import 'lib.libsonnet').v }\n", "lib.libsonnet", "local s = std;\n{ v: 1 }\n")
	wantContains(t, read(t, specOf("v", opts{}), fs...), "error: ", "lib.libsonnet:1", "std stands as a value")
}
