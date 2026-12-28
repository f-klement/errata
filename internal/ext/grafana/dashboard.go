package grafana

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// dash is a dashboard the entry reads: its file, its top, its uid, nil
// when it sets none, and its variables.
type dash struct {
	file string
	n    *node
	uid  *node
	vars variables
}

// where names d in a value's condition.
func (d dash) where() string {
	if d.uid == nil {
		return "dashboard with no uid"
	}
	return "dashboard " + q(d.uid.text)
}

// dashOf reads the dashboard f, refusing one Grafana does not load: one
// with no title, as the export of an API's reply and a Kubernetes object
// are to it, and one whose uid is no string.
func dashOf(f wire.File, maxBytes int64) (dash, error) {
	top, err := parseJSON(f.Path, f.Data, maxBytes)
	if err != nil {
		return dash{}, err
	}
	title := top.get("title")
	if title == nil || !title.str || title.text == "" {
		return dash{}, fmt.Errorf("%s:%d: the dashboard has no title, and Grafana loads none without one; Grafana reads a dashboard file as the dashboard's own JSON model, not wrapped in an object of the API or of Kubernetes", f.Path, top.line)
	}
	uid := top.get("uid")
	if uid != nil && (!uid.str || uid.odd) {
		return dash{}, fmt.Errorf("%s:%d: the uid is %s, where Grafana reads a string; it makes up a uid in place of another", f.Path, uid.line, inMessage(uid))
	}
	return dash{file: f.Path, n: top, uid: uid}, nil
}

// readDashboards adds the values s selects in the dashboards of files. A
// provisioning file of datasources or of dashboard providers among them
// gives no value; it tells which datasources there are in which
// organization, and which organization each dashboard loads into, for the
// dashboards' datasource variables.
func (s spec) readDashboards(c *collector, files []wire.File, maxBytes int64) error {
	var dashes []dash
	var docs []document
	for _, f := range files {
		if top := provisioningFile(f, maxBytes); top != nil {
			if err := checkVersion(f.Path, top); err != nil {
				return err
			}
			docs = append(docs, document{f.Path, top})
			continue
		}
		d, err := dashOf(f, maxBytes)
		if err != nil {
			return err
		}
		dashes = append(dashes, d)
	}
	known, err := sourcesOf(docs)
	if err != nil {
		return err
	}
	ps, err := providersOf(docs)
	if err != nil {
		return err
	}
	for _, d := range dashes {
		d.vars = variablesOf(d.n, known, ps, d.file)
		if err := s.readDash(c, d); err != nil {
			return err
		}
	}
	return nil
}

// provisioningKeys are the keys of a provisioning file that an entry
// reading dashboards reads among them.
var provisioningKeys = []string{"datasources", "deleteDatasources", "providers"}

// provisioningFile is the top of f when f, a file of an entry that reads
// dashboards, is a provisioning file of datasources or of dashboard
// providers: YAML that does not open with {, as every dashboard does,
// whose top holds one of provisioningKeys. It is nil for any other file,
// which the entry reads as a dashboard.
func provisioningFile(f wire.File, maxBytes int64) *node {
	if t := bytes.TrimLeft(f.Data, " \t\r\n"); len(t) > 0 && t[0] == '{' {
		return nil
	}
	top, err := parseYAML(f.Path, f.Data, maxBytes, false)
	if err != nil {
		return nil
	}
	for _, k := range provisioningKeys {
		if top.get(k) != nil {
			return top
		}
	}
	return nil
}

// readDash adds the values s selects in d.
func (s spec) readDash(c *collector, d dash) error {
	r := s.raw
	switch {
	case r.Names != nil:
		return s.listDash(c, d)
	case !s.selects(d):
		return nil
	case r.Panel != nil:
		return s.readPanels(c, d)
	case r.Variable != nil:
		return s.readVariables(c, d)
	}
	st := start{file: d.file, where: d.where(), fans: s.anyDashboard() || fans(s.key), lit: dashboard{vars: d.vars}}
	return c.walk(st, d.n, s.key, walking{})
}

// listDash adds what a names entry lists of d.
func (s spec) listDash(c *collector, d dash) error {
	if *s.raw.Names == "dashboard_uids" {
		return listUID(c, d)
	}
	return s.listRefs(c, d)
}

