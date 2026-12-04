package maven

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the maven kind: the path it selects, and the files
// it reads only for what they give the others.
type spec struct {
	sel     selector
	context []string // the entry's files read as context alone, cleaned
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path    *string   `json:"path,omitempty"`
	Context *[]string `json:"context,omitempty"`
}

// part is what a path selects in a POM.
type part int

const (
	partField    part = iota // a field of the project or its parent element
	partProperty             // a property, by name
	partDep                  // a field of each dependency, or each managed one
	partPlugin               // a field of each plugin, or each managed one
	partModule               // each module
)

// selector is a path parsed.
type selector struct {
	part    part
	managed bool   // under dependencyManagement or pluginManagement
	name    string // the field, such as version or parent.version, or the property's name
	preds   []pred // the entries a collection's path keeps
}

// pred is one [field=value] of a collection's path.
type pred struct{ field, value string }

// projectFields are the paths of a project's own fields.
var projectFields = []string{"groupId", "artifactId", "version", "packaging", "name", "description", "modelVersion", "parent.groupId", "parent.artifactId", "parent.version", "parent.relativePath"}

// depFields and depKeys are what a dependency's path ends in and what its
// brackets compare; pluginFields and pluginKeys are a plugin's.
var (
	depFields    = []string{"groupId", "artifactId", "version", "type", "classifier", "scope", "optional"}
	depKeys      = []string{"groupId", "artifactId", "type", "classifier", "scope"}
	pluginFields = []string{"groupId", "artifactId", "version"}
	pluginKeys   = []string{"groupId", "artifactId"}
)

// pathForms is the message's list of the paths a spec may give.
const pathForms = "a project field (groupId, artifactId, version, packaging, name, description, modelVersion, parent.groupId, parent.artifactId, parent.version, parent.relativePath), properties.<name>, modules.module, " +
	"[dependencyManagement.]dependencies.dependency[<field>=<value>].<field>, or build.[pluginManagement.]plugins.plugin[<field>=<value>].<field>"

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or whose path selects nothing
// Maven's model has. wire's strict decode refuses a member the kind does
// not declare, one in another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is missing; name what to read, such as dependencies.dependency[artifactId=guava].version")
	}
	sel, err := parsePath(*r.Path)
	if err != nil {
		return spec{}, err
	}
	s := spec{sel: sel}
	if r.Context != nil {
		for _, f := range *r.Context {
			if f == "" || strings.IndexFunc(f, unicode.IsControl) >= 0 {
				return spec{}, fmt.Errorf("context holds %s; name a file of the entry's files", strconv.Quote(f))
			}
			s.context = append(s.context, path.Clean(f))
		}
	}
	return s, nil
}

// parsePath reads a path: a project field, a property, the modules, or a
// field of the dependencies or plugins with brackets that keep some.
func parsePath(text string) (selector, error) {
	switch {
	case slices.Contains(projectFields, text):
		return selector{part: partField, name: text}, nil
	case strings.HasPrefix(text, "properties.") && len(text) > len("properties."):
		return propertyPath(text[len("properties."):])
	case text == "modules.module":
		return selector{part: partModule}, nil
	}
	if rest, ok := cutCollection(text, "dependencyManagement.dependencies.dependency", "dependencies.dependency"); ok {
		return collectionPath(text, rest, partDep, strings.HasPrefix(text, "dependencyManagement."), depFields, depKeys)
	}
	if rest, ok := cutCollection(text, "build.pluginManagement.plugins.plugin", "build.plugins.plugin"); ok {
		return collectionPath(text, rest, partPlugin, strings.HasPrefix(text, "build.pluginManagement."), pluginFields, pluginKeys)
	}
	return selector{}, fmt.Errorf("path is %s; name %s", strconv.Quote(text), pathForms)
}

// propertyPath is the path of the property name, which may hold dots.
func propertyPath(name string) (selector, error) {
	if strings.ContainsAny(name, "${}") || strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return selector{}, fmt.Errorf("path names the property %s, which no POM can define; a property's name holds no blank, $, { or }", strconv.Quote(name))
	}
	return selector{part: partProperty, name: name}, nil
}

// cutCollection is text after the first of heads it starts with.
func cutCollection(text string, heads ...string) (string, bool) {
	for _, h := range heads {
		if rest, ok := strings.CutPrefix(text, h); ok {
			return rest, true
		}
	}
	return "", false
}

// collectionPath reads what follows a collection's head: brackets, each
// [field=value], then a dot and the field each entry gives.
func collectionPath(text, rest string, p part, managed bool, fields, keys []string) (selector, error) {
	sel := selector{part: p, managed: managed}
	for strings.HasPrefix(rest, "[") {
		end := strings.IndexByte(rest, ']')
		field, value, ok := strings.Cut(rest[1:max(end, 1)], "=")
		if end < 0 || !ok || !slices.Contains(keys, field) || value == "" || strings.ContainsAny(value, "${}[") {
			return selector{}, fmt.Errorf("path %s holds a bracket that is not [<field>=<value>] with a field of %s and a value with no $, {, } or [", strconv.Quote(text), strings.Join(keys, ", "))
		}
		sel.preds = append(sel.preds, pred{field, value})
		rest = rest[end+1:]
	}
	name, ok := strings.CutPrefix(rest, ".")
	if !ok || !slices.Contains(fields, name) {
		return selector{}, fmt.Errorf("path %s ends in %s; end it in .%s", strconv.Quote(text), strconv.Quote(rest), strings.Join(fields, ", ."))
	}
	sel.name = name
	return sel, nil
}

// text is the path s selects, written the one way it parses.
func (s selector) text() string {
	switch s.part {
	case partField:
		return s.name
	case partProperty:
		return "properties." + s.name
	case partModule:
		return "modules.module"
	case partDep, partPlugin:
	}
	head := map[[2]bool]string{
		{false, false}: "dependencies.dependency", {false, true}: "dependencyManagement.dependencies.dependency",
		{true, false}: "build.plugins.plugin", {true, true}: "build.pluginManagement.plugins.plugin",
	}[[2]bool{s.part == partPlugin, s.managed}]
	var b strings.Builder
	b.WriteString(head)
	for _, p := range s.preds {
		b.WriteString("[" + p.field + "=" + p.value + "]")
	}
	return b.String() + "." + s.name
}

// written is s as the build reply writes it: the path written the one way
// it parses, and the context sorted.
func (s spec) written() json.RawMessage {
	p := s.sel.text()
	r := rawSpec{Path: &p}
	if s.context != nil {
		c := slices.Sorted(slices.Values(s.context))
		r.Context = &c
	}
	out, _ := json.Marshal(r)
	return out
}

// nothing is the reason an extract that selects nothing gives.
func (s spec) nothing(files []wire.File) string {
	return "nothing in " + filesText(files) + " matches " + s.sel.text()
}
