// Package yaml11 is what a loader that reads YAML with sigs.k8s.io/yaml,
// as Helm, kubectl and kustomize do, makes of a plain scalar. That library
// reads YAML 1.1 with goyaml.v2 and turns the result into JSON, so the
// plain yes is the bool true, 0777 the number 511 and 1.10 the number
// 1.1, where YAML 1.2, which errata's tree reads, keeps each as written.
// Every answer is the library's own: the package loads the scalar with it
// and keeps no list of words or patterns, so it changes when the library
// does. Readers of the formats those tools load share it, since no reader
// imports another.
package yaml11

import (
	"fmt"
	"strings"

	"sigs.k8s.io/yaml"
)

// load is the value the plain scalar text loads as into an interface{},
// as Helm loads a values file: a string, a bool, a float64 or nil. ok is
// false when text does not load as one scalar on its own, and for a text
// over lines, such as a plain scalar folded to yes, a blank line and an
// indented ---, which written after v: would end its document and load as
// another scalar.
func load(text string) (v any, ok bool) {
	if strings.ContainsAny(text, "\n\r") {
		return nil, false
	}
	var m map[string]any
	if yaml.Unmarshal([]byte("v: "+text), &m) != nil || len(m) != 1 {
		return nil, false
	}
	v, ok = m["v"]
	return v, ok
}

// Kept reports whether the loader holds the plain scalar text as text
// itself: loaded into an interface{}, as Helm loads its values, and
// printed as Go's fmt prints it, as a template prints a value. 8080 and
// true are kept; yes, True, 0777, 0x1F, 1e3, 1.10 and 1000000, which
// prints as 1e+06, are not, and nor is a null, which prints as no text.
func Kept(text string) bool {
	v, ok := load(text)
	return ok && v != nil && fmt.Sprint(v) == text
}