// anyDashboard reports whether s reads every dashboard rather than one.
func (s spec) anyDashboard() bool {
	return s.raw.Dashboard == nil || every(s.raw.Dashboard)
}

// selects reports whether s reads d: every dashboard, or d by its uid.
func (s spec) selects(d dash) bool {
	return s.anyDashboard() || d.uid != nil && d.uid.text == *s.raw.Dashboard
}

// listUID adds d's uid. Grafana makes up a uid for a dashboard that sets
// none, which no file holds and no other dashboard shares.
func listUID(c *collector, d dash) error {
	if d.uid == nil {
		c.hint(d.file + " sets no uid, so Grafana makes one up")
		return nil
	}
	key := "uid"
	return c.add(d.file, d.uid.line, d.uid.text, false, &key, nil)
}

// panel is a panel of a dashboard and its title as a value's condition
// names it.
type panel struct {
	n     *node
	where string
}

// panelsOf are the panels of d in the order Grafana lays them out: each of
// panels, followed by the panels a collapsed row holds, then the panels of
// each of rows, the layout before schema version 16, which Grafana moves
// into panels when it opens the dashboard.
func panelsOf(d dash) ([]panel, error) {
	top, err := mappings(d.file, d.n, "panels", "a panel")
	if err != nil {
		return nil, err
	}
	var out []panel
	for _, p := range top {
		out = append(out, panelAt(d, p))
		if t := p.get("type"); t == nil || t.text != "row" {
			continue
		}
		held, err := mappings(d.file, p, "panels", "a panel")
		if err != nil {
			return nil, err
		}
		out = appendPanels(out, d, held)
	}
	rows, err := mappings(d.file, d.n, "rows", "a row")
	for _, row := range rows {
		held, e := mappings(d.file, row, "panels", "a panel")
		if e != nil {
			return nil, e
		}
		out = appendPanels(out, d, held)
	}
	return out, err
}

// appendPanels is out with the panels ps of d.
func appendPanels(out []panel, d dash, ps []*node) []panel {
	for _, p := range ps {
		out = append(out, panelAt(d, p))
	}
	return out
}

// panelAt is the panel p of d.
func panelAt(d dash, p *node) panel {
	if t := p.get("title"); t != nil && t.kind == scalarNode {
		return panel{n: p, where: d.where() + ", panel " + q(t.text)}
	}
	return panel{n: p, where: d.where() + ", panel at line " + strconv.Itoa(p.line)}
}

// mappings are the items of the list the key name of n holds, refusing an
// item that is no mapping, which Grafana cannot read as what noun names.
func mappings(file string, n *node, name, noun string) ([]*node, error) {
	items, err := listOf(file, n, name)
	for _, it := range items {
		if it.kind != mappingNode {
			return nil, fmt.Errorf("%s:%d: %s is %s, where Grafana reads an object", file, it.line, noun, shapes[it.kind])
		}
	}
	return items, err
}

// titled reports whether the title of p is name, or name is "*".
func titled(p *node, name *string) bool {
	if every(name) {
		return true
	}
	t := p.get("title")
	return t != nil && t.str && t.text == *name
}

// readPanels adds the values the key selects below each panel s names. A
// library panel takes all but its id, its gridPos and its libraryPanel
// from the library, which is not in the file.
func (s spec) readPanels(c *collector, d dash) error {
	ps, err := panelsOf(d)
	if err != nil {
		return err
	}
	for _, p := range ps {
		if !titled(p.n, s.raw.Panel) {
			continue
		}
		lit := dashboard{vars: d.vars, lib: p.n.get("libraryPanel") != nil}
		if err := c.walk(start{file: d.file, where: p.where, fans: true, lit: lit}, p.n, s.key, walking{}); err != nil {
			return err
		}
	}
	return nil
}

