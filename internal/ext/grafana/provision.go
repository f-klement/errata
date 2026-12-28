package grafana

import (
	"fmt"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// document is one provisioning file the entry reads: a file, or one file
// of a Helm values file's chart key.
type document struct {
	file string
	n    *node
}

// documents are the provisioning files f holds: f itself, or with values
// each file the chart key holds, refusing one of another apiVersion than 1.
func (s spec) documents(c *collector, f wire.File, maxBytes int64) ([]document, error) {
	top, err := parseYAML(f.Path, f.Data, maxBytes, s.raw.Values != nil)
	if err != nil {
		return nil, err
	}
	if s.raw.Values == nil {
		return []document{{f.Path, top}}, checkVersion(f.Path, top)
	}
	held, err := shaped(f.Path, top, *s.raw.Values, mappingNode)
	if held == nil {
		c.hint(f.Path + " sets no " + *s.raw.Values)
		return nil, err
	}
	var out []document
	for i, d := range held.vals {
		if d.kind != mappingNode {
			return nil, fmt.Errorf("%s:%d: %s.%s is %s, where the chart takes a provisioning file", f.Path, d.line, *s.raw.Values, held.keys[i].text, shapes[d.kind])
		}
		out = append(out, document{f.Path, d})
		if err := checkHeld(f.Path, *s.raw.Values+"."+held.keys[i].text, d); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// chartSources are the keys by which the chart takes a provisioning file
// from elsewhere than the values: a file of the chart, or a Secret.
var chartSources = []string{"file", "secret", "secretFile"}

// checkHeld refuses the provisioning file d a values file holds under the
// chart key name when Grafana would not read it as the plugin does: one the
// chart takes from a file of the chart or a Secret, which the entry does
// not have, one with a key Helm writes back as another, or one of another
// apiVersion than 1.
func checkHeld(file, name string, d *node) error {
	for _, k := range chartSources {
		if d.get("apiVersion") == nil && d.get(k) != nil {
			return fmt.Errorf("%s:%d: %s sets %s, so the chart takes this provisioning file from a file of the chart or a Secret, which the entry does not read; read that file with an entry of its own", file, d.line, name, k)
		}
	}
	if k := retypedKey(d); k != nil {
		return fmt.Errorf("%s:%d: the key %s is no string to Helm, which reads a values file as YAML 1.1, so the chart writes it back as another key, as it writes n as false; quote it", file, k.line, q(k.text))
	}
	return checkVersion(file, d)
}

// retypedKey is the first key below n that is not the text Grafana keeps,
// in a values file a plain key YAML 1.1 types, such as n, on, 010 or 1.0,
// which Helm writes back as false, true, 8 or 1; nil when there is none.
func retypedKey(n *node) *node {
	for i, v := range n.vals {
		if n.kind == mappingNode && n.keys[i].odd {
			return n.keys[i]
		}
		if k := retypedKey(v); k != nil {
			return k
		}
	}
	return nil
}

// checkVersion refuses a provisioning file whose apiVersion is not 1, which
// Grafana reads by another schema, or one it refuses; a file of no key
// holds nothing.
func checkVersion(file string, d *node) error {
	if len(d.keys) == 0 {
		return nil
	}
	v := d.get("apiVersion")
	switch {
	case v == nil:
		return fmt.Errorf("%s:%d: sets no apiVersion, so Grafana reads it by the schema before apiVersion 1, which the plugin does not read", file, d.line)
	case v.kind != scalarNode || v.str || v.odd || v.text != "1":
		return fmt.Errorf("%s:%d: apiVersion is %s; the plugin reads apiVersion 1, written as the number 1", file, v.line, inMessage(v))
	}
	return nil
}

// inMessage is n in a message: a scalar's text, quoted, and the shape of
// anything else.
func inMessage(n *node) string {
	if n.kind != scalarNode {
		return shapes[n.kind]
	}
	return q(n.text)
}

// readProvisioning adds the values s selects in the provisioning files of
// files.
func (s spec) readProvisioning(c *collector, files []wire.File, maxBytes int64) error {
	var docs []document
	for _, f := range files {
		ds, err := s.documents(c, f, maxBytes)
		if err != nil {
			return err
		}
		docs = append(docs, ds...)
	}
	lit := provisioning{helm: s.raw.Values != nil}
	if s.raw.Names != nil {
		return s.listProvisioned(c, docs, lit)
	}
	sel := set(s.raw.provisioners())
	if len(sel) == 0 {
		for _, d := range docs {
			if err := c.walk(start{file: d.file, fans: fans(s.key), lit: lit}, d.n, s.key, walking{}); err != nil {
				return err
			}
		}
		return nil
	}
	its, err := itemsIn(docs, sel[0].field, lit)
	if err != nil {
		return err
	}
	return s.readItems(c, its, sel[0], lit)
}

// section is a list of a provisioning file whose items have names: its
// key, and its items as a message names one.
type section struct {
	key  string
	noun string
}

// sections are each selector's section.
var sections = map[string]section{
	"datasource":    {"datasources", "datasource"},
	"provider":      {"providers", "provider"},
	"contact_point": {"contactPoints", "contact point"},
	"group":         {"groups", "group"},
}

// item is an item of a section: its file and the index of its document
// among the entry's, its node, and its name as
// Grafana keeps it, with whether the file alone decides the name. Of a
// rule group, also its folder and its orgId, 1 when it sets none, which
// Grafana tells two groups of one name apart by.
type item struct {
	file    string
	doc     int
	n       *node
	name    string
	literal bool
	folder  string
	org     string
	// apart is whether the file alone decides what tells the item apart
	// from another of its section: its name, and a group's folder.
	apart bool
}

// id is what Grafana tells it apart from another item of its section by:
// its name, and a group's org and folder.
func (it item) id() string { return it.org + "\x00" + it.folder + "\x00" + it.name }

// itemsOf are the items of the section sec in docs, in their order,
// refusing an item that is no mapping or has no name, which Grafana
// refuses, and two items Grafana cannot tell apart, which leave the entry
// unable to tell which Grafana keeps: two of one name, or two rule groups
// of one name in one folder of one org.
func itemsOf(docs []document, sec section, lit reading) ([]item, error) {
	var out []item
	seen := map[string]bool{}
	for i, d := range docs {
		list, err := listOf(d.file, d.n, sec.key)
		if err != nil {
			return nil, err
		}
		for _, n := range list {
			it, err := itemOf(d.file, n, sec, lit)
			if err != nil {
				return nil, err
			}
			it.doc = i
			if it.apart && seen[it.id()] {
				return nil, fmt.Errorf("%s:%d: a second %s is named %s%s; the entry cannot tell which Grafana keeps", d.file, n.line, sec.noun, q(it.name), it.in())
			}
			seen[it.id()] = seen[it.id()] || it.apart
			out = append(out, it)
		}
	}
	return out, nil
}

// in names a group's folder in a message, and is "" for any other item.
func (it item) in() string {
	if it.n.get("folder") == nil {
		return ""
	}
	return " in the folder " + q(it.folder)
}

// itemOf is the item n of the section sec.
func itemOf(file string, n *node, sec section, lit reading) (item, error) {
	if n.kind != mappingNode {
		return item{}, fmt.Errorf("%s:%d: a %s is %s, where Grafana reads a mapping", file, n.line, sec.noun, shapes[n.kind])
	}
	name := n.get("name")
	if name == nil || name.kind != scalarNode {
		return item{}, fmt.Errorf("%s:%d: a %s has no name, which Grafana requires", file, n.line, sec.noun)
	}
	at := place{}.with(sec.key)
	text, literal := lit.read(name, at.with("name"))
	it := item{file: file, n: n, name: text, literal: literal, apart: literal}
	if sec.key == "groups" {
		it = it.group(at, lit)
	}
	return it, nil
}

// group is it, a rule group at at, with its folder and its orgId.
func (it item) group(at place, lit reading) item {
	if f := it.n.get("folder"); f != nil && f.kind == scalarNode {
		var ok bool
		it.folder, ok = lit.read(f, at.with("folder"))
		it.apart = it.apart && ok
	}
	it.org = "1"
	if o := it.n.get("orgId"); o != nil && o.kind == scalarNode {
		it.org = o.text
	}
	return it
}

// readItems adds the values the key selects below each item sel names.
// An item whose name the file does not decide may be any, so it is an
// error but where sel is "*".
func (s spec) readItems(c *collector, its []item, sel selector, lit reading) error {
	sec := sections[sel.field]
	for _, it := range its {
		if !every(sel.v) && !it.literal {
			return fmt.Errorf("%s:%d: the name of a %s is %s, which Grafana expands from its environment, so the entry cannot tell whether it is %s", it.file, it.n.line, sec.noun, q(it.name), q(*sel.v))
		}
		if !every(sel.v) && it.name != *sel.v {
			continue
		}
		st := start{file: it.file, where: sel.field + " " + q(it.name) + shared(its, it, sec), fans: every(sel.v) || fans(s.key) || shared(its, it, sec) != "", lit: lit}
		if err := c.walk(st, it.n, s.key, walking{at: place{}.with(sec.key)}); err != nil {
			return err
		}
	}
	return nil
}

// shared names the folder of a rule group, and its orgId, when another
// item of its has its name, so a value's condition tells the two apart; it
// is "" for any other item, and for a group whose name no other has.
func shared(its []item, it item, sec section) string {
	if sec.key != "groups" {
		return ""
	}
	var folder, org bool
	for _, o := range its {
		if o.n == it.n || o.name != it.name {
			continue
		}
		folder = true
		org = org || o.folder == it.folder
	}
	switch {
	case org:
		return ", folder " + q(it.folder) + ", orgId " + it.org
	case folder:
		return ", folder " + q(it.folder)
	}
	return ""
}

// listProvisioned adds the name or the uid of each datasource of docs.
// Grafana makes up a uid for a datasource that sets none, which no file
// holds.
func (s spec) listProvisioned(c *collector, docs []document, lit reading) error {
	sec := sections["datasource"]
	its, err := itemsIn(docs, "datasource", lit)
	if err != nil {
		return err
	}
	key := "name"
	if *s.raw.Names == "datasource_uids" {
		key = "uid"
	}
	for _, it := range its {
		if it.n.get(key) == nil {
			c.hint("the datasource " + q(it.name) + " sets no uid, so Grafana makes one up, which no file holds")
		}
		if err := c.walk(start{file: it.file, lit: lit}, it.n, []step{nameStep(key)}, walking{at: place{}.with(sec.key)}); err != nil {
			return err
		}
	}
	return nil
}
