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
	"bytes"
	"fmt"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"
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

// KeptAsString reports whether the loader holds the plain scalar text as
// text itself when it loads it into a string field, as Helm loads a
// Chart.yaml's version: the library writes a number back with 32 bits of
// precision, so 1.10 is 1.1 and 0.123456789 is 0.12345679, and a bool as
// true or false.
func KeptAsString(text string) bool {
	var v struct {
		V *string `json:"v"`
	}
	return yaml.Unmarshal([]byte("v: "+text), &v) == nil && v.V != nil && *v.V == text
}

// RenamedKey is the first plain key of data, a YAML file, that the loader
// reads as another key, with its line and the key it becomes; found is
// false when there is none. A quoted key, and one tagged !!str, are kept.
// loads is "" for a key whose reading errata cannot tell: one with any
// other tag, which is no plain reading, and one the loader does not read
// as a key on its own. A merge key, <<, is the loader's merge and no
// key. data has parsed as YAML already; a file that does not parse here
// has no key to report past where it stops. The loader is asked once for
// all the distinct texts of the keys (keptKeys), so the cost is that of a
// load of the file, whatever the number of keys.
func RenamedKey(data []byte) (line int, key, loads string, found bool) {
	keys := plainKeys(data)
	kept := map[string]bool{}
	keptKeys(distinct(keys), kept)
	for _, k := range keys {
		if k.Style&yamlv3.TaggedStyle != 0 {
			return k.Line, k.Value, "", true
		}
		if kept[k.Value] {
			continue
		}
		loads := loadsAsKey(k.Value)
		if loads != k.Value {
			return k.Line, k.Value, loads, true
		}
		// Asked once: the same text written again further on is kept.
		kept[k.Value] = true
	}
	return 0, "", "", false
}

// plainKeys is the keys of each document of data, in the order they are
// written, whose text the loader does not keep for its style: all but a
// quoted key, one tagged !!str and a merge key.
func plainKeys(data []byte) []*yamlv3.Node {
	var keys []*yamlv3.Node
	dec := yamlv3.NewDecoder(bytes.NewReader(data))
	for {
		var doc yamlv3.Node
		if dec.Decode(&doc) != nil {
			return keys
		}
		walkKeys(&doc, &keys)
	}
}

// walkKeys adds to keys the plain keys under n, in the order they are
// written, a mapping's own before those below it. An alias is not
// followed: the node it repeats stands, and is walked, where its anchor
// is.
func walkKeys(n *yamlv3.Node, keys *[]*yamlv3.Node) {
	if n.Kind == yamlv3.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			if k := keyNode(n.Content[i]); k != nil && !keptForStyle(k) {
				*keys = append(*keys, k)
			}
		}
	}
	for _, c := range n.Content {
		walkKeys(c, keys)
	}
}

// keptForStyle reports whether the loader keeps the key k as written
// whatever its text: a quoted key, one tagged !!str and a merge key.
func keptForStyle(k *yamlv3.Node) bool {
	const quoted = yamlv3.DoubleQuotedStyle | yamlv3.SingleQuotedStyle | yamlv3.LiteralStyle | yamlv3.FoldedStyle
	return k.Style&quoted != 0 || k.Value == "<<" || k.Style&yamlv3.TaggedStyle != 0 && k.Tag == "!!str"
}

// keyNode is the scalar k writes as a key, through an alias, or nil when
// it is no scalar.
func keyNode(k *yamlv3.Node) *yamlv3.Node {
	if k.Kind == yamlv3.AliasNode {
		k = k.Alias
	}
	if k == nil || k.Kind != yamlv3.ScalarNode {
		return nil
	}
	return k
}

// distinct is the texts of keys, each once, in the order first written.
func distinct(keys []*yamlv3.Node) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		if !seen[k.Value] {
			seen[k.Value] = true
			out = append(out, k.Value)
		}
	}
	return out
}

// keptKeys sets kept[t] for each of texts the loader keeps as the key t,
// asking it of all of them in one load: a mapping of each text (asKey) to
// its place in texts. A text is kept when its place is under its own text.
// Of two texts the loader reads as one key, as true and yes, one place is
// left, so neither is kept by the other's, and RenamedKey asks the one it
// keeps alone. A text over lines is not asked, since it would end the key
// it is written in and fail the load. When the load fails anyway, none is
// kept, and RenamedKey asks each key alone.
func keptKeys(texts []string, kept map[string]bool) {
	var b strings.Builder
	for i, t := range texts {
		if !strings.ContainsAny(t, "\n\r") {
			b.WriteString(asKey(t, i+1))
		}
	}
	var m map[string]int
	if loadKeys([]byte(b.String()), &m) != nil {
		return
	}
	for i, t := range texts {
		kept[t] = m[t] == i+1
	}
}

// maxImplicitKey is the longest key YAML writes before its colon, in
// bytes; a longer one takes the ? form.
const maxImplicitKey = 1024

// asKey is the line of a mapping that writes the plain key text with the
// value v: text: v, as a values file writes a key, or, for a text longer
// than an implicit key may be, ? text and : v on the next line. The ? form
// reads the last colon of a key such as a: as the value's, so it is kept
// for the keys the implicit form cannot write.
func asKey(text string, v int) string {
	if len(text) > maxImplicitKey {
		return fmt.Sprintf("? %s\n: %d\n", text, v)
	}
	return fmt.Sprintf("%s: %d\n", text, v)
}

// loadKeys is the load RenamedKey asks the loader with, sigs.k8s.io/yaml's
// Unmarshal; a test counts its calls, since what the cost of RenamedKey
// grows with is how often it loads.
var loadKeys = yaml.Unmarshal

// loadsAsKey is the key the loader reads the plain key text as, or "" for
// one it refuses.
func loadsAsKey(text string) string {
	var m map[string]int
	if loadKeys([]byte(asKey(text, 0)), &m) != nil {
		return ""
	}
	for k := range m {
		return k
	}
	return ""
}

// FirstDocumentEmpty reports whether the first document of data, a YAML
// file, holds nothing, as the loader reads it: it reads the first document
// alone, where errata's parse leaves out a document that holds nothing, so
// Helm reads the Chart.yaml ---, ---, name: a as one that names no chart,
// and ~, ---, name: a too. A file the loader does not read is not empty
// here; it has no first document to read.
func FirstDocumentEmpty(data []byte) bool {
	j, err := yaml.YAMLToJSON(data)
	return err == nil && string(j) == "null"
}
