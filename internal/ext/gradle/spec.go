package gradle

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the gradle kind: the path it reads, as written and
// as its steps, and the fields a dependency, a library or a plugin must
// have, each with its value, to be read (where).
type spec struct {
	path  string
	steps []pathstep.Step
	where []wire.KeyValue
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path  *string         `json:"path"`
	Where []wire.KeyValue `json:"where"`
}

// grammar is the path grammar of the kind: pathstep's, with names of
// letters, digits, _ and -, and any other name quoted.
var grammar = pathstep.Grammar{
	Noun:    "path",
	Empty:   "path is empty; write the path to read, such as dependencies.implementation or version",
	Example: "org.gradle.jvmargs",
	Name:    pathstep.Word,
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read: a path
// that does not parse, or that neither a script nor a catalog reads with
// its where (classify). wire's strict decode refuses a member the kind
// does not declare, one in another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is required: what to read, such as dependencies.implementation with where: {group: com.google.guava}")
	}
	steps, err := grammar.Parse(*r.Path)
	if err != nil {
		return spec{}, err
	}
	s := spec{path: *r.Path, steps: steps, where: r.Where}
	if err := s.checkWhere(); err != nil {
		return spec{}, err
	}
	if _, err := s.classify(false); err != nil {
		if _, catalogErr := s.classify(true); catalogErr != nil {
			return spec{}, err
		}
	}
	return s, nil
}

// checkWhere refuses a where key written twice.
func (s spec) checkWhere() error {
	for i, kv := range s.where {
		if slices.ContainsFunc(s.where[:i], func(o wire.KeyValue) bool { return o.Key == kv.Key }) {
			return fmt.Errorf("where names %s twice", strconv.Quote(kv.Key))
		}
	}
	return nil
}

// written is the spec as a build reply carries it, where only when it
// names a field.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Path  string          `json:"path"`
		Where []wire.KeyValue `json:"where,omitempty"`
	}{s.path, s.where})
	return out
}

// condition is what a value's condition says of where it came from: each
// where key and the value it must have, such as group = "com.google.guava".
func (s spec) condition() *string {
	if len(s.where) == 0 {
		return nil
	}
	parts := make([]string, len(s.where))
	for i, kv := range s.where {
		parts[i] = kv.Key + " = " + strconv.Quote(kv.Value)
	}
	c := strings.Join(parts, ", ")
	return &c
}

// nothing is why the spec found no value in file.
func (s spec) nothing(file string) string {
	what := s.path
	if c := s.condition(); c != nil {
		what += " where " + *c
	}
	return "nothing in " + file + " is " + what
}

// selKind is what a path selects.
type selKind uint8

const (
	selAssign         selKind = iota // a script's assignment or command call at a path
	selDependencies                  // a script's dependencies of a configuration
	selPlugins                       // a script's plugin requests
	selProperty                      // a property of gradle.properties
	selVersions                      // a catalog's [versions]
	selLibraries                     // a catalog's [libraries]
	selCatalogPlugins                // a catalog's [plugins]
)

// selector is a path read for one kind of file: what it selects; the
// names before what it selects, the blocks of a dependency or a plugin
// request, or the whole path of an assignment; the configuration, alias or
// property it names, nil for [*]; and the field it reads.
type selector struct {
	kind  selKind
	path  []pathstep.Step
	name  *string
	field string
}

// fieldsOf are the fields each kind reads, the first its default, and so
// the where keys it takes.
var fieldsOf = map[selKind][]string{
	selDependencies:   {"version", "group", "name"},
	selLibraries:      {"version", "group", "name"},
	selPlugins:        {"version", "id"},
	selCatalogPlugins: {"version", "id"},
}

// classify is the selector the spec's path makes in a catalog, or in a
// script when catalog is false, or why the path is none there: a path
// with an index, a where that names a key the selector has no field of,
// or in a catalog any path but versions, libraries and plugins.
func (s spec) classify(catalog bool) (selector, error) {
	if i := slices.IndexFunc(s.steps, func(st pathstep.Step) bool { return st.Kind == pathstep.Index }); i >= 0 {
		return selector{}, fmt.Errorf("path %s holds an index, and nothing Gradle declares is a list", strconv.Quote(s.path))
	}
	if !catalog {
		sel := scriptSelector(s.steps)
		return sel, s.whereFits(sel)
	}
	sel, err := catalogSelector(s.steps)
	if err != nil {
		return selector{}, err
	}
	return sel, s.whereFits(sel)
}

