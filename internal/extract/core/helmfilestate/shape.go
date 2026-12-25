package helmfilestate

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/extract/core"
)

// Helmfile decodes each document of a state with yaml.v3 into its Go
// types, strictly: a key no type declares, and a value its type cannot
// take, fail the load. CheckDocument holds a document to the same, from
// the types schema.go lists, so a file Helmfile refuses makes the rule
// unknown rather than giving a value Helmfile never reads.

// ShapeError is a refusal of a document's shape, at the line of the node
// it refuses.
type ShapeError struct {
	Line int
	Text string
}

// Error is the refusal as "<line>: <text>".
func (e *ShapeError) Error() string { return strconv.Itoa(e.Line) + ": " + e.Text }

// CheckDocument refuses d, a document of a state that is not null, unless
// Helmfile's HelmState takes it, with a *ShapeError. computed reports
// whether a key is one a template computes, which the reader cannot hold
// to a type; nil when none is.
func CheckDocument(d *core.Node, computed func(key string) bool) error {
	if computed == nil {
		computed = func(string) bool { return false }
	}
	return checker{computed}.checkShape(d, "HelmState", "")
}

// checker holds a document to Helmfile's types.
type checker struct{ computed func(string) bool }

// v11Bools are the words yaml.v3 takes as a bool into a typed bool beside
// true and false, for compatibility with YAML 1.1.
var v11Bools = []string{"y", "Y", "yes", "Yes", "YES", "on", "On", "ON", "n", "N", "no", "No", "NO", "off", "Off", "OFF"}

// shapeError is a refusal of a node's shape, at its line.
func shapeError(n *core.Node, at, want string) error {
	return &ShapeError{n.Line, fmt.Sprintf("%s is %s, where Helmfile takes %s, and Helmfile refuses the file", pathName(at), shapeOf(n), want)}
}

// pathName is at for a message, "the document" for the document itself.
func pathName(at string) string {
	if at == "" {
		return "the document"
	}
	return at
}

// shapeOf names what n is, for a message.
func shapeOf(n *core.Node) string {
	if w, ok := shapeWords[n.Shape]; ok {
		return w
	}
	if n.Type == core.TypeNull {
		return "null"
	}
	if w, ok := scalarWords[n.Type]; ok {
		return w + " " + n.Text
	}
	return "the string " + strconv.Quote(n.Text)
}

// shapeWords name a mapping and a list for a message.
var shapeWords = map[core.Shape]string{core.Mapping: "a mapping", core.Sequence: "a list"}

// scalarWords name a number and a boolean for a message.
var scalarWords = map[core.ScalarType]string{core.TypeNumber: "the number", core.TypeBool: "the boolean"}

// null reports whether n is a null scalar, which every type takes as its
// zero.
func null(n *core.Node) bool { return n.Shape == core.Scalar && n.Type == core.TypeNull }

// checkShape refuses n, at the path at, unless the shape s takes it.
func (c checker) checkShape(n *core.Node, s, at string) error {
	if null(n) && s != "any" {
		return nil
	}
	if elem, ok := strings.CutPrefix(s, "list:"); ok {
		return c.checkItems(n, elem, at)
	}
	if elem, ok := strings.CutPrefix(s, "map:"); ok {
		return c.checkEntries(n, elem, at)
	}
	if name, ok := strings.CutPrefix(s, "custom:"); ok {
		return c.checkCustom(n, name, at)
	}
	if keys, ok := schema[s]; ok {
		return c.checkStruct(n, keys, at)
	}
	return checkScalar(n, s, at)
}

// checkItems refuses n unless it is a list whose items elem takes.
func (c checker) checkItems(n *core.Node, elem, at string) error {
	if n.Shape != core.Sequence {
		return shapeError(n, at, "a list")
	}
	for i, it := range n.Items {
		if err := c.checkShape(it, elem, at+"["+strconv.Itoa(i)+"]"); err != nil {
			return err
		}
	}
	return nil
}

// checkEntries refuses n unless it is a mapping whose values elem takes.
func (c checker) checkEntries(n *core.Node, elem, at string) error {
	if n.Shape != core.Mapping {
		return shapeError(n, at, "a mapping")
	}
	for i, k := range n.Keys {
		if err := c.checkShape(n.Vals[i], elem, at+"."+k); err != nil {
			return err
		}
	}
	return nil
}

