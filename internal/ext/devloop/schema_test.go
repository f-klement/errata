package devloop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The key tables of schema_keys.go are generated from the schemas the
// tools publish, which are not in the CI image:
//
//	ERRATA_DEVLOOP_SCHEMAS=<dir> go test ./internal/ext/devloop -run TestKeyTablesHoldToTheSchemas
//
// where <dir> holds each of schemaSources at its path, fetched from its
// url. The test checks each file's SHA-256, builds the tables and fails
// when schema_keys.go differs; with ERRATA_DEVLOOP_WRITE=1 it writes the
// file again.
var schemaSources = []struct{ path, url, sha256 string }{
	{"skaffold/v4beta1.json", skaffoldSchemaURL + "v4beta1.json", "4a6ecc6644f9c8c9ea65db96a8b02ab7e5e1ccdbb40ee56748b440127fd08354"},
	{"skaffold/v4beta2.json", skaffoldSchemaURL + "v4beta2.json", "ce6bbeed7a9026331cacfdccdaf2bc5a48dc9fe0e60c318b559f316fad42e56d"},
	{"skaffold/v4beta3.json", skaffoldSchemaURL + "v4beta3.json", "a58615a59f0b23db74975b0a6a3225b7f93b57ecbc34f791c57caca2666d5fbc"},
	{"skaffold/v4beta4.json", skaffoldSchemaURL + "v4beta4.json", "6398ebad72296d73432dc5244389ec11652ed9c95f9d3222c9112bd656518a91"},
	{"skaffold/v4beta5.json", skaffoldSchemaURL + "v4beta5.json", "f20a8c86a7c371e37cd7dbc3e08996ba839c551ebadb7641dae1aee277ece3ce"},
	{"skaffold/v4beta6.json", skaffoldSchemaURL + "v4beta6.json", "4676b48970991b567a7284f699d92d44e500dd93acb06ada9846633250bf84f8"},
	{"skaffold/v4beta7.json", skaffoldSchemaURL + "v4beta7.json", "c391a01232cdbf2db42b92664f62fce3bd0e37bf8d0c1de77abacb81b82951bc"},
	{"skaffold/v4beta8.json", skaffoldSchemaURL + "v4beta8.json", "c1bdcec10f7b9948ea9393f7395760c781a8813e708d8115483e678caa253a50"},
	{"skaffold/v4beta9.json", skaffoldSchemaURL + "v4beta9.json", "7fd4ff4fec8826bf16983adc89195cc8de349b095dcc1d5a3491b849dc71e0ef"},
	{"skaffold/v4beta10.json", skaffoldSchemaURL + "v4beta10.json", "09d059eb6fecb682c7a7e32d4b3caa0df8c0833eb5c245a03f48732ab72651e2"},
	{"skaffold/v4beta11.json", skaffoldSchemaURL + "v4beta11.json", "09d4deac336987d5d45bbd295aad09e09a32d9b66e5122b23cf360cbed030d4a"},
	{"skaffold/v4beta12.json", skaffoldSchemaURL + "v4beta12.json", "52db3c3eb4bfb8b4f9d0126e28dd13462860d3f8b66c4043eb22a02d7f43cf08"},
	{"skaffold/v4beta13.json", skaffoldSchemaURL + "v4beta13.json", "60aa19bdc634299263af120abee0ca47162315511dd10788f19f4741147857b9"},
	{"skaffold/v4beta14.json", skaffoldSchemaURL + "v4beta14.json", "7c29a621995d2c6143d3c423c8e3d3dfb25703a49fd1cf77644b54168414b39e"},
	{"devspace/devspace-schema.json", devspaceSourceURL + "devspace-schema.json", "f563de8c5305bbdfc8065abac628775a365df9ff1091ea1e641331e751c3139f"},
	{"devspace/schema.go", devspaceSourceURL + "pkg/devspace/config/versions/latest/schema.go", "a236c9adab83bb5594146db6b4263200c1a9da57b8b4ceec051e195309874424"},
}

