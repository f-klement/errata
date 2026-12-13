package plugin

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// rootRecorded refuses spec, a read request's spec, when the plugin may
// not read it: a plugin of protocol 2 or 3, which no spec request asks
// (oldProtocol); an object no spec reply took at load (declared); or a
// path the reply declares the read reads as root that the lock does not
// record for p (Lock.Sudo), naming the path and the command that records
// it; for an object only a rule asked about while it ran (askedAtRun),
// which that command never records, it says to list the hosts in the
// entry instead. A plugin errata cannot run, or one that provides no
// read, is left to the read, which says why.
func (p *Plugin) rootRecorded(spec json.RawMessage) error {
	if err := p.oldProtocol(); err != nil {
		return err
	}
	if !p.checks() {
		return nil
	}
	paths, err := p.declared(spec)
	if err != nil {
		return err
	}
	for _, path := range paths {
		switch {
		case slices.Contains(p.sudo, path):
		case p.askedAtRun(spec):
			return fmt.Errorf("plugin %s would read %s as root, which its spec reply declares for the object %s, and %s does not record that path for it: the rule asked about the object while it ran, as it does on a host another extractor gives, and errata plugin sudo records only the paths of the objects a config writes, so list the hosts in the entry's hosts to read as root on them", p.exe.label, rootRead(path), spec, LockFile)
		default:
			return fmt.Errorf("plugin %s would read %s as root, which its spec reply declares for the object %s, and %s does not record that path for it: errata plugin sudo records every path the config reads as root, and the lock's review then shows it", p.exe.label, rootRead(path), spec, LockFile)
		}
	}
	return nil
}

// RecordSudo sets the paths l records for each plugin's reads as root to
// paths, by plugin name, the paths the configs' entries read as root: in
// order, each once, and none for a plugin no entry asks for. A plugin
// paths names that l does not pin is refused, and l is left as it was.
// It returns the lines that say what changed, a path added or dropped,
// plugin by plugin in l's order.
func (l *Lock) RecordSudo(paths map[string][]string) ([]string, error) {
	next, diff, err := l.sudoDiff(paths)
	if err != nil {
		return nil, err
	}
	said := make([]string, len(diff))
	for i, d := range diff {
		said[i] = d.say("errata-ext-%s reads %s as root: recorded", "errata-ext-%s no longer reads %s as root: dropped")
	}
	l.Sudo = next
	return said, nil
}

// CheckSudo is each difference between the paths l records for each
// plugin's reads as root and paths, the paths the configs' entries read as
// root by plugin name: a path an entry reads that l does not record, and
// one l records that no entry reads. It changes nothing; none means l
// records exactly paths. A plugin paths names that l does not pin is
// refused, as RecordSudo refuses it. A CI job runs it as errata plugin
// sudo --check, so a lock that has drifted from the config in either
// direction fails the pipeline (owner, 2026-12-07).
func (l Lock) CheckSudo(paths map[string][]string) ([]string, error) {
	_, diff, err := l.sudoDiff(paths)
	if err != nil {
		return nil, err
	}
	said := make([]string, len(diff))
	for i, d := range diff {
		said[i] = d.say("errata-ext-%s reads %s as root, and "+LockFile+" does not record it", LockFile+" records %[2]s for errata-ext-%[1]s, and no entry reads it as root")
	}
	return said, nil
}

// rootRead is r, a root read the lock records (CheckRootRead), as a
// message names what it reads: a path as it is, and a command as the
// output of it, such as the output of auditctl -l.
func rootRead(r string) string {
	if strings.HasPrefix(r, "/") {
		return r
	}
	return "the output of " + r
}

// rootChange is a path that an entry reads as root and the lock does not
// record (added), or one the lock records that no entry reads.
type rootChange struct {
	plugin, path string
	added        bool
}

// say is c in the words of added or dropped, formats of the plugin's name
// and the path.
func (c rootChange) say(added, dropped string) string {
	if c.added {
		return fmt.Sprintf(added, c.plugin, rootRead(c.path))
	}
	return fmt.Sprintf(dropped, c.plugin, rootRead(c.path))
}

// sudoDiff is the root paths l would record for paths, by plugin name,
// sorted and each once, and how they differ from what l records, plugin
// by plugin in l's order. A plugin paths names that l does not pin is
// refused.
func (l Lock) sudoDiff(paths map[string][]string) (map[string][]string, []rootChange, error) {
	for _, name := range slices.Sorted(maps.Keys(paths)) {
		if _, ok := l.Pin(name); !ok {
			return nil, nil, fmt.Errorf("an entry reads %s as root through plugin %s, and %s does not pin it; install it first with errata plugin install %s", paths[name][0], name, LockFile, name)
		}
	}
	var diff []rootChange
	next := map[string][]string{}
	for _, p := range l.Pins {
		want := slices.Compact(slices.Sorted(slices.Values(paths[p.Name])))
		for _, path := range want {
			if !slices.Contains(l.Sudo[p.Name], path) {
				diff = append(diff, rootChange{p.Name, path, true})
			}
		}
		for _, path := range l.Sudo[p.Name] {
			if !slices.Contains(want, path) {
				diff = append(diff, rootChange{p.Name, path, false})
			}
		}
		if len(want) > 0 {
			next[p.Name] = want
		}
	}
	return next, diff, nil
}
