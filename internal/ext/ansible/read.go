package ansible

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// errNoFile is the error of an extract request with no file, which errata
// sends only for an entry with no file; every entry of the kind has one.
var errNoFile = errors.New("the request holds no file; an entry of the kind names an inventory or a requirements file")

// read is the values s reads in files, the entry's own file first, or why
// there is none.
func (s spec) read(files []wire.File) ([]wire.Value, string, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, "", err
	}
	if s.requirement() {
		return s.readRequirements(files[0])
	}
	return s.readInventory(files[0], x)
}

// reading is one read of an inventory: the request's files, the inventory,
// and the directories whose group_vars and host_vars apply.
type reading struct {
	s    spec
	inv  *inventory
	vars *varsReader
	dirs []string // the inventory's directory, then playbook_dir's
}

// readInventory reads the inventory f and answers s from it.
func (s spec) readInventory(f wire.File, x *sent.Files) ([]wire.Value, string, error) {
	invDir := path.Dir(path.Clean(f.Path))
	if err := checkConfigs(x, invDir, s.playbookDir); err != nil {
		return nil, "", err
	}
	inv, err := readSource(f)
	if err != nil {
		return nil, "", err
	}
	r := &reading{s: s, inv: inv, vars: &varsReader{files: x, read: map[string]*varsFile{}}, dirs: []string{invDir}}
	if s.playbookDir != "" {
		r.dirs = append(r.dirs, path.Clean(s.playbookDir))
	}
	switch {
	case s.hosts:
		return r.groupHosts()
	case s.host != "":
		return r.hostVariable()
	}
	return r.groupVariable()
}

// readSource reads f as ansible-core's inventory manager reads a file
// source: refused when it is encrypted, a script or a TOML inventory, which
// errata does not read; else by the yaml plugin when its name is one the
// plugin takes and it is a YAML inventory, and by the ini plugin when it
// is not. The inventory is reconciled once it is read.
func readSource(f wire.File) (*inventory, error) {
	switch {
	case bytes.HasPrefix(f.Data, vaultHeader):
		return nil, fmt.Errorf("%s %w", f.Path, errVault)
	case bytes.HasPrefix(f.Data, []byte("#!")):
		return nil, fmt.Errorf("%s: starts with #!, so ansible runs it as an inventory script, and errata reads no dynamic inventory", f.Path)
	case path.Ext(f.Path) == ".toml":
		return nil, fmt.Errorf("%s: a TOML inventory, which ansible's toml plugin reads and errata does not", f.Path)
	}
	inv, err := yamlSource(f)
	if errors.Is(err, errNotYAMLInventory) {
		inv = newInventory()
		err = iniInventory(inv, f)
	}
	if err != nil {
		return nil, err
	}
	return inv, inv.reconcile()
}

// yamlExts are the extensions the yaml plugin takes, beside none.
var yamlExts = []string{".yaml", ".yml", ".json"}

