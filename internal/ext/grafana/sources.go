package grafana

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// itemsIn are the items of the section of the selector field in docs, as
// itemsOf has them; of the datasources, refusing too what checkSources
// refuses.
func itemsIn(docs []document, field string, lit reading) ([]item, error) {
	its, err := itemsOf(docs, sections[field], lit)
	if err != nil || field != "datasource" {
		return its, err
	}
	return its, checkSources(docs, its, lit)
}

// checkSources refuses datasources Grafana 12.3.1 refuses to start with,
// as instances of it showed: two of one uid in one organization, and one
// that a file provisions and a later file deletes by deleteDatasources.
// It refuses a delete in an earlier file too, which Grafana runs before
// the insert, since the entry's order of the files need not be Grafana's,
// which is by name. A delete and a datasource of one name in one file are
// fine: Grafana runs a file's deletes before its inserts.
func checkSources(docs []document, its []item, lit reading) error {
	if err := checkUIDs(its); err != nil {
		return err
	}
	for i, d := range docs {
		dels, err := mappings(d.file, d.n, "deleteDatasources", "a datasource to delete")
		if err != nil {
			return err
		}
		for _, del := range dels {
			if it, ok := deleted(its, i, del, lit); ok {
				return fmt.Errorf("%s:%d: deleteDatasources deletes %s, which %s:%d provisions, and Grafana refuses to start", d.file, del.line, q(it.name), it.file, it.n.line)
			}
		}
	}
	return nil
}

// checkUIDs refuses two datasources of its of one uid in one organization.
// A uid or an orgId the file does not decide is left out: the uid is one
// Grafana makes up or the environment decides, and Grafana refuses an
// orgId of no number.
func checkUIDs(its []item) error {
	seen := map[string]item{}
	for _, it := range its {
		uid, ok := decided(it.n.get("uid"), "datasources", "uid")
		org, orgOK := orgOf(it.n.get("orgId"))
		if !ok || !orgOK {
			continue
		}
		key := org + "\x00" + uid
		if o, twice := seen[key]; twice {
			return fmt.Errorf("%s:%d: a second datasource has the uid %s, as %s:%d, in orgId %s, and Grafana refuses to start", it.file, it.n.line, q(uid), o.file, o.n.line, org)
		}
		seen[key] = it
	}
	return nil
}

// deleted is the datasource of its, of a document other than doc, that
// del, an item of deleteDatasources of doc, deletes, and whether there is
// one. A name the files do not decide may be any.
func deleted(its []item, doc int, del *node, lit reading) (item, bool) {
	n := del.get("name")
	if n == nil || n.null {
		return item{}, false
	}
	name, ok := lit.read(n, place{}.with("deleteDatasources").with("name"))
	ok = ok && n.kind == scalarNode
	for _, it := range its {
		if it.doc != doc && (!ok || !it.literal || it.name == name) {
			return it, true
		}
	}
	return item{}, false
}

// orgOf is the organization an orgId n sets, 1 when n is nil or 0, as
// Grafana reads it, and whether the file decides it: a decimal integer
// written as one.
func orgOf(n *node) (string, bool) {
	switch {
	case n == nil || n.null:
		return "1", true
	case n.kind != scalarNode || n.str || n.odd || strings.Trim(n.text, "0123456789") != "" || n.text == "":
		return "", false
	case n.text == "0":
		return "1", true
	}
	return n.text, true
}

// sources are the datasources the provisioning files of an entry that
// reads dashboards provision, by organization, each uid with its type:
// the datasources a datasource variable's current value may name. A
// datasource whose uid, type or orgId the file does not decide is left
// out.
type sources map[string]map[string]string

// sourcesOf are the datasources docs provision, refusing what itemsIn
// refuses.
func sourcesOf(docs []document) (sources, error) {
	sec := sections["datasource"]
	its, err := itemsIn(docs, "datasource", provisioning{})
	out := sources{}
	for _, it := range its {
		uid, uidOK := decided(it.n.get("uid"), sec.key, "uid")
		typ, typOK := decided(it.n.get("type"), sec.key, "type")
		org, orgOK := orgOf(it.n.get("orgId"))
		if uidOK && typOK && orgOK {
			if out[org] == nil {
				out[org] = map[string]string{}
			}
			out[org][uid] = typ
		}
	}
	return out, err
}

// decided is the text Grafana keeps of n, the string key of an item of the
// section key, and whether the file decides it and it is not empty.
func decided(n *node, key, name string) (string, bool) {
	if n == nil || !n.str {
		return "", false
	}
	text, ok := provisioning{}.read(n, place{}.with(key).with(name))
	return text, ok && text != ""
}