// Where the schemas are published: Skaffold 2.26.0's for each apiVersion,
// and DevSpace 6.3.21's, beside the Go source DevSpace generates it from
// and parses a configuration into.
const (
	skaffoldSchemaURL = "https://raw.githubusercontent.com/GoogleContainerTools/skaffold/v2.26.0/docs-v2/content/en/schemas/"
	devspaceSourceURL = "https://raw.githubusercontent.com/devspace-sh/devspace/v6.3.21/"
)

// TestKeyTablesHoldToTheSchemas builds the key tables from the schemas
// in the directory ERRATA_DEVLOOP_SCHEMAS names and holds schema_keys.go
// to them.
func TestKeyTablesHoldToTheSchemas(t *testing.T) {
	dir := os.Getenv("ERRATA_DEVLOOP_SCHEMAS")
	if dir == "" {
		t.Skip("set ERRATA_DEVLOOP_SCHEMAS to a directory of the schemas to hold schema_keys.go to them")
	}
	files := map[string][]byte{}
	for _, s := range schemaSources {
		data, err := os.ReadFile(filepath.Join(dir, s.path))
		if err != nil {
			t.Fatalf("%v; fetch it from %s", err, s.url)
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != s.sha256 {
			t.Fatalf("%s is not the file of %s", s.path, s.url)
		}
		files[s.path] = data
	}
	skaffoldVersions := map[string]schemaTypes{}
	for n := 1; n <= 14; n++ {
		v := "v4beta" + strconv.Itoa(n)
		skaffoldVersions["skaffold/"+v] = skaffoldTypesOf(t, files["skaffold/"+v+".json"])
	}
	devspaceTypes := devspaceTypesOf(t, files["devspace/devspace-schema.json"], files["devspace/schema.go"])
	src := writeKeyTables(t, skaffoldVersions, devspaceTypes)
	if os.Getenv("ERRATA_DEVLOOP_WRITE") != "" {
		if err := os.WriteFile("schema_keys.go", src, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !reflect.DeepEqual(skaffoldSchemas, skaffoldVersions) || !reflect.DeepEqual(devspaceSchema, devspaceTypes) {
		t.Fatal("schema_keys.go is not the tables the schemas give; write it again with ERRATA_DEVLOOP_WRITE=1")
	}
	committed, err := os.ReadFile("schema_keys.go")
	if err != nil || !bytes.Equal(committed, src) {
		t.Fatalf("schema_keys.go is not as the generator writes it (%v); write it again with ERRATA_DEVLOOP_WRITE=1", err)
	}
}

// jsonSchema is the part of a JSON schema the tables are built from.
type jsonSchema struct {
	Ref                  string                 `json:"$ref"`
	Type                 any                    `json:"type"`
	Properties           map[string]*jsonSchema `json:"properties"`
	AdditionalProperties json.RawMessage        `json:"additionalProperties"`
	PatternProperties    map[string]*jsonSchema `json:"patternProperties"`
	Items                *jsonSchema            `json:"items"`
	AnyOf                []*jsonSchema          `json:"anyOf"`
	OneOf                []*jsonSchema          `json:"oneOf"`
	Definitions          map[string]*jsonSchema `json:"definitions"`
	Defs                 map[string]*jsonSchema `json:"$defs"`
}

// closed reports whether s is a type Skaffold parses strictly, a Go
// struct: its additionalProperties are false, or it is an object with no
// additionalProperties at all, which Skaffold's schema generator writes
// for a struct of no fields (ShaTagger, InputDigest) and for one it
// writes no oneOf for (ActionExecutionModeConfig). A Go map is the one
// object left open: the generator writes its values' schema as
// additionalProperties (Helm's setFiles, a buildArgs), and a map with
// its own unmarshaller, such as Helm's setValues, has no type at all.
func (s *jsonSchema) closed() bool {
	switch string(s.AdditionalProperties) {
	case "false":
		return true
	case "":
		return s.Type == "object"
	}
	return false
}

// valueOf is the type of a property whose schema is p: a definition, a
// list of one, or a map of one; a value of no definition, such as a
// string or one the schema leaves open, has no name. Its kind and item
// are the shapes the schema's type gives it (schemaShapes): a $ref a
// struct, an array a list and an object a map, with the shape of their
// items. Of a oneOf or an anyOf the one definition its alternatives name
// is taken, and two are an error; alternatives that name none are a value
// Skaffold leaves open, such as an IntOrString.
func valueOf(t *testing.T, p *jsonSchema) valueType {
	t.Helper()
	switch {
	case p == nil:
		return valueType{}
	case p.Ref != "":
		return valueType{name: p.Ref[strings.LastIndex(p.Ref, "/")+1:], kind: shapeStruct}
	case p.Items != nil:
		return container(shapeList, valueOf(t, p.Items))
	case p.PatternProperties[".*"] != nil:
		return mapOf(valueOf(t, p.PatternProperties[".*"]))
	case len(p.AdditionalProperties) > 0 && p.AdditionalProperties[0] == '{':
		var each jsonSchema
		if err := json.Unmarshal(p.AdditionalProperties, &each); err != nil {
			t.Fatal(err)
		}
		return mapOf(valueOf(t, &each))
	case len(p.AnyOf)+len(p.OneOf) > 0:
		return alternative(t, p)
	}
	return valueType{kind: schemaShapes[fmt.Sprint(p.Type)]}
}

// container is a list or a map, kind, of values of the type each. A list
// or a map of lists or maps, which no Skaffold schema writes, holds
// items of any shape.
func container(kind shape, each valueType) valueType {
	item := each.kind
	if each.item != shapeAny {
		item = shapeAny
	}
	return valueType{name: each.name, kind: kind, item: item}
}

// mapOf is a map of values of the type each.
func mapOf(each valueType) valueType {
	v := container(shapeMap, each)
	v.mapOf = v.name != ""
	return v
}

// alternative is valueOf for p, a oneOf or an anyOf.
func alternative(t *testing.T, p *jsonSchema) valueType {
	t.Helper()
	var out valueType
	for _, alt := range append(slices.Clone(p.AnyOf), p.OneOf...) {
		v := valueOf(t, alt)
		if v.name == "" {
			continue
		}
		if out.name != "" && out != v {
			t.Fatalf("a property may hold %v or %v", out, v)
		}
		out = v
	}
	return out
}

// schemaShapes are the shapes of the JSON schema types Skaffold's schema
// writes for a scalar Go type; any other, a property of no type among
// them, is of shapeAny.
var schemaShapes = map[string]shape{"string": shapeString, "boolean": shapeBool, "integer": shapeInt}

// skaffoldTypes are the JSON schema types Skaffold's schema writes. A
// property of another is an error, so a schema that writes one is looked
// at before it is read.
var skaffoldTypes = []string{"string", "boolean", "integer", "array", "object"}

// skaffoldGoShapes are the shapes of the properties whose Go type in
// Skaffold 2.26.0's config.go the schema does not write, read from that
// Go type: a FlatMap and a HelmOverrides decode a mapping of any values,
// RenderConfig's transform and validate a list of a Transformer and a
// Validator (skaffoldGoTypes), a verify test's Kubernetes Container a
// mapping, where a version's schema names no VerifyContainer, and the
// Kubernetes lists of a cluster build and a kaniko artifact (Toleration,
// Volume, EnvVar, VolumeMount) a list of mappings. A JSON patch's value,
// a YamlpatchNode, is left open, as the schema leaves it. The table holds
// for a property of no $ref; a property of no type it lacks is an error.
var skaffoldGoShapes = map[string]valueType{
	"HelmRelease.setValues": {kind: shapeMap}, "HelmRelease.setValueTemplates": {kind: shapeMap},
	"HelmRelease.overrides":    {kind: shapeMap},
	"RenderConfig.transform":   {name: "Transformer", kind: shapeList, item: shapeStruct},
	"RenderConfig.validate":    {name: "Validator", kind: shapeList, item: shapeStruct},
	"VerifyTestCase.container": {kind: shapeMap}, "JSONPatch.value": {},
	"ClusterDetails.tolerations": {kind: shapeList, item: shapeMap}, "ClusterDetails.volumes": {kind: shapeList, item: shapeMap},
	"KanikoArtifact.env": {kind: shapeList, item: shapeMap}, "KanikoArtifact.volumeMounts": {kind: shapeList, item: shapeMap},
}

// skaffoldGoTypes are the structs of Skaffold 2.26.0's config.go, the same
// in each schema version, that a property of skaffoldGoShapes names and the
// schema does not define: each a strict struct of a name and a list of
// strings.
var skaffoldGoTypes = map[string]keySet{
	"Transformer": {"name": {kind: shapeString}, "configMap": {kind: shapeList, item: shapeString}},
	"Validator":   {"name": {kind: shapeString}, "configMap": {kind: shapeList, item: shapeString}},
}

// skaffoldLax are the structs Skaffold 2.26.0 reads with an
// UnmarshalYAML of its own, in each schema version's config.go: it takes
// the volumes out of the node and hands the rest to yaml.Unmarshal, which
// is not strict, so Skaffold takes a key either struct lacks, and any
// key below it, and a node of any shape for the struct itself; a key it
// has still holds only what its Go type does. The schema cannot say so,
// and writes them closed, so a property of either type is lax and of
// shapeAny.
var skaffoldLax = []string{"ClusterDetails", "KanikoArtifact"}

// skaffoldTypesOf is the closed types of a Skaffold schema: each
// definition that is closed, in itself or in each of its anyOf
// alternatives, which Skaffold writes for a struct whose fields are one
// of a set, and skaffoldGoTypes. A key's type must be the same in each.
// A property of a type of skaffoldLax is lax, and one of
// skaffoldGoShapes has the shape that table gives it.
func skaffoldTypesOf(t *testing.T, data []byte) schemaTypes {
	t.Helper()
	var s jsonSchema
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	out := schemaTypes{}
	for name, d := range s.Definitions {
		if keys := closedKeys(t, name, d); keys != nil {
			out[name] = keys
		}
	}
	for name, keys := range skaffoldGoTypes {
		out[name] = maps.Clone(keys)
	}
	return pruneOpen(out)
}

// closedKeys is the keys of the definition d, of name, when it is closed,
// or nil.
func closedKeys(t *testing.T, name string, d *jsonSchema) keySet {
	t.Helper()
	alts := []*jsonSchema{d}
	if len(d.AnyOf) > 0 {
		alts = d.AnyOf
	}
	keys := keySet{}
	for _, alt := range alts {
		if !alt.closed() {
			return nil
		}
		for k, p := range alt.Properties {
			v := skaffoldValueOf(t, name+"."+k, p)
			if old, ok := keys[k]; ok && old != v {
				t.Fatalf("%s.%s is %v in one alternative and %v in another", name, k, old, v)
			}
			keys[k] = v
		}
	}
	return keys
}

// skaffoldValueOf is valueOf for the property at, Type.key, whose schema
// is p, with skaffoldLax and skaffoldGoShapes applied.
func skaffoldValueOf(t *testing.T, at string, p *jsonSchema) valueType {
	t.Helper()
	if p.Type != nil && !slices.Contains(skaffoldTypes, fmt.Sprint(p.Type)) {
		t.Fatalf("%s is of the type %v, which skaffoldTypes does not hold", at, p.Type)
	}
	v := valueOf(t, p)
	goShape, ok := skaffoldGoShapes[at]
	switch {
	case ok && p.Ref == "":
		v = goShape
	case p.Type == nil && p.Ref == "" && len(p.AnyOf)+len(p.OneOf) == 0:
		t.Fatalf("%s has no type in the schema and none in skaffoldGoShapes", at)
	}
	if slices.Contains(skaffoldLax, v.name) {
		v.lax = true
		if v.kind == shapeStruct {
			v.kind = shapeAny
		}
	}
	return v
}

// pruneOpen is types with a key's type left out, no name, where it names
// no type of types, since the keys of an open type are not checked; its
// shapes stay.
func pruneOpen(types schemaTypes) schemaTypes {
	for _, keys := range types {
		for k, v := range keys {
			if _, ok := types[v.name]; !ok {
				keys[k] = valueType{kind: v.kind, item: v.item}
			}
		}
	}
	return types
}

// devspaceTypesOf is the types of DevSpace's configuration: Config, the
// root of its schema, and each of the schema's $defs, each closed, as
// DevSpace parses a configuration strictly into its types whatever the
// schema's additionalProperties say. To each it adds the fields of its Go
// struct, in schema.go, that the schema leaves out (jsonschema:"-"),
// which DevSpace still reads, and builds from the Go structs the types
// only those fields name, such as ProfileConfig for profiles. Every
// struct the schema defines must hold the schema's keys and no more but
// those it leaves out; a type of another package is the schema's.
func devspaceTypesOf(t *testing.T, data, goSource []byte) schemaTypes {
	t.Helper()
	var s jsonSchema
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	structs := goStructs(t, goSource)
	out := schemaTypes{}
	defs := map[string]*jsonSchema{"Config": &s}
	for name, d := range s.Defs {
		defs[name] = d
	}
	for name, d := range defs {
		keys := keySet{}
		for k, p := range d.Properties {
			v := valueOf(t, p)
			keys[k] = valueType{name: v.name, mapOf: v.mapOf}
		}
		gs, ok := structs[name]
		if !ok {
			// A type of another package, such as Kubernetes' Toleration,
			// is held to the schema alone.
			out[name] = keys
			continue
		}
		all, hidden := gs.keys(structs)
		for k := range keys {
			if _, ok := all[k]; !ok || hidden[k] {
				t.Errorf("the schema's %s has %s, which its struct does not read", name, k)
			}
		}
		for k, v := range all {
			if _, ok := keys[k]; !ok && !hidden[k] {
				t.Errorf("the struct %s reads %s, which the schema leaves out without jsonschema:\"-\"", name, k)
			}
			if hidden[k] {
				keys[k] = v
			}
		}
		out[name] = keys
	}
	addGoTypes(out, structs)
	return pruneOpen(out)
}

// addGoTypes adds to types each struct of structs a key of types names
// that types lacks, built from its Go fields, until none is lacking.
func addGoTypes(types schemaTypes, structs map[string]goStruct) {
	for added := true; added; {
		added = false
		for _, keys := range slices.Collect(maps.Values(types)) {
			for _, v := range keys {
				gs, ok := structs[v.name]
				if _, have := types[v.name]; ok && !have {
					types[v.name], _ = gs.keys(structs)
					added = true
				}
			}
		}
	}
}

// goField is a field of a Go struct of schema.go: the key its yaml tag
// gives it, whether it is inline, whether jsonschema:"-" leaves it out of
// the schema, and its type.
type goField struct {
	key            string
	inline, hidden bool
	typ            ast.Expr
}

// goStruct is the fields of a Go struct.
type goStruct []goField

// keys is every key the struct reads, the fields of an inline struct
// among them, each with the type of its value, and those the schema
// leaves out.
func (s goStruct) keys(structs map[string]goStruct) (keySet, map[string]bool) {
	all, hidden := keySet{}, map[string]bool{}
	for _, f := range s {
		if f.inline {
			inner, innerHidden := structs[goTypeOf(f.typ).name].keys(structs)
			for k, v := range inner {
				all[k], hidden[k] = v, innerHidden[k] || f.hidden
			}
			continue
		}
		all[f.key], hidden[f.key] = goTypeOf(f.typ), f.hidden
	}
	return all, hidden
}

// goTypeOf is the valueType of a Go type: a struct of the file by name,
// through a pointer or a slice, or a map of one.
func goTypeOf(e ast.Expr) valueType {
	switch e := e.(type) {
	case *ast.StarExpr:
		return goTypeOf(e.X)
	case *ast.ArrayType:
		return goTypeOf(e.Elt)
	case *ast.MapType:
		return valueType{name: goTypeOf(e.Value).name, mapOf: true}
	case *ast.Ident:
		return valueType{name: e.Name}
	}
	return valueType{}
}

// goStructs is the structs of the Go source src, by name, each with its
// fields that have a yaml tag.
func goStructs(t *testing.T, src []byte) map[string]goStruct {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "schema.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]goStruct{}
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok {
			return true
		}
		st, ok := spec.Type.(*ast.StructType)
		if !ok {
			return true
		}
		var fields goStruct
		for _, field := range st.Fields.List {
			if field.Tag == nil {
				continue
			}
			tag, _ := strconv.Unquote(field.Tag.Value)
			y, ok := reflect.StructTag(tag).Lookup("yaml")
			name, opts, _ := strings.Cut(y, ",")
			if !ok || name == "-" {
				continue
			}
			fields = append(fields, goField{key: name, inline: strings.Contains(opts, "inline"),
				hidden: reflect.StructTag(tag).Get("jsonschema") == "-", typ: field.Type})
		}
		out[spec.Name.Name] = fields
		return true
	})
	return out
}

// writeKeyTables is the source of schema_keys.go for the tables: each
// distinct type once, as a variable the versions share.
func writeKeyTables(t *testing.T, skaffold map[string]schemaTypes, devspace schemaTypes) []byte {
	t.Helper()
	var b strings.Builder
	b.WriteString("// Code generated by TestKeyTablesHoldToTheSchemas from the schemas of schemaSources; DO NOT EDIT.\n\npackage devloop\n\n")
	shared := map[string]string{}
	var decls strings.Builder
	name := func(keys keySet) string {
		lit := keySetLiteral(keys)
		if v, ok := shared[lit]; ok {
			return v
		}
		v := "keys" + strconv.Itoa(len(shared))
		shared[lit] = v
		fmt.Fprintf(&decls, "var %s = %s\n\n", v, lit)
		return v
	}
	types := func(st schemaTypes) string {
		var tb strings.Builder
		tb.WriteString("{\n")
		for _, n := range slices.Sorted(maps.Keys(st)) {
			fmt.Fprintf(&tb, "%q: %s,\n", n, name(st[n]))
		}
		tb.WriteString("}")
		return tb.String()
	}
	var versions strings.Builder
	for n := 1; n <= 14; n++ {
		v := "skaffold/v4beta" + strconv.Itoa(n)
		fmt.Fprintf(&versions, "%q: %s,\n", v, types(skaffold[v]))
	}
	ds := types(devspace)
	b.WriteString("// skaffoldSchemas are the types of Skaffold 2.26.0's schema for each apiVersion the plugin reads.\n")
	b.WriteString("var skaffoldSchemas = map[string]schemaTypes{\n" + versions.String() + "}\n\n")
	b.WriteString("// devspaceSchema is the types of DevSpace 6.3.21's configuration, v2beta1.\n")
	b.WriteString("var devspaceSchema = schemaTypes" + ds + "\n\n")
	b.WriteString(decls.String())
	src, err := format.Source([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// keySetLiteral is keys written as Go, its keys sorted.
func keySetLiteral(keys keySet) string {
	var b strings.Builder
	b.WriteString("keySet{")
	for i, k := range slices.Sorted(maps.Keys(keys)) {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%q: {%s}", k, valueTypeFields(keys[k]))
	}
	b.WriteString("}")
	return b.String()
}

// shapeIdents are the Go names of the shapes, in their order.
var shapeIdents = []string{"shapeAny", "shapeString", "shapeBool", "shapeInt", "shapeStruct", "shapeMap", "shapeList"}

// valueTypeFields is v's fields written as Go, each left out at its zero
// value.
func valueTypeFields(v valueType) string {
	var fields []string
	add := func(on bool, field string) {
		if on {
			fields = append(fields, field)
		}
	}
	add(v.name != "", fmt.Sprintf("name: %q", v.name))
	add(v.mapOf, "mapOf: true")
	add(v.lax, "lax: true")
	add(v.kind != shapeAny, "kind: "+shapeIdents[v.kind])
	add(v.item != shapeAny, "item: "+shapeIdents[v.item])
	return strings.Join(fields, ", ")
}
