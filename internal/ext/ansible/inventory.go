package ansible

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// The inventory as ansible-core's InventoryData holds it once a source is
// parsed and reconcile_inventory has run: groups with their variables,
// children, hosts, depth and priority, and hosts with their variables and
// groups.

// value is one value a layer sets, where it sets it, and whether it is
// literal. A mapping or a list is no scalar: errata reads no path into
// one, so a host whose winning value is one makes the entry unknown.
type value struct {
	text       string
	file       string
	line       int
	notLiteral bool
	scalar     bool
}

// vars are the variables of one group, host or file, by name. A name in
// typed is a key YAML 1.1 may type as no string (1, yes, null), which
// errata cannot tell from the string of its text, so a read of that name
// is unknown.
type vars struct {
	byName map[string]value
	typed  map[string]string // the name, to where it is written
}

func newVars() vars { return vars{byName: map[string]value{}, typed: map[string]string{}} }

// group is one group of the inventory: its hosts are those it holds
// itself, not its children's.
type group struct {
	name     string
	vars     vars
	children []*group
	parents  []*group
	hosts    []*host
	holds    map[*host]bool
	priority int
	depth    int
}

// host is one host of the inventory: its own variables, the groups that
// hold it themselves, and the line it joined each at. ungroupedDropped
// marks a host reconcile took out of ungrouped, which then is none of its
// groups even through a child of ungrouped, as Host.remove_group leaves it.
type host struct {
	name             string
	vars             vars
	direct           []*group
	file             string
	line             int // where the host was first read
	lines            map[*group]int
	ungroupedDropped bool
}

// inventory is the groups and hosts of one source, in the order they were
// added.
type inventory struct {
	groups     map[string]*group
	groupOrder []*group
	hosts      map[string]*host
	hostOrder  []*host
}

// maxHosts is the most hosts an inventory may hold, ranges expanded: past
// any inventory a repository writes by hand, and small enough that the
// hosts' names hold a few megabytes. A variable so the fuzz target can
// lower it and spend its time on shapes, not on wide ranges.
var maxHosts = mostHosts

// mostHosts is maxHosts outside the fuzz target.
const mostHosts = 100_000

// maxGroups is the most groups an inventory may hold, so the walk of a
// host's groups is bounded.
const maxGroups = 10_000

// errTooLarge is the error of an inventory past maxHosts or maxGroups.
var errTooLarge = fmt.Errorf("holds more than %d hosts or %d groups, the most errata reads", mostHosts, maxGroups)

// newInventory is an inventory as InventoryData starts one: the groups all
// and ungrouped, ungrouped a child of all.
func newInventory() *inventory {
	inv := &inventory{groups: map[string]*group{}, hosts: map[string]*host{}}
	all, _ := inv.addGroup("all")
	ungrouped, _ := inv.addGroup("ungrouped")
	_ = all.addChild(ungrouped)
	return inv
}

// addGroup is the group name, added when it is new.
func (inv *inventory) addGroup(name string) (*group, error) {
	if g := inv.groups[name]; g != nil {
		return g, nil
	}
	if len(inv.groupOrder) == maxGroups {
		return nil, errTooLarge
	}
	g := &group{name: name, vars: newVars(), priority: 1, holds: map[*host]bool{}}
	inv.groups[name] = g
	inv.groupOrder = append(inv.groupOrder, g)
	return g, nil
}

// addHost adds the host name to the group g, as InventoryData.add_host
// does: a new host is made with its port, which sets ansible_port, and a
// host there before keeps the port it was made with.
func (inv *inventory) addHost(name string, g *group, port value, at value) error {
	if name == "" {
		return errors.New("an empty host name, which ansible refuses")
	}
	h := inv.hosts[name]
	if h == nil {
		if len(inv.hostOrder) == maxHosts {
			return errTooLarge
		}
		h = &host{name: name, vars: newVars(), file: at.file, line: at.line, lines: map[*group]int{}}
		inv.hosts[name] = h
		inv.hostOrder = append(inv.hostOrder, h)
		if port.text != "" {
			h.vars.byName["ansible_port"] = port
		}
	}
	g.addHost(h, at.line)
	return nil
}

// addHost makes g hold h, at line.
func (g *group) addHost(h *host, line int) {
	if g.holds[h] {
		return
	}
	g.hosts = append(g.hosts, h)
	g.holds[h] = true
	h.direct = append(h.direct, g)
	h.lines[g] = line
}

// removeHost makes g no longer hold h.
func (g *group) removeHost(h *host) {
	delete(g.holds, h)
	g.hosts = slices.DeleteFunc(g.hosts, func(o *host) bool { return o == h })
	h.direct = slices.DeleteFunc(h.direct, func(o *group) bool { return o == g })
}

