package ansible

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/ini"
)

// The yaml inventory plugin of ansible-core 2.21 (plugins/inventory/yaml.py):
// the document is a mapping of groups; each group a mapping of vars,
// children and hosts, or null; children a mapping of groups, each read as
// a group is, and made a child once it is read; hosts a mapping of host
// patterns to their variables. A section written as a string is a mapping
// of that one name to null. A key besides the three, and a group that is
// neither a mapping nor null, is passed over with a warning.

// errNotYAMLInventory is the error of a document the yaml plugin does not
// take, which ansible hands to its ini plugin next: an empty one, and one
// that is no mapping.
var errNotYAMLInventory = errors.New("is no YAML inventory")

// yamlInventory reads d, a YAML inventory, into inv.
func yamlInventory(inv *inventory, d *yamlDoc) error {
	root := d.root
	if root == nil || root.Shape != core.Mapping || len(root.Keys) == 0 {
		return errNotYAMLInventory
	}
	if p := root.Field["plugin"]; p != nil && d.truthy(p) {
		return errors.New("configures an inventory plugin, which computes the inventory when Ansible runs; errata reads no dynamic inventory")
	}
	r := &yamlReader{inv: inv, d: d}
	for i, name := range root.Keys {
		if _, err := r.group(name, root.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// yamlReader reads one YAML inventory into inv.
type yamlReader struct {
	inv *inventory
	d   *yamlDoc
}

// group reads the group name, whose data is n, and returns it, nil when
// the plugin passes it over.
func (r *yamlReader) group(name string, n *core.Node) (*group, error) {
	if keyTyped(name) {
		return nil, fmt.Errorf("%s: the group %s may be a %s to YAML 1.1, and ansible takes only a string as a group's name", r.d.where(n.LineOfKey()), strconv.Quote(name), "key of another type")
	}
	if n.Shape != core.Mapping && !r.d.null(n) {
		return nil, nil
	}
	g, err := r.inv.addGroup(name)
	if err != nil || n.Shape != core.Mapping {
		return g, err
	}
	if err := r.checkSections(name, n); err != nil {
		return nil, err
	}
	for i, k := range n.Keys {
		if err := r.section(g, k, n.Vals[i]); err != nil {
			return nil, err
		}
	}
	return g, nil
}

// checkSections refuses a vars, children or hosts section that is neither
// a mapping, null nor a string.
func (r *yamlReader) checkSections(name string, n *core.Node) error {
	for _, s := range []string{"vars", "children", "hosts"} {
		v := n.Field[s]
		if v != nil && v.Shape != core.Mapping && !r.d.null(v) && !r.d.str(v) {
			return fmt.Errorf("%s: the %s of group %s is neither a mapping nor a string, which ansible refuses", r.d.where(v.Line), s, strconv.Quote(name))
		}
	}
	return nil
}

// section reads the section k of g, whose data is n.
func (r *yamlReader) section(g *group, k string, n *core.Node) error {
	entries := r.entries(n)
	switch {
	case entries == nil:
		return nil
	case k == "vars":
		return r.vars(g, entries)
	case k == "children":
		return r.children(g, entries)
	case k == "hosts":
		return r.hosts(g, entries)
	}
	return nil
}

// entry is one key of a section and its data, nil for a key a string
// section names.
type entry struct {
	key  string
	data *core.Node
	line int
}

// entries are the keys of a section and their data: those of a mapping,
// or the one name a string section holds, as a mapping of it to null; and
// nil for a section the plugin passes over.
func (r *yamlReader) entries(n *core.Node) []entry {
	switch {
	case n.Shape == core.Mapping:
		out := make([]entry, len(n.Keys))
		for i, k := range n.Keys {
			out[i] = entry{key: k, data: n.Vals[i], line: n.Vals[i].LineOfKey()}
		}
		return out
	case r.d.str(n):
		return []entry{{key: n.Text, line: n.Line}}
	}
	return nil
}

// vars sets each variable of g's vars.
func (r *yamlReader) vars(g *group, entries []entry) error {
	for _, e := range entries {
		v := value{file: r.d.file, line: e.line, scalar: true}
		if e.data != nil {
			v = r.d.value(e.data)
		} else {
			v.text, v.notLiteral = "null", true
		}
		if err := r.set(g.name, e, v); err != nil {
			return err
		}
	}
	return nil
}

// children reads each child group and makes it a child of g, as
// InventoryData.add_child does: a name that is no group but a host's adds
// the host to g.
func (r *yamlReader) children(g *group, entries []entry) error {
	for _, e := range entries {
		data := e.data
		if data == nil {
			data = &core.Node{Shape: core.Scalar, Type: core.TypeNull, Line: e.line}
			r.d.notes[data] = note{plain: true}
		}
		c, err := r.group(e.key, data)
		if err != nil {
			return err
		}
		if err := r.addChild(g, c, e); err != nil {
			return err
		}
	}
	return nil
}

// addChild makes c, the group e names, a child of g; with c nil, a group
// the plugin passed over, the host of that name joins g.
func (r *yamlReader) addChild(g, c *group, e entry) error {
	if c != nil {
		return g.addChild(c)
	}
	if c = r.inv.groups[e.key]; c != nil {
		return g.addChild(c)
	}
	if h := r.inv.hosts[e.key]; h != nil {
		g.addHost(h, e.line)
		return nil
	}
	return fmt.Errorf("%s: %s is not a known host nor group, which ansible refuses as a child of %s", r.d.where(e.line), strconv.Quote(e.key), strconv.Quote(g.name))
}

// hosts adds the hosts of each host pattern to g, with the pattern's
// variables, as _populate_host_vars does: each host made or found, then
// each variable set.
func (r *yamlReader) hosts(g *group, entries []entry) error {
	for _, e := range entries {
		if keyTyped(e.key) {
			return fmt.Errorf("%s: the host %s may be a key of another type to YAML 1.1, and ansible takes only a string as a host", r.d.where(e.line), strconv.Quote(e.key))
		}
		vs, err := r.hostVars(e)
		if err != nil {
			return err
		}
		if err := r.populate(g, e, vs); err != nil {
			return err
		}
	}
	return nil
}

// hostVars are the variables a host pattern's data sets, in order: none
// for data Python reads as false, as `or {}` reads it, and an error for any
// other data that is no mapping.
func (r *yamlReader) hostVars(e entry) ([]entry, error) {
	if e.data == nil || !r.d.truthy(e.data) {
		return nil, nil
	}
	if e.data.Shape != core.Mapping {
		return nil, fmt.Errorf("%s: the variables of host %s are no mapping, which ansible refuses", r.d.where(e.line), strconv.Quote(e.key))
	}
	return r.entries(e.data), nil
}

// populate adds each host e's pattern expands to to g, then sets vs on
// each.
func (r *yamlReader) populate(g *group, e entry, vs []entry) error {
	names, port, err := ini.ExpandHost(e.key, false, maxHosts)
	if err != nil {
		return fmt.Errorf("%s: the host %s: %w", r.d.where(e.line), strconv.Quote(e.key), err)
	}
	at := value{file: r.d.file, line: e.line}
	for _, name := range names {
		if err := r.inv.addHost(name, g, portValue(port, at), at); err != nil {
			return err
		}
		for _, v := range vs {
			if err := r.set(name, v, r.d.value(v.data)); err != nil {
				return err
			}
		}
	}
	return nil
}

// set sets e's variable to v on the group or host named entity, or, for
// a key YAML 1.1 may type as no string, marks the name typed there.
func (r *yamlReader) set(entity string, e entry, v value) error {
	if keyTyped(e.key) {
		return r.inv.setTyped(entity, e.key, r.d.where(e.line))
	}
	return r.inv.setVariable(entity, e.key, v)
}

// portValue is ansible_port as Host sets it from port, a port written in
// the host pattern at, or no value for none.
func portValue(port string, at value) value {
	if port == "" {
		return value{}
	}
	text, literal := ini.PortValue(port)
	return value{text: text, file: at.file, line: at.line, notLiteral: !literal, scalar: true}
}
