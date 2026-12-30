package ansible

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/extract/ini"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The ini inventory plugin of ansible-core 2.21 (plugins/inventory/ini.py),
// read line by line through the ini kind's ansible dialect: a header adds
// its group; [group:vars] is allowed only for a group a [group] or
// [group:children] header of the file declares, before or after it; a
// child must be a group by the end of the file, and becomes a child once
// it is; each host of a host line joins the section's group and takes the
// line's variables.

// pending is a group the file names before it declares it: in a vars
// header, or as a child, with the groups that name it as their child.
type pending struct {
	state   string // "vars" or "children"
	line    int
	parents []string
}

// iniReader reads one INI inventory into inv.
type iniReader struct {
	inv     *inventory
	file    string
	pending map[string]*pending
	order   []string // pending's names, in the order the file names them
	hosts   []string // the hosts of the last host line
	group   string   // the group of the current section
}

// iniInventory reads f, an INI inventory, into inv.
func iniInventory(inv *inventory, f wire.File) error {
	r := &iniReader{inv: inv, file: f.Path, pending: map[string]*pending{}, group: "ungrouped"}
	if err := ini.ReadInventory(f.Data, r.line); err != nil {
		return fmt.Errorf("%s: %w", f.Path, err)
	}
	return r.undeclared()
}

// line reads one line the dialect states.
func (r *iniReader) line(l ini.InventoryLine) error {
	switch l.Kind {
	case ini.InventoryHeader:
		return r.header(l)
	case ini.InventoryHost:
		return r.host(l)
	case ini.InventoryHostVar:
		return r.hostVar(l)
	case ini.InventoryGroupVar:
		return r.inv.setVariable(l.Group, l.Key, r.value(l))
	case ini.InventoryChild:
	}
	return r.child(l)
}

// header starts the section of l's group, adding the group, as the plugin
// does for every header, and declaring it unless the header is a vars one.
func (r *iniReader) header(l ini.InventoryLine) error {
	r.group = l.Group
	_, known := r.inv.groups[l.Group]
	if !known && l.Tag == "vars" && r.pending[l.Group] == nil {
		r.wait(l.Group, &pending{state: "vars", line: l.Line})
	}
	if _, err := r.inv.addGroup(l.Group); err != nil {
		return err
	}
	p := r.pending[l.Group]
	if p == nil || l.Tag == "vars" {
		return nil
	}
	return r.declare(l.Group, p)
}

// wait notes p, a group named before it is declared.
func (r *iniReader) wait(name string, p *pending) {
	r.pending[name] = p
	r.order = append(r.order, name)
}

// declare settles the pending group name, now declared: a child becomes a
// child of each group that named it.
func (r *iniReader) declare(name string, p *pending) error {
	delete(r.pending, name)
	r.order = slices.DeleteFunc(r.order, func(n string) bool { return n == name })
	if p.state != "children" {
		return nil
	}
	for _, parent := range p.parents {
		if err := r.inv.groups[parent].addChild(r.inv.groups[name]); err != nil {
			return fmt.Errorf("%s:%d: %w", r.file, p.line, err)
		}
	}
	return nil
}

// child makes the group l names a child of the section's group, or notes
// it to be made one once the file declares it.
func (r *iniReader) child(l ini.InventoryLine) error {
	if c := r.inv.groups[l.Value]; c != nil {
		if err := r.inv.groups[l.Group].addChild(c); err != nil {
			return fmt.Errorf("%s:%d: %w", r.file, l.Line, err)
		}
		return nil
	}
	if p := r.pending[l.Value]; p != nil {
		p.parents = append(p.parents, l.Group)
		return nil
	}
	r.wait(l.Value, &pending{state: "children", line: l.Line, parents: []string{l.Group}})
	return nil
}

// host adds each host of l's pattern to the section's group.
func (r *iniReader) host(l ini.InventoryLine) error {
	names, port, err := ini.ExpandHost(l.Host, true, maxHosts)
	if err != nil {
		return fmt.Errorf("%s:%d: the host %s: %w", r.file, l.Line, strconv.Quote(l.Host), err)
	}
	r.hosts = names
	at := value{file: r.file, line: l.Line}
	for _, name := range names {
		if err := r.inv.addHost(name, r.inv.groups[r.group], portValue(port, at), at); err != nil {
			return err
		}
	}
	return nil
}

// hostVar sets l's variable on each host of its line.
func (r *iniReader) hostVar(l ini.InventoryLine) error {
	for _, name := range r.hosts {
		if err := r.inv.setVariable(name, l.Key, r.value(l)); err != nil {
			return err
		}
	}
	return nil
}

// value is the value l sets.
func (r *iniReader) value(l ini.InventoryLine) value {
	return value{text: l.Value, file: r.file, line: l.Line, notLiteral: l.NotLiteral, scalar: true}
}

// undeclared refuses a file that leaves a group it names undeclared, as
// the plugin does once it has read the file, naming the first.
func (r *iniReader) undeclared() error {
	if len(r.order) == 0 {
		return nil
	}
	name := r.order[0]
	p := r.pending[name]
	if p.state == "vars" {
		return fmt.Errorf("%s:%d: section [%s:vars] is for a group the file does not declare, which ansible refuses", r.file, p.line, name)
	}
	return fmt.Errorf("%s:%d: section [%s:children] names %s, a group the file does not declare, which ansible refuses", r.file, p.line, p.parents[len(p.parents)-1], strconv.Quote(name))
}