// listed are the types of datasource the page lists in a datasource
// variable's options: the ids of the core datasource plugins of Grafana
// 12.3.1 whose plugin.json sets "metrics": true, but grafana, mixed and
// dashboard, which no file provisions. An id is not the plugin's
// directory: stackdriver is in cloud-monitoring, and
// grafana-azure-monitor-datasource in azuremonitor. The page asks for the datasources of the
// variable's type with metrics, so it lists no alertmanager datasource,
// whose plugin sets "metrics": false, and no datasource of a plugin that is
// not installed, which Grafana leaves out of the page's settings.
var listed = []string{
	"prometheus", "loki", "tempo", "mysql", "grafana-postgresql-datasource", "mssql", "elasticsearch",
	"influxdb", "graphite", "opentsdb", "jaeger", "zipkin", "cloudwatch", "stackdriver",
	"grafana-azure-monitor-datasource", "grafana-pyroscope-datasource", "parca", "grafana-testdata-datasource",
}

// typed reports whether k has a datasource of the uid in the organization
// org whose type is the text of q, a variable's query, and a type the page
// lists.
func (k sources) typed(org, uid string, q *node) bool {
	typ, ok := k[org][uid]
	return ok && isText(q) && q.text == typ && slices.Contains(listed, typ)
}

// provider is a dashboard provider of the entry's files: its organization
// and the last element of the directory it loads dashboards from, with
// whether the file decides each, and whether it is a file provider, the
// one type Grafana 12.3.1 has.
type provider struct {
	org    string
	orgOK  bool
	base   string
	pathOK bool
	file   bool
}

// providersOf are the dashboard providers docs hold, refusing what itemsOf
// refuses.
func providersOf(docs []document) ([]provider, error) {
	its, err := itemsOf(docs, sections["provider"], provisioning{})
	var out []provider
	for _, it := range its {
		p := provider{}
		p.org, p.orgOK = orgOf(it.n.get("orgId"))
		typ := it.n.get("type")
		p.file = typ == nil || isText(typ) && typ.text == "file"
		p.base, p.pathOK = pathOf(it.n.get("options"))
		out = append(out, p)
	}
	return out, err
}

// pathOf is the last element of the directory a provider's options load
// dashboards from, path or, in its place, folder, and whether the file
// decides it.
func pathOf(opts *node) (string, bool) {
	at := place{}.with("providers").with("options")
	n, name := opts.get("path"), "path"
	if n == nil {
		n, name = opts.get("folder"), "folder"
	}
	if n == nil || !n.str {
		return "", false
	}
	text, ok := provisioning{}.read(n, at.with(name))
	base := path.Base(path.Clean(text))
	return base, ok && base != "/" && base != "." && base != ".."
}

// loads reports whether p may load the dashboard file, and whether it
// surely does: a file provider loads every .json file below its path but
// those below a directory whose name begins with a dot, which it skips,
// its own included (Grafana 12.3.1, pod run R of the verify seat). The
// entry has the files by their place in the repository, not in Grafana's
// file system, so the plugin takes a provider to load the files below a
// directory of the entry named as its path's last element, when no
// directory from that one down to the file is hidden.
func (p provider) loads(file string) (maybe, surely bool) {
	if !p.file || !p.pathOK {
		return true, false
	}
	dirs := strings.Split(path.Dir(file), "/")
	for i, d := range dirs {
		surely = surely || d == p.base && !slices.ContainsFunc(dirs[i:], hidden)
	}
	surely = surely && strings.HasSuffix(file, ".json")
	return surely, surely
}

// hidden reports whether Grafana's walk of a provider's path skips the
// directory named name.
func hidden(name string) bool {
	return strings.HasPrefix(name, ".")
}

// orgFor is the organization the providers ps load the dashboard file
// into, and whether the files decide it: a provider surely loads it, every
// provider of the entry has an orgId the file decides and all are one
// organization, and no provider of another type than file may load it.
// Grafana's file provider walks its path down, so a provider of another
// organization whose path holds the file's directory loads it too, under
// a name the entry's layout need not show.
func orgFor(ps []provider, file string) (string, bool) {
	org, found := "", false
	for _, p := range ps {
		if !p.orgOK || org != "" && org != p.org {
			return "", false
		}
		org = p.org
		maybe, surely := p.loads(file)
		if maybe && !p.file {
			return "", false
		}
		found = found || surely
	}
	return org, found
}