// above is each group of start and each group above them, each once,
// nearest first.
func above(start []*group) []*group {
	out := slices.Clone(start)
	seen := map[*group]bool{}
	out = slices.DeleteFunc(out, func(g *group) bool {
		dup := seen[g]
		seen[g] = true
		return dup
	})
	for i := 0; i < len(out); i++ {
		for _, p := range out[i].parents {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// groups are the groups h is in: those that hold it and every group above
// them, as Host.get_groups lists them.
func (h *host) groups() []*group {
	out := above(h.direct)
	if h.ungroupedDropped {
		out = slices.DeleteFunc(out, func(g *group) bool { return g.name == "ungrouped" })
	}
	return out
}

// addChild makes c a child of g, as Group.add_child_group does: refused
// when c is g or a group above g, since that makes a loop.
func (g *group) addChild(c *group) error {
	if slices.Contains(above([]*group{g}), c) {
		return fmt.Errorf("adding group %s as a child of %s makes a loop, which ansible refuses", strconv.Quote(c.name), strconv.Quote(g.name))
	}
	if slices.Contains(g.children, c) {
		return nil
	}
	g.children = append(g.children, c)
	c.parents = append(c.parents, g)
	return nil
}

// allHosts are the hosts g and each group below it hold, each once, in
// the order of a walk down from g.
func (g *group) allHosts() []*host {
	var out []*host
	seen := map[*host]bool{}
	for _, d := range g.descendants() {
		for _, h := range d.hosts {
			if !seen[h] {
				seen[h] = true
				out = append(out, h)
			}
		}
	}
	return out
}

// descendants are g and every group below it, each once, nearest first.
func (g *group) descendants() []*group {
	out := []*group{g}
	seen := map[*group]bool{g: true}
	for i := 0; i < len(out); i++ {
		for _, c := range out[i].children {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// setVariable sets the variable key of the group or host named entity, as
// InventoryData.set_variable does: a group of that name takes it even when
// a host has the name too. A group's ansible_group_priority sets its
// priority, int() of the value, and is no variable.
func (inv *inventory) setVariable(entity, key string, v value) error {
	g, vs, err := inv.owner(entity)
	switch {
	case err != nil:
		return err
	case g != nil && key == "ansible_group_priority":
		return g.setPriority(v)
	}
	vs.byName[key] = v
	return nil
}

// owner is the variables a variable of entity goes to: the group named
// entity, returned too, or else the host.
func (inv *inventory) owner(entity string) (*group, vars, error) {
	if g := inv.groups[entity]; g != nil {
		return g, g.vars, nil
	}
	if h := inv.hosts[entity]; h != nil {
		return nil, h.vars, nil
	}
	return nil, vars{}, fmt.Errorf("%s is no group or host of the inventory", strconv.Quote(entity))
}

// setTyped marks key typed on the group or host named entity, which
// setVariable would set it on: a key errata cannot tell from the string of
// its text, written at where.
func (inv *inventory) setTyped(entity, key, where string) error {
	_, vs, err := inv.owner(entity)
	if err == nil {
		vs.typed[key] = where
	}
	return err
}

// setPriority sets g's priority to v, an integer written in decimal. Any
// other value ansible reads with int() too, or refuses; errata reads none
// of them.
func (g *group) setPriority(v value) error {
	n, err := strconv.Atoi(v.text)
	if err != nil || !v.scalar || v.notLiteral || !decimal.MatchString(v.text) {
		return fmt.Errorf("%s:%d: ansible_group_priority %s is not an integer written in decimal, the only one errata reads", v.file, v.line, strconv.Quote(v.text))
	}
	g.priority = n
	return nil
}

// reconcile does what reconcile_inventory does once a source is parsed:
// each group with no parent becomes a child of all; a host in ungrouped and
// in a group besides all leaves ungrouped; a host in no group but all
// joins ungrouped. It then sets each group's depth.
func (inv *inventory) reconcile() error {
	all, ungrouped := inv.groups["all"], inv.groups["ungrouped"]
	for _, g := range inv.groupOrder {
		if g != all && len(g.parents) == 0 {
			if err := all.addChild(g); err != nil {
				return err
			}
		}
	}
	for _, h := range inv.hostOrder {
		if err := inv.reconcileHost(h, all, ungrouped); err != nil {
			return err
		}
	}
	inv.setDepths(all)
	return nil
}

// reconcileHost moves h into or out of ungrouped, as reconcile_inventory
// does: a host ungrouped holds that is in a group besides all leaves it,
// and a host in no group but all joins it. It joins as add_child does:
// when a group has the host's name, that group becomes a child of
// ungrouped instead, and the host stays out.
func (inv *inventory) reconcileHost(h *host, all, ungrouped *group) error {
	groups := h.groups()
	others := slices.ContainsFunc(groups, func(g *group) bool { return g != all && g != ungrouped })
	switch {
	case ungrouped.holds[h] && others:
		ungrouped.removeHost(h)
		h.ungroupedDropped = true
	case others || slices.Contains(groups, ungrouped):
	case inv.groups[h.name] != nil:
		return ungrouped.addChild(inv.groups[h.name])
	default:
		ungrouped.addHost(h, h.line)
	}
	return nil
}

// setDepths sets each group's depth: 0 for all, and for each other group
// the longest walk down to it from all, which is what Group's
// _check_children_depth leaves once every child is added.
func (inv *inventory) setDepths(all *group) {
	order := inv.topological(all)
	for _, g := range order {
		for _, c := range g.children {
			c.depth = max(c.depth, g.depth+1)
		}
	}
}

// topological is every group below all, all first, each after all its
// parents. addChild refuses a loop, so there is such an order.
func (inv *inventory) topological(all *group) []*group {
	in := map[*group]int{}
	for _, g := range inv.groupOrder {
		in[g] = len(g.parents)
	}
	out := []*group{all}
	for i := 0; i < len(out); i++ {
		for _, c := range out[i].children {
			in[c]--
			if in[c] == 0 {
				out = append(out, c)
			}
		}
	}
	return out
}

// sortedGroups are h's groups but all, as sort_groups sorts them: by
// depth, then priority, then name.
func (h *host) sortedGroups() []*group {
	out := slices.DeleteFunc(h.groups(), func(g *group) bool { return g.name == "all" })
	slices.SortStableFunc(out, func(a, b *group) int {
		return cmp.Or(cmp.Compare(a.depth, b.depth), cmp.Compare(a.priority, b.priority), cmp.Compare(a.name, b.name))
	})
	return out
}
