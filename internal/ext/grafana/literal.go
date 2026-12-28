package grafana

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// place is where a node sits in its file, as far as how Grafana reads it
// depends on that: the names of the first keys on the way from where the
// read starts, a list's items passed over, and whether a key named
// datasource is on the way.
type place struct {
	names      [4]string
	n          int
	datasource bool
}

// with is p one key further, the key name.
func (p place) with(name string) place {
	if p.n < len(p.names) {
		p.names[p.n] = name
	}
	p.n++
	p.datasource = p.datasource || name == "datasource"
	return p
}

// at is the ith name on the way, or "" past the names p keeps.
func (p place) at(i int) string {
	if i < min(p.n, len(p.names)) {
		return p.names[i]
	}
	return ""
}

// is reports whether p is the key path names exactly.
func (p place) is(names ...string) bool {
	if p.n != len(names) {
		return false
	}
	for i, name := range names {
		if p.at(i) != name {
			return false
		}
	}
	return true
}

// reading is how Grafana reads the scalars of a file: the text it keeps of
// a scalar at a place, and whether the file alone decides it.
type reading interface {
	read(n *node, at place) (string, bool)
}

// mode is what Grafana does to a string of a provisioning file before it
// keeps it.
type mode int

const (
	// unknownMode: the plugin has not seen what Grafana does to a $ here,
	// so a string that holds one is not literal.
	unknownMode mode = iota
	// expandMode: Grafana expands the environment in it (expand).
	expandMode
	// verbatimMode: Grafana keeps it as written.
	verbatimMode
	// secretMode: a secret, never literal.
	secretMode
)

// secretKeys are the keys of a datasource that hold a secret.
var secretKeys = []string{"secureJsonData", "password", "basicAuthPassword"}

// provisionMode is what Grafana 12.3 does to a string at a place of a
// provisioning file read from its top, and whether a {{ there is a Go
// template Grafana fills per alert, as an instance of grafana/grafana
// showed (testdata/oracle): every string of a datasource, but its secrets,
// of a dashboard provider and of a contact point is expanded; of a
// notification policy, its receiver and group_by and those of its routes;
// of a rule group, its name and folder, and of each rule its title, labels
// and the datasourceUid of each query, while the annotations and the queries'
// models are kept as written. A place it has not seen is unknownMode.
func provisionMode(at place) (mode, bool) {
	switch at.at(0) {
	case "datasources":
		if slices.Contains(secretKeys, at.at(1)) {
			return secretMode, false
		}
		return expandMode, false
	case "providers":
		return expandMode, false
	case "contactPoints":
		return expandMode, at.at(1) == "receivers" && at.at(2) == "settings"
	case "policies":
		return policyMode(at)
	case "groups":
		return groupMode(at)
	}
	return unknownMode, false
}

// policyExpanded are the places of a notification policy Grafana expands.
var policyExpanded = [][]string{
	{"policies", "receiver"},
	{"policies", "group_by"},
	{"policies", "routes", "receiver"},
	{"policies", "routes", "group_by"},
}

// policyMode is provisionMode in a notification policy.
func policyMode(at place) (mode, bool) {
	for _, p := range policyExpanded {
		if at.is(p...) {
			return expandMode, false
		}
	}
	return unknownMode, false
}

// groupMode is provisionMode in a rule group.
func groupMode(at place) (mode, bool) {
	switch {
	case at.is("groups", "name"), at.is("groups", "folder"):
		return expandMode, false
	case at.at(1) != "rules":
	case at.is("groups", "rules", "title"):
		return expandMode, false
	case at.is("groups", "rules", "labels", at.at(3)):
		return expandMode, true
	case at.is("groups", "rules", "annotations", at.at(3)):
		return verbatimMode, true
	case at.is("groups", "rules", "data", "datasourceUid"):
		return expandMode, false
	case at.at(2) == "data" && at.at(3) == "model":
		return verbatimMode, false
	}
	return unknownMode, false
}

// provisioning is how Grafana reads a provisioning file, from a Helm values
// file when helm is set: the chart runs Helm's tpl over the blocks, so a
// {{ there is a template only the chart's render fills.
type provisioning struct{ helm bool }

func (r provisioning) read(n *node, at place) (string, bool) {
	m, tpl := provisionMode(at)
	text, ok := n.text, !n.odd
	switch {
	case m == secretMode:
		ok = false
	case !n.str:
	case m == expandMode:
		var e bool
		text, e = expanded(n.text)
		ok = ok && e
	case m == unknownMode:
		ok = ok && !strings.Contains(n.text, "$")
	}
	return text, ok && !r.unsure(n, at, tpl, text)
}

// unsure reports whether the text Grafana keeps at at is still open: a {{
// a template fills, under tpl or in a Helm values file, or a folder title
// Grafana trims.
func (r provisioning) unsure(n *node, at place, tpl bool, text string) bool {
	if (tpl || r.helm) && strings.Contains(n.text, "{{") {
		return true
	}
	return folder(at) && strings.TrimSpace(text) != text
}

// folder reports whether at is the folder of a dashboard provider or of a
// rule group, whose title Grafana trims of white space at both ends
// (testdata/oracle). The plugin marks such a title not literal rather than
// trim it as Grafana 12.3 does.
func folder(at place) bool {
	return at.is("providers", "folder") || at.is("groups", "folder")
}

