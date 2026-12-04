package pythontool

import (
	"fmt"
	"slices"
	"strings"
)

// ruffBase is how ruff reads a file another names in extend: a
// pyproject.toml by its [tool.ruff] table, any other file by its top
// (pyproject.rs, load_options).
func ruffBase(name string) source {
	if name == "pyproject.toml" {
		return source{name: name, syntax: synTOML, tables: []string{"tool.ruff"}}
	}
	return source{name: name, syntax: synTOML, tables: []string{""}}
}

// ruffChained are the settings ruff gathers along the chain of files
// rather than taking from the first that sets them: the rule selections,
// which a later select restarts and each ignore adds to, and the lists
// whose extend- form adds to the base's (Configuration::combine and
// LintConfiguration::combine in configuration.rs).
var ruffChained = []string{"select", "ignore", "fixable", "unfixable", "per-file-ignores", "exclude", "include"}

// ruffRefuse refuses a setting ruff does not take from the first file of
// the chain that sets it: a chained one when the chain holds more than one
// file, and a lint setting written both under [lint] and at the top, the
// deprecated place, in one file or along the chain, where ruff takes the
// one under [lint] within a file (Configuration::from_options) and the
// nearer file's along the chain (combine).
func ruffRefuse(s spec, l lookup) error {
	last := strings.ReplaceAll(s.path[len(s.path)-1], "_", "-")
	chained := strings.HasPrefix(last, "extend-") || slices.Contains(ruffChained, last)
	if chained && len(l.chain) > 1 {
		return fmt.Errorf("ruff gathers %s along the files that extend one another rather than taking it from one, which the plugin does not do", s.key)
	}
	if err := ruffTargetRefuse(s, l); err != nil {
		return err
	}
	other := append([]string{"lint"}, s.path...)
	if s.path[0] == "lint" && len(s.path) > 1 {
		other = s.path[1:]
	}
	for _, d := range l.chain {
		if found, alike := d.hits(other, false); len(found)+len(alike) > 0 {
			return fmt.Errorf("%s:%d sets %s too, which ruff reads as the same setting: it takes the one under [lint] before the one at the top of a file, and a file's before the file it extends, which the plugin does not weigh", d.path, append(found, alike...)[0].n.line, strings.Join(other, "."))
		}
	}
	return nil
}

// ruffTargetRefuse refuses target-version when a pyproject.toml of the
// chain, before the file that sets it, has requires-python in [project]:
// ruff gives that file's options the target-version requires-python
// implies before it combines the files (load_options in pyproject.rs), so
// that one wins over the base's.
func ruffTargetRefuse(s spec, l lookup) error {
	if s.key != "target-version" {
		return nil
	}
	for _, d := range l.chain {
		if found, _ := d.hits(s.path, false); len(found) > 0 {
			return nil
		}
		if req := requiresPython(d); req != nil {
			return fmt.Errorf("%s:%d sets requires-python in [project], from which ruff takes target-version for a file that sets none, before it reads any file that one extends, by a minimum the plugin does not compute", d.path, req.line)
		}
	}
	return nil
}

// requiresPython is the requires-python of [project] in d, nil when there
// is none. ruff reads it in a pyproject.toml, written requires-python or
// requires_python; in a ruff.toml, which ruff refuses with a [project]
// table, it makes a refusal of the plugin's too.
func requiresPython(d *doc) *node {
	for _, k := range []string{"requires-python", "requires_python"} {
		if n := d.root.at("project", k); n != nil {
			return n
		}
	}
	return nil
}