// whereFits refuses a where key sel has no field of.
func (s spec) whereFits(sel selector) error {
	for _, kv := range s.where {
		fields := fieldsOf[sel.kind]
		if len(fields) == 0 {
			return fmt.Errorf("where names %s, and path %s reads no dependency, library or plugin, which alone take where", strconv.Quote(kv.Key), strconv.Quote(s.path))
		}
		if kv.Key == "version" || !slices.Contains(fields, kv.Key) {
			return fmt.Errorf("where names %s; path %s takes where on %s", strconv.Quote(kv.Key), strconv.Quote(s.path), strings.Join(fields[1:], " and "))
		}
	}
	return nil
}

// name is whether st is the name n.
func name(st pathstep.Step, n string) bool { return st.Kind == pathstep.Name && st.Name == n }

// nameOf is the name st selects, nil for [*].
func nameOf(st pathstep.Step) *string {
	if st.Kind == pathstep.All {
		return nil
	}
	n := st.Name
	return &n
}

// trailing is steps without a last name that is one of fields, and that
// field, when more than least steps come before it.
func trailing(steps []pathstep.Step, fields []string, least int) ([]pathstep.Step, string) {
	n := len(steps)
	if n > least && steps[n-1].Kind == pathstep.Name && slices.Contains(fields, steps[n-1].Name) {
		return steps[:n-1], steps[n-1].Name
	}
	return steps, ""
}

// scriptSelector is what steps select in a script: properties.<name>;
// dependencies.<conf> or dependencies[*], also in constraints, with a
// field after it; a path that ends in plugins, with a field after it; or
// any other path, an assignment's, on which extra is ext.
func scriptSelector(steps []pathstep.Step) selector {
	if name(steps[0], "properties") && len(steps) == 2 && steps[1].Kind == pathstep.Name {
		return selector{kind: selProperty, name: nameOf(steps[1])}
	}
	if rest, field := trailing(steps, fieldsOf[selDependencies], 2); dependencyBlock(rest) {
		return selector{kind: selDependencies, path: rest[:len(rest)-1], name: nameOf(rest[len(rest)-1]), field: orDefault(field, selDependencies)}
	}
	if rest, field := trailing(steps, fieldsOf[selPlugins], 1); name(rest[len(rest)-1], "plugins") {
		return selector{kind: selPlugins, path: rest, field: orDefault(field, selPlugins)}
	}
	path := slices.Clone(steps)
	if name(path[0], "extra") {
		path[0].Name = "ext"
	}
	return selector{kind: selAssign, path: path}
}

// dependencyBlock reports whether steps end in a configuration, a name or
// [*], in dependencies { } or in its constraints { }.
func dependencyBlock(steps []pathstep.Step) bool {
	n := len(steps)
	if n < 2 {
		return false
	}
	return name(steps[n-2], "dependencies") || n >= 3 && name(steps[n-2], "constraints") && name(steps[n-3], "dependencies")
}

// orDefault is field, or kind's default when it is empty.
func orDefault(field string, kind selKind) string {
	if field == "" && len(fieldsOf[kind]) > 0 {
		return fieldsOf[kind][0]
	}
	return field
}

// catalogTables are the catalog's tables a path reads, by their name.
var catalogTables = map[string]selKind{"versions": selVersions, "libraries": selLibraries, "plugins": selCatalogPlugins}

// catalogSelector is what steps select in a catalog: versions.<alias>, or
// libraries and plugins, every alias or one, with a field after them.
func catalogSelector(steps []pathstep.Step) (selector, error) {
	kind, ok := catalogTables[steps[0].Name]
	if !ok || steps[0].Kind != pathstep.Name {
		return selector{}, errors.New("in a version catalog the path is versions.<alias>, libraries or plugins, each with [*] or an alias after it")
	}
	rest, field := steps[1:], ""
	if kind != selVersions {
		rest, field = trailing(rest, fieldsOf[kind], 1)
	}
	switch {
	case len(rest) == 0 && kind != selVersions:
		return selector{kind: kind, field: orDefault(field, kind)}, nil
	case len(rest) == 1:
		return selector{kind: kind, name: nameOf(rest[0]), field: orDefault(field, kind)}, nil
	}
	return selector{}, errors.New("in a version catalog the path is versions.<alias>, libraries or plugins, each with [*] or an alias after it")
}