// readVariables adds the values the key selects below each variable s
// names, an item of the dashboard's templating.list.
func (s spec) readVariables(c *collector, d dash) error {
	list, err := mappings(d.file, d.n.get("templating"), "list", "a variable")
	if err != nil {
		return err
	}
	for _, v := range list {
		name := v.get("name")
		if !every(s.raw.Variable) && (name == nil || !name.str || name.text != *s.raw.Variable) {
			continue
		}
		where := d.where() + ", variable at line " + strconv.Itoa(v.line)
		if name != nil {
			where = d.where() + ", variable " + q(name.text)
		}
		if err := c.walk(start{file: d.file, where: where, fans: true, lit: dashboard{vars: d.vars}}, v, s.key, walking{}); err != nil {
			return err
		}
	}
	return nil
}

// builtins are the datasources Grafana provides itself, which no file
// provisions, by uid and by name: the mixed, dashboard and Grafana
// datasources, server side expressions, and default, which Grafana reads
// as its default datasource.
var builtins = []string{"-- Mixed --", "-- Dashboard --", "-- Grafana --", "grafana", "__expr__", "default"}

// listRefs adds each datasource d's panels and their queries name, by uid
// or by name as s lists, but the ones Grafana provides itself. A panel
// that names none uses the default datasource, which is no reference.
func (s spec) listRefs(c *collector, d dash) error {
	ps, err := panelsOf(d)
	if err != nil {
		return err
	}
	byName := *s.raw.Names == "panel_datasource_names"
	for _, p := range ps {
		if lib := p.n.get("libraryPanel"); lib != nil {
			if err := libraryRef(c, d, p, lib); err != nil {
				return err
			}
			continue
		}
		refs, err := refsOf(d.file, p)
		if err != nil {
			return err
		}
		for _, r := range refs {
			if err := addRef(c, d, r, byName); err != nil {
				return err
			}
		}
	}
	return nil
}

// libraryRef adds the datasource of a library panel, which the library
// decides, not the file: a value marked not literal, whose text is the
// library panel's uid.
func libraryRef(c *collector, d dash, p panel, lib *node) error {
	text := ""
	if uid := lib.get("uid"); uid != nil && uid.kind == scalarNode {
		text = uid.text
	}
	key := "libraryPanel"
	where := p.where + ", a library panel, whose datasource the library sets"
	return c.add(d.file, lib.line, text, true, &key, &where)
}

// ref is a datasource a panel or a query names: the node of the datasource
// key, and where it is.
type ref struct {
	n     *node
	where string
}

// refsOf are the datasources the panel p and its queries name, in the
// file's order.
func refsOf(file string, p panel) ([]ref, error) {
	var out []ref
	if ds := p.n.get("datasource"); ds != nil {
		out = append(out, ref{ds, p.where})
	}
	targets, err := listOf(file, p.n, "targets")
	for i, t := range targets {
		if ds := t.get("datasource"); ds != nil {
			out = append(out, ref{ds, p.where + ", targets[" + strconv.Itoa(i) + "]"})
		}
	}
	return out, err
}

// addRef adds the datasource r names when it is the form s lists: a
// string, the form before Grafana 8.3, or the uid of an object. An empty
// one is the default datasource, as Grafana 12.3.1 reads "" as no
// datasource at all (testdata/oracle), so it is no reference.
func addRef(c *collector, d dash, r ref, byName bool) error {
	n, key := r.n, "datasource"
	switch {
	case n.kind == mappingNode:
		n, key = n.get("uid"), "uid"
		if n == nil || byName {
			return nil
		}
		if n.kind != scalarNode {
			return fmt.Errorf("%s:%d: %s, datasource.uid is %s, where Grafana reads a string", d.file, n.line, r.where, shapes[n.kind])
		}
	case n.kind != scalarNode:
		return fmt.Errorf("%s:%d: %s, datasource is %s, where Grafana reads a name or an object of a uid and a type", d.file, n.line, r.where, shapes[n.kind])
	case !byName:
		return nil
	}
	text, literal := dashboard{vars: d.vars}.read(n, place{}.with("datasource"))
	if literal && noRef(text) {
		return nil
	}
	return c.add(d.file, n.line, text, !literal, &key, &r.where)
}

// noRef reports whether a datasource of the text is no reference to a
// provisioned one: the default datasource, "", or one Grafana provides.
func noRef(text string) bool { return text == "" || slices.Contains(builtins, text) }
