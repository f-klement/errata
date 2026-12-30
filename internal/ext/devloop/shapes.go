package devloop

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// shape is the kind of YAML node a Go type of Skaffold's holds, as
// yaml.v3, which Skaffold decodes a configuration with, decodes a node
// into it. A null fits every shape, as yaml.v3 leaves the zero value.
type shape uint8

// The shapes, each with what it holds.
const (
	// shapeAny holds any node: a value Skaffold leaves open, such as a
	// JSON patch's value, an IntOrString, which takes the text of any
	// node, and the top of a type Skaffold reads leniently (skaffoldLax).
	shapeAny shape = iota
	// shapeString holds any scalar, as yaml.v3 decodes any into a
	// string, !!binary data among them.
	shapeString
	// shapeBool holds a bool, or a string yaml.v3 reads as YAML 1.1's
	// bools where it decodes into a bool, such as yes and off.
	shapeBool
	// shapeInt holds an int, or a float that yaml.v3 casts to one,
	// such as 3.5, up to 2^63 (intCast).
	shapeInt
	// shapeStruct holds a mapping whose keys are a type's fields.
	shapeStruct
	// shapeMap holds a mapping whose every value is of the item shape.
	shapeMap
	// shapeList holds a sequence whose every item is of the item shape.
	shapeList
)

// shapeNames say what each shape holds, in the order of the shapes.
var shapeNames = []string{"anything", "a scalar", "a bool", "an int", "a mapping", "a mapping", "a list"}

// yamlBools are the strings yaml.v3 decodes into a bool, which YAML 1.2
// reads as strings and YAML 1.1 read as bools.
var yamlBools = map[string]bool{"y": true, "Y": true, "yes": true, "Yes": true, "YES": true, "on": true, "On": true, "ON": true,
	"n": true, "N": true, "no": true, "No": true, "NO": true, "off": true, "Off": true, "OFF": true}

// holds reports whether yaml.v3 decodes n into a Go value of the shape
// s: a null into any, !!binary data into a string, the yaml reader having
// refused data that is no base64 already, and otherwise as shapeNames
// say. Another node
// the file does not write, under a tag errata does not know, is taken.
func (s shape) holds(n *core.Node) bool {
	switch {
	case isNull(n) || s == shapeAny:
		return true
	case n.Form == core.FormBinary:
		return s == shapeString
	case n.NotLiteral:
		return true
	case s == shapeList:
		return isSequence(n)
	case s >= shapeStruct:
		return isMapping(n)
	}
	return n.Shape == core.Scalar && s.takesScalar(n)
}

// takesScalar reports whether yaml.v3 decodes the scalar n into a Go value
// of the scalar shape s.
func (s shape) takesScalar(n *core.Node) bool {
	switch s {
	case shapeBool:
		return n.Type == core.TypeBool || n.Type == core.TypeString && yamlBools[n.Text]
	case shapeInt:
		return n.Type == core.TypeNumber && intCast(n.Text)
	default:
		return true
	}
}

// intCast reports whether yaml.v3 decodes the number text into an int64,
// as it does on amd64: an int it holds, or a float up to 2^63, which it
// casts, -.inf and any float below -2^63 to the least int64. An int past
// int64 yaml.v3 holds as a uint64, and refuses; .inf and .nan it refuses.
func intCast(text string) bool {
	plain := strings.ReplaceAll(text, "_", "")
	if _, err := strconv.ParseInt(plain, 0, 64); err == nil {
		return true
	}
	if strings.EqualFold(plain, "-.inf") {
		return true
	}
	f, err := strconv.ParseFloat(plain, 64)
	return err == nil && strings.ContainsAny(plain, ".eE") && !strings.ContainsAny(plain, "xXnN") && f <= math.Exp2(63)
}

// checkShapes refuses n, a configuration of the Skaffold apiVersion
// version, when a value in it is of a shape its Go type cannot hold,
// which Skaffold refuses as it decodes the file.
func checkShapes(file, version string, n *core.Node) error {
	path, bad, want := badShape(skaffoldSchemas[version], valueType{name: "SkaffoldConfig", kind: shapeStruct}, n, "")
	if bad == nil {
		return nil
	}
	return fmt.Errorf("%s:%d: %s holds %s where Skaffold's type for %s takes %s, so Skaffold refuses the file",
		file, keyLine(bad), core.Quote(path), nodeWhat(bad), version, shapeNames[want])
}

// nodeWhat says what n is: a mapping, a list, !!binary data, or a
// number, a bool or a string as it is written.
func nodeWhat(n *core.Node) string {
	switch {
	case n.Shape == core.Mapping:
		return "a mapping"
	case n.Shape == core.Sequence:
		return "a list"
	case n.Form == core.FormBinary:
		return "!!binary data"
	}
	return scalarNames[n.Type] + " " + core.Quote(n.Text)
}

// scalarNames name each type of scalar, in the order of core's types.
var scalarNames = []string{"the string", "the number", "the bool", "the null"}

// badShape is the path and the node of the first value, n or one below
// it, of a shape its type, v of types, cannot hold, with the shape the
// type takes, or "", nil and shapeAny. A parsed node's items and values
// are never nil.
func badShape(types schemaTypes, v valueType, n *core.Node, path string) (string, *core.Node, shape) {
	if !v.kind.holds(n) {
		return path, n, v.kind
	}
	each := valueType{name: v.name, kind: v.item}
	switch {
	case v.kind == shapeList && isSequence(n):
		return badItems(types, each, n, path)
	case v.kind == shapeMap && isMapping(n):
		return badValues(types, each, n, path)
	case v.name != "" && isMapping(n):
		return badValues(types, valueType{}, n, path, types[v.name])
	}
	return "", nil, shapeAny
}

// badItems is badShape for each item of the list n, of the type each.
func badItems(types schemaTypes, each valueType, n *core.Node, path string) (string, *core.Node, shape) {
	for i, item := range n.Items {
		if p, bad, want := badShape(types, each, item, fmt.Sprintf("%s[%d]", path, i)); bad != nil {
			return p, bad, want
		}
	}
	return "", nil, shapeAny
}

// badValues is badShape for each value of the mapping n: of the type each,
// or with fields, of the type of its key there, a key fields lacks being
// left to checkKeys.
func badValues(types schemaTypes, each valueType, n *core.Node, path string, fields ...keySet) (string, *core.Node, shape) {
	for i, k := range n.Keys {
		v := each
		if len(fields) > 0 {
			v = fields[0][k]
		}
		if p, bad, want := badShape(types, v, n.Vals[i], joinKey(path, k)); bad != nil {
			return p, bad, want
		}
	}
	return "", nil, shapeAny
}