// yamlSource is the inventory the yaml plugin reads from f, or
// errNotYAMLInventory when it does not take f: its name has an extension
// it does not take, f does not parse as YAML or holds more than one
// document, which PyYAML refuses too, or f holds no YAML inventory. f is
// read as JSON when Python's json module takes it (loadFile). Any other
// refusal of errata's reader is an error, not a file for the ini plugin:
// Ansible reads that file as YAML, or its loader refuses it whole, as it
// refuses a tag it has no constructor for, and its ini plugin then fails
// on the YAML text. Such a refusal is a repeated key, which ansible takes
// the last value of, a JSON file errata cannot read as ansible does, a
// tag, a value YAML 1.2 does not read under its tag, such as !!bool yes,
// and errata's limits.
func yamlSource(f wire.File) (*inventory, error) {
	if ext := path.Ext(f.Path); ext != "" && !slices.Contains(yamlExts, ext) {
		return nil, errNotYAMLInventory
	}
	d, err := loadFile(f)
	switch {
	case errors.Is(err, errUnreadJSON):
		return nil, fmt.Errorf("%s %w", f.Path, err)
	case err != nil && isRepeatedKey(err):
		return nil, fmt.Errorf("%s: %w; ansible takes the last value of a repeated key, and errata refuses the file", f.Path, err)
	case unparsed(err):
		return nil, errNotYAMLInventory
	case err != nil:
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	inv := newInventory()
	if err := yamlInventory(inv, d); err != nil {
		return nil, err
	}
	return inv, nil
}

// unparsed reports whether err refuses a file PyYAML does not parse
// either, which Ansible hands to its ini plugin: one of more than one
// document, or one yaml.v3 does not parse, whose refusal starts with
// "yaml: ", where the yaml reader's own refusals start with the line.
func unparsed(err error) bool {
	return errors.Is(err, errMoreDocuments) || err != nil && strings.HasPrefix(err.Error(), "yaml: ")
}

// isRepeatedKey reports whether err is the yaml reader's refusal of a key
// repeated in one mapping.
func isRepeatedKey(err error) bool {
	return bytes.Contains([]byte(err.Error()), []byte("is repeated in one mapping"))
}

// layers are the places h's variables come from, lowest first, as
// ansible-core 2.21's VariableManager.get_vars merges them for a host with
// the default VARIABLE_PRECEDENCE (the table of the plugin's reference):
// the inventory's vars of all, then of each of h's groups, sorted; then
// group_vars/all beside the inventory and beside the playbook; then
// group_vars of every group, sorted, beside the inventory, and only then
// of every group beside the playbook, since groups_plugins_inventory runs
// whole before groups_plugins_play; then h's own inventory variables, and
// host_vars beside the inventory and beside the playbook.
func (r *reading) layers(h *host) ([]layer, error) {
	groups := h.sortedGroups()
	out := []layer{{what: "the inventory's vars of group all", vars: r.inv.groups["all"].vars}}
	for _, g := range groups {
		out = append(out, layer{what: "the inventory's vars of group " + strconv.Quote(g.name), vars: g.vars})
	}
	names := []string{"all"}
	for _, g := range groups {
		names = append(names, g.name)
	}
	// all beside each directory, then every group beside each directory.
	var err error
	for _, dir := range r.dirs {
		if out, err = r.varsLayers(out, dir, "group_vars", names[:1]); err != nil {
			return nil, err
		}
	}
	for _, dir := range r.dirs {
		if out, err = r.varsLayers(out, dir, "group_vars", names[1:]); err != nil {
			return nil, err
		}
	}
	out = append(out, layer{what: "the inventory's variables of host " + strconv.Quote(h.name), vars: h.vars})
	for _, dir := range r.dirs {
		if out, err = r.varsLayers(out, dir, "host_vars", []string{h.name}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// varsLayers is out with the layer of each vars file dir/sub holds for
// names, in their order, after it.
func (r *reading) varsLayers(out []layer, dir, sub string, names []string) ([]layer, error) {
	for _, name := range names {
		vf, err := r.vars.lookup(dir, sub, name)
		if err != nil {
			return nil, err
		}
		if vf == nil {
			continue
		}
		l := layer{what: sub + " of " + strconv.Quote(name) + " beside " + dir, vars: vf.vars}
		if vf.opaque {
			l.opaque = vf.path
		}
		out = append(out, l)
	}
	return out, nil
}

// variableOf is the value of s's variable for h, found false when no
// layer sets it.
func (r *reading) variableOf(h *host) (wire.Value, bool, error) {
	if !varsName(h.name) {
		return wire.Value{}, false, fmt.Errorf("the host %s has no name a host_vars file can have, so errata cannot tell which one ansible reads", strconv.Quote(h.name))
	}
	layers, err := r.layers(h)
	if err != nil {
		return wire.Value{}, false, err
	}
	v, found, err := find(layers, r.s.variable)
	if err != nil || !found {
		return wire.Value{}, false, err
	}
	text, key, cond := v.text, r.s.variable, "host "+h.name
	return wire.Value{Text: &text, File: v.file, Line: v.line, NotLiteral: v.notLiteral, Key: &key, Condition: &cond}, true, nil
}

// varsName reports whether name, a group's or a host's, names a vars file
// errata can look up: not empty, ., .., or with a /.
func varsName(name string) bool {
	return name != "" && name != "." && name != ".." && !slices.Contains([]byte(name), '/')
}

// hostVariable answers a host's variable.
func (r *reading) hostVariable() ([]wire.Value, string, error) {
	h := r.inv.hosts[r.s.host]
	if h == nil {
		return nil, "the inventory has no host " + strconv.Quote(r.s.host), nil
	}
	v, found, err := r.variableOf(h)
	if err != nil || !found {
		return nil, r.unset(), err
	}
	return []wire.Value{v}, "", nil
}

// groupVariable answers the variable of each host of a group.
func (r *reading) groupVariable() ([]wire.Value, string, error) {
	g := r.inv.groups[r.s.group]
	if g == nil {
		return nil, "the inventory has no group " + strconv.Quote(r.s.group), nil
	}
	var out []wire.Value
	for _, h := range g.allHosts() {
		v, found, err := r.variableOf(h)
		if err != nil {
			return nil, "", err
		}
		if found {
			out = append(out, v)
		}
	}
	return out, "no host of group " + strconv.Quote(r.s.group) + " " + r.unsetTail(), nil
}

// unset says why a host's variable has no value.
func (r *reading) unset() string {
	return "host " + strconv.Quote(r.s.host) + " " + r.unsetTail()
}

// unsetTail says where else Ansible may set the variable.
func (r *reading) unsetTail() string {
	return "gets no " + strconv.Quote(r.s.variable) + " from the inventory, its group_vars or its host_vars; a play, a role, a fact, include_vars or -e may still set it when Ansible runs"
}

// groupHosts answers the hosts of a group, those of its children
// included, as Group.get_hosts lists them.
func (r *reading) groupHosts() ([]wire.Value, string, error) {
	g := r.inv.groups[r.s.group]
	if g == nil {
		return nil, "the inventory has no group " + strconv.Quote(r.s.group), nil
	}
	var out []wire.Value
	seen := map[*host]bool{}
	for _, d := range g.descendants() {
		for _, h := range d.hosts {
			if seen[h] {
				continue
			}
			seen[h] = true
			name := h.name
			out = append(out, wire.Value{Text: &name, File: h.file, Line: h.lines[d]})
		}
	}
	return out, "group " + strconv.Quote(r.s.group) + " has no host", nil
}
