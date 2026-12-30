package ansible

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the ansible kind. It reads one of:
//
//   - a host's variable: host and variable, in the inventory the entry's
//     file is, and the group_vars and host_vars beside it and beside
//     playbook_dir when that is set;
//   - each host's variable in a group: group and variable, likewise;
//   - the hosts of a group: group and hosts: true;
//   - a key of a collection or a role a requirements.yml names: collection
//     or role, and key.
type spec struct {
	host, group, variable string
	hosts                 bool
	playbookDir           string
	collection, role, key string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Host        *string `json:"host,omitempty"`
	Group       *string `json:"group,omitempty"`
	Variable    *string `json:"variable,omitempty"`
	Hosts       *bool   `json:"hosts,omitempty"`
	PlaybookDir *string `json:"playbook_dir,omitempty"`
	Collection  *string `json:"collection,omitempty"`
	Role        *string `json:"role,omitempty"`
	Key         *string `json:"key,omitempty"`
}

// maxName is the longest name a spec takes, in bytes: past any host,
// group, variable or collection name Ansible's users write, so each
// comparison is a constant cost.
const maxName = 1024

// collectionKeys and roleKeys are the keys of a requirement key reads, in
// the order the docs give them.
var (
	collectionKeys = []string{"name", "version", "source", "type"}
	roleKeys       = []string{"name", "src", "version", "scm"}
)

// magic are the variables Ansible sets itself, which no inventory layer
// gives a host (the docs' Special Variables): an inventory that writes one
// does not set what a play reads.
var magic = []string{
	"ansible_check_mode", "ansible_config_file", "ansible_dependent_role_names", "ansible_diff_mode",
	"ansible_facts", "ansible_forks", "ansible_inventory_sources", "ansible_limit", "ansible_loop",
	"ansible_loop_var", "ansible_index_var", "ansible_parent_role_names", "ansible_parent_role_paths",
	"ansible_play_batch", "ansible_play_hosts", "ansible_play_hosts_all", "ansible_play_name",
	"ansible_play_role_names", "ansible_playbook_python", "ansible_role_name", "ansible_role_names",
	"ansible_run_tags", "ansible_search_path", "ansible_skip_tags", "ansible_verbosity", "ansible_version",
	"group_names", "groups", "hostvars", "inventory_dir", "inventory_file", "inventory_hostname",
	"inventory_hostname_short", "omit", "play_hosts", "playbook_dir", "role_name", "role_names", "role_path",
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	s := spec{
		host: deref(r.Host), group: deref(r.Group), variable: deref(r.Variable), hosts: r.Hosts != nil && *r.Hosts,
		playbookDir: deref(r.PlaybookDir), collection: deref(r.Collection), role: deref(r.Role), key: deref(r.Key),
	}
	if err := checkLengths(r); err != nil {
		return spec{}, err
	}
	if r.Collection != nil || r.Role != nil {
		return s, s.checkRequirement(r)
	}
	return s, s.checkInventory(r)
}

// deref is *p, or "" for nil.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// checkLengths refuses a name past maxName, and an empty one.
func checkLengths(r rawSpec) error {
	for _, f := range []struct {
		name string
		v    *string
	}{{"host", r.Host}, {"group", r.Group}, {"variable", r.Variable}, {"playbook_dir", r.PlaybookDir}, {"collection", r.Collection}, {"role", r.Role}, {"key", r.Key}} {
		switch {
		case f.v == nil:
		case *f.v == "":
			return fmt.Errorf("ansible: %s is empty", f.name)
		case len(*f.v) > maxName:
			return fmt.Errorf("ansible: %s is %d bytes long, over the limit of %d", f.name, len(*f.v), maxName)
		}
	}
	return nil
}

// checkRequirement refuses a requirement spec that names both a collection
// and a role, sets a key neither has, or sets an inventory field.
func (s spec) checkRequirement(r rawSpec) error {
	keys := collectionKeys
	what := "collection"
	switch {
	case r.Collection != nil && r.Role != nil:
		return errors.New("ansible: collection and role are both set; an entry reads one requirement")
	case r.readsInventory():
		return errors.New("ansible: collection and role read a requirements file; leave out host, group, variable, hosts and playbook_dir")
	case r.Role != nil:
		keys, what = roleKeys, "role"
	}
	if !slices.Contains(keys, s.key) {
		return fmt.Errorf("ansible: a %s's key is one of %s, not %s", what, joined(keys), strconv.Quote(s.key))
	}
	return nil
}

// readsInventory reports whether r sets a field of an inventory read.
func (r rawSpec) readsInventory() bool {
	return r.Host != nil || r.Group != nil || r.Variable != nil || r.Hosts != nil || r.PlaybookDir != nil
}