// checkStruct refuses n unless it is a mapping of keys of the struct, each
// value of the shape the struct gives its key.
func (c checker) checkStruct(n *core.Node, keys map[string]string, at string) error {
	if n.Shape != core.Mapping {
		return shapeError(n, at, "a mapping")
	}
	for i, k := range n.Keys {
		if c.computed(k) {
			return &ShapeError{n.Vals[i].LineOfKey(), pathName(at) + " has a key its template computes, which errata does not read"}
		}
		s, ok := keys[k]
		if !ok {
			return &ShapeError{n.Vals[i].LineOfKey(), pathName(at) + " has the key " + strconv.Quote(k) + ", which Helmfile does not know, and Helmfile refuses the file"}
		}
		if err := c.checkShape(n.Vals[i], s, joinKey(at, k)); err != nil {
			return err
		}
	}
	return nil
}

// joinKey is the path of key k below at.
func joinKey(at, k string) string {
	if at == "" {
		return k
	}
	return at + "." + k
}

// checkCustom refuses n unless the type name, one with a YAML decode of
// its own, takes it: an inherit is a list of {template, except} or one of
// them, defaultInherit a list of names or one name, and a sub-helmfile a
// path or a mapping of its path, selectors, inherits and values.
func (c checker) checkCustom(n *core.Node, name, at string) error {
	switch name {
	case "Inherits":
		return c.checkInherits(n, at)
	case "Inherit":
		return c.checkStruct(n, inheritKeys, at)
	case "DefaultInherits":
		if n.Shape == core.Sequence {
			return c.checkItems(n, "string", at)
		}
		return checkScalar(n, "string", at)
	default: // SubHelmfileSpec
		if n.Shape == core.Mapping {
			return c.checkStruct(n, subHelmfileKeys, at)
		}
		return checkScalar(n, "any", at)
	}
}

// checkInherits refuses n unless it is a list of inherits or one inherit.
func (c checker) checkInherits(n *core.Node, at string) error {
	if n.Shape != core.Sequence {
		return c.checkStruct(n, inheritKeys, at)
	}
	for i, it := range n.Items {
		if err := c.checkShape(it, "custom:Inherit", at+"["+strconv.Itoa(i)+"]"); err != nil {
			return err
		}
	}
	return nil
}

// inheritKeys are the keys of an inherit, Helmfile's Inherit.
var inheritKeys = map[string]string{"template": "string", "except": "list:string"}

// subHelmfileKeys are the keys of a sub-helmfile written as a mapping, the
// struct its UnmarshalYAML decodes into.
var subHelmfileKeys = map[string]string{"path": "string", "selectors": "list:string", "selectorsInherited": "bool", "inherits": "list:string", "values": "list:any"}

// checkScalar refuses n unless it is a scalar the Go type s takes, as
// yaml.v3 decodes one into it: any scalar into a string, true, false and
// YAML 1.1's words into a bool, a number into an int or a float, and a
// number or a duration's text into a time.Duration.
func checkScalar(n *core.Node, s, at string) error {
	if s == "any" {
		return nil
	}
	if n.Shape != core.Scalar {
		return shapeError(n, at, "a scalar")
	}
	if takes, ok := scalarTakes[s]; ok && !takes(n) {
		return shapeError(n, at, "a "+s)
	}
	return nil
}

// scalarTakes holds, for each Go type but a string, which takes any
// scalar, whether yaml.v3 decodes the scalar n into it.
var scalarTakes = map[string]func(n *core.Node) bool{
	"bool": func(n *core.Node) bool {
		return n.Type == core.TypeBool || n.Type == core.TypeString && slices.Contains(v11Bools, n.Text)
	},
	"int":   func(n *core.Node) bool { return n.Type == core.TypeNumber && integral(n.Text) },
	"float": func(n *core.Node) bool { return n.Type == core.TypeNumber },
	"duration": func(n *core.Node) bool {
		_, err := time.ParseDuration(n.Text)
		return n.Type == core.TypeNumber && integral(n.Text) || n.Type == core.TypeString && err == nil
	},
}

// integral reports whether text, a YAML 1.2 number, is one yaml.v3 decodes
// into an int64: an integer, or a float whose value an int64 holds.
func integral(text string) bool {
	if _, err := strconv.ParseInt(strings.ReplaceAll(text, "_", ""), 0, 64); err == nil {
		return true
	}
	f, err := strconv.ParseFloat(text, 64)
	return err == nil && f >= math.MinInt64 && f <= math.MaxInt64
}