// expanded is the text Grafana keeps of s, a string it expands, and
// whether s alone decides it: expand, unless the expansion changed s into
// text YAML reads as other than a string, which is s and not literal.
func expanded(s string) (string, bool) {
	text, ok := expand(s)
	if text != s && retyped(text) {
		return s, false
	}
	return text, ok
}

// retyped reports whether YAML reads s, a string Grafana's expansion
// changed, as other than a string. Grafana reads the expanded text of a
// contact point's setting again, so "1$UNSET" is "1" and then the number
// 1, which it refuses in a string setting (testdata/oracle); the plugin marks
// such a string not literal wherever Grafana expands.
func retyped(s string) bool {
	var y yaml.Node
	if yaml.Unmarshal([]byte(s), &y) != nil || len(y.Content) != 1 {
		return true
	}
	c := y.Content[0]
	return c.Kind != yaml.ScalarNode || c.ShortTag() != "!!str"
}

// ownKeys are the keys of a library panel's place in a dashboard that the
// dashboard decides; every other key comes from the library panel, which
// is not in the file.
var ownKeys = []string{"id", "gridPos", "libraryPanel"}

// dashboard is how Grafana reads the scalars of a dashboard, or of one of
// its panels, a library panel when lib is set: a string that refers to a
// dashboard variable is not literal, but a datasource that is one
// reference to a variable that resolves in the file is that variable's
// value.
type dashboard struct {
	vars variables
	lib  bool
}

func (r dashboard) read(n *node, at place) (string, bool) {
	ok := !n.odd && (!r.lib || slices.Contains(ownKeys, at.at(0)))
	switch {
	case !n.str:
		return n.text, ok
	case at.datasource:
		text, lit := r.vars.resolve(n.text)
		return text, ok && lit
	}
	return n.text, ok && !refers(n.text)
}

// resolved is a variable's value, and whether the file decides it.
type resolved struct {
	text string
	ok   bool
}

// variables are a dashboard's variables by name.
type variables map[string]resolved

// resolve is the datasource s names: s when it refers to no variable, the
// value of the variable when s is one reference to a variable the file
// decides, and not literal otherwise.
func (v variables) resolve(s string) (string, bool) {
	name := wholeRef(s)
	if name == "" {
		return s, !refers(s)
	}
	r, ok := v[name]
	if !ok || !r.ok {
		return s, false
	}
	return r.text, true
}

// variablesOf are the variables of the dashboard d, of the file, its
// templating.list, with the value of each the files decide: a constant's
// query, and a datasource variable's current value when it is the one
// option the variable lists and a datasource of known of the variable's
// type in the organization the providers ps load the file into. A
// variable two items name is decided by neither.
func variablesOf(d *node, known sources, ps []provider, file string) variables {
	org, ok := orgFor(ps, file)
	if !ok {
		known = nil
	}
	out := variables{}
	list := d.get("templating").get("list")
	if list == nil || list.kind != sequenceNode {
		return out
	}
	for _, item := range list.vals {
		name := item.get("name")
		if name == nil || !name.str {
			continue
		}
		r := valueOf(item, known, org)
		if _, twice := out[name.text]; twice {
			r = resolved{}
		}
		out[name.text] = r
	}
	return out
}

// valueOf is the value the files decide of the variable item, with the
// datasources known, in a dashboard of the organization org.
func valueOf(item *node, known sources, org string) resolved {
	var v *node
	switch kind := item.get("type"); {
	case kind == nil || !kind.str:
	case kind.text == "constant":
		v = item.get("query")
	case kind.text == "datasource":
		v = currentOption(item, known, org)
	}
	if v == nil || !v.str || v.odd || refers(v.text) {
		return resolved{}
	}
	return resolved{text: v.text, ok: true}
}

// currentOption is the current value of a datasource variable when it is
// the value of the one option the variable lists and the uid of a
// datasource of known in the organization org whose type is the
// variable's query, and nil otherwise. Grafana 12.3.1 keeps a datasource variable's current value
// and drops its stored options when it loads the dashboard; the page lists
// the options again from the datasources of the variable's type, those
// whose name its regex matches, and keeps the current value when it is
// among them (testdata/oracle), and picks another when it is not, which
// no file shows. A stored option alone may be stale, and a current value
// may name a datasource that is gone, of another type or of another
// organization, so the files decide the value only when all three agree,
// and the variable sets no regex. The page lists only the datasources of
// the dashboard's organization.
func currentOption(item *node, known sources, org string) *node {
	v, cur := oneOption(item), item.get("current").get("value")
	if v == nil || !isText(cur) || cur.text != v.text || !known.typed(org, cur.text, item.get("query")) || !unfiltered(item) {
		return nil
	}
	return v
}

// oneOption is the value of the one option the variable item lists, and
// nil when it lists none or more than one.
func oneOption(item *node) *node {
	opts := item.get("options")
	if opts == nil || opts.kind != sequenceNode || len(opts.vals) != 1 {
		return nil
	}
	return opts.vals[0].get("value")
}

// isText reports whether n is a string the file decides as written.
func isText(n *node) bool { return n != nil && n.str && !n.odd }

// unfiltered reports whether the datasource variable item sets no regex,
// which the page filters the datasources' names by.
func unfiltered(item *node) bool {
	re := item.get("regex")
	return re == nil || re.str && re.text == ""
}