// checkInventory refuses an inventory spec that is not one of the reads
// spec names.
func (s spec) checkInventory(r rawSpec) error {
	switch {
	case r.Key != nil:
		return errors.New("ansible: key reads a requirement; write collection or role, or leave key out")
	case (r.Host == nil) == (r.Group == nil):
		return errors.New("ansible: set one of host and group, or collection or role for a requirements file")
	}
	if err := s.checkRead(r); err != nil {
		return err
	}
	return s.checkNames()
}

// checkRead refuses an inventory spec that reads neither a variable nor
// a group's hosts, or both.
func (s spec) checkRead(r rawSpec) error {
	switch {
	case r.Hosts != nil && (!*r.Hosts || r.Host != nil || r.Variable != nil):
		return errors.New("ansible: hosts takes true, with group and no variable, to list the group's hosts")
	case r.Variable == nil && !s.hosts:
		return errors.New("ansible: variable is required, or hosts: true with group")
	case r.PlaybookDir != nil && r.Variable == nil:
		return errors.New("ansible: playbook_dir adds the group_vars and host_vars beside a playbook, which only a variable reads")
	}
	return nil
}

// checkNames refuses a variable Ansible sets itself, and a host or
// playbook directory errata cannot name a path by.
func (s spec) checkNames() error {
	if slices.Contains(magic, s.variable) {
		return fmt.Errorf("ansible: %s is a variable Ansible sets itself, which no inventory gives a host", strconv.Quote(s.variable))
	}
	if s.host != "" && s.variable != "" {
		if err := wire.CheckPath("host_vars/" + s.host); err != nil || strings.Contains(s.host, "/") {
			return fmt.Errorf("ansible: host %s is no name a host_vars file can have", strconv.Quote(s.host))
		}
	}
	if s.playbookDir != "" && s.playbookDir != "." {
		if err := wire.CheckPath(s.playbookDir); err != nil {
			return fmt.Errorf("ansible: playbook_dir: %w", err)
		}
	}
	return nil
}

// joined is names, quoted and joined for a message.
func joined(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return strings.Join(quoted, ", ")
}

// requirement reports whether s reads a requirements file.
func (s spec) requirement() bool { return s.collection != "" || s.role != "" }

// searches are the files s's entry reads besides its own: for a variable,
// the group_vars and host_vars beside the inventory, and beside
// playbook_dir when it is set, with its vars_plugins; for any inventory read, each ansible.cfg in
// the inventory's directory and above it, whose settings may change what
// errata reads. A requirements file reads nothing more.
//
// A host's own host_vars are named, so only that host's directory makes
// the entry unknown; group_vars and every host_vars of a group are a
// pattern, since the groups are the inventory's. A pattern that matches a
// directory, as group_vars/web/ does, refuses the entry: errata sends no
// directory (docs/plugin-protocol.md, Patterns).
func (s spec) searches() []wire.Search {
	if s.requirement() {
		return nil
	}
	out := []wire.Search{{Names: []string{cfgName}, Up: true}}
	if s.playbookDir != "" {
		dir := s.playbookDir
		out = append(out, wire.Search{Dir: &dir, Names: []string{cfgName}, Up: true})
	}
	if s.variable == "" {
		return out
	}
	out = append(out, s.varsSearch(nil))
	if s.playbookDir != "" {
		dir := s.playbookDir
		out = append(out, s.varsSearch(&dir), wire.Search{Dir: &dir, Names: []string{varsPluginsDir}})
	}
	return out
}

// varsPluginsDir is the directory beside a playbook whose vars plugins
// ansible-core 2.21.5 runs without their being enabled (measured): a
// plugin that sets no REQUIRES_ENABLED adds variables errata does not
// see. errata sends no directory, so a vars_plugins directory there
// refuses the entry; beside the inventory, or at the root, ansible runs
// none.
const varsPluginsDir = "vars_plugins"

// varsSearch is the search of the group_vars and host_vars in dir, nil for
// the inventory's own directory.
func (s spec) varsSearch(dir *string) wire.Search {
	if s.host == "" {
		return wire.Search{Dir: dir, Names: []string{}, Patterns: []string{"group_vars/*", "host_vars/*"}}
	}
	names := []string{}
	for _, ext := range varsExts {
		names = append(names, path.Join("host_vars", s.host+ext))
	}
	return wire.Search{Dir: dir, Names: names, Patterns: []string{"group_vars/*"}}
}

// written is s as the build reply writes it out.
func (s spec) written() json.RawMessage {
	r := rawSpec{}
	for _, f := range []struct {
		to **string
		v  string
	}{{&r.Host, s.host}, {&r.Group, s.group}, {&r.Variable, s.variable}, {&r.PlaybookDir, s.playbookDir}, {&r.Collection, s.collection}, {&r.Role, s.role}, {&r.Key, s.key}} {
		if f.v != "" {
			v := f.v
			*f.to = &v
		}
	}
	if s.hosts {
		r.Hosts = &s.hosts
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings and a bool alone always marshal
	return out
}
