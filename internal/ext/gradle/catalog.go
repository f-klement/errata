package gradle

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// val is a value read, at the file and line where it is written. lit says
// whether errata vouches for s: when false, s is the expression as the
// file writes it.
type val struct {
	s    string
	lit  bool
	file string
	line int
}

// catalog is a version catalog, its tables by alias as Gradle's accessors
// name them (accessor), each alias with its key as written.
type catalog struct {
	file     string
	versions map[string]entry
	tables   map[string]map[string]entry // libraries and plugins
	order    map[string][]string         // each table's keys, as written
}

// entry is one alias of a catalog's table.
type entry struct {
	key  string
	node *tnode
}

// accessor is the name Gradle's accessor gives an alias: its -, _ and .
// each a step, so guava-core and guava_core are both libs.guava.core.
func accessor(alias string) string {
	return strings.NewReplacer("-", ".", "_", ".").Replace(alias)
}

// parseCatalog reads a catalog's tables, and refuses an alias Gradle
// refuses: one aliasRefusal names, and two aliases of one table that
// Gradle's accessors name alike.
func parseCatalog(file string, data []byte) (*catalog, error) {
	root, err := parseTOML(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	c := &catalog{file: file, tables: map[string]map[string]entry{}, order: map[string][]string{}}
	for _, table := range []string{"versions", "libraries", "plugins"} {
		byName := map[string]entry{}
		t := root.get(table)
		for _, key := range keysOf(t) {
			a := accessor(key)
			if why := aliasRefusal(table, key); why != "" {
				return nil, fmt.Errorf("%s:%d: the %s alias %s %s, which Gradle refuses", file, t.field[key].line, table, strconv.Quote(key), why)
			}
			if prior, ok := byName[a]; ok {
				return nil, fmt.Errorf("%s:%d: %s and %s are one alias, libs.%s, which Gradle refuses", file, t.field[key].line, strconv.Quote(prior.key), strconv.Quote(key), a)
			}
			byName[a] = entry{key, t.field[key]}
		}
		c.tables[table] = byName
		c.order[table] = keysOf(t)
	}
	c.versions = c.tables["versions"]
	return c, nil
}

// aliasRefusal is why Gradle 9.9.4 refuses alias in table, "" when it
// takes it. Every alias matches [a-z]([a-zA-Z0-9_.\-])+. A library's
// first part may not be bundles, versions or plugins, the names of the
// accessors beside libs' own. A library or a plugin may not be extensions
// or convention, nor any alias hold a part class, which the generated
// accessors cannot be named (Gradle fails to compile them for a version).
func aliasRefusal(table, alias string) string {
	parts := strings.Split(accessor(alias), ".")
	switch {
	case !aliasShape(alias):
		return `does not match [a-z]([a-zA-Z0-9_.\-])+`
	case table == "libraries" && slices.Contains([]string{"bundles", "versions", "plugins"}, parts[0]):
		return "starts with " + parts[0]
	case table != "versions" && (alias == "extensions" || alias == "convention"):
		return "is a name Gradle reserves"
	case slices.Contains(parts, "class"):
		return "has a part class"
	}
	return ""
}

// aliasShape reports whether alias matches [a-z]([a-zA-Z0-9_.\-])+.
func aliasShape(alias string) bool {
	if len(alias) < 2 || alias[0] < 'a' || alias[0] > 'z' {
		return false
	}
	for _, c := range []byte(alias[1:]) {
		if !aliasByte(c) {
			return false
		}
	}
	return true
}

// aliasByte reports whether c may follow an alias's first letter.
func aliasByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-'
}

// keysOf are the keys of t in their order, none for a t that is no table.
func keysOf(t *tnode) []string {
	if t == nil || !t.table {
		return nil
	}
	return t.keys
}

// at is the val of n as written, at its line in the catalog.
func (c *catalog) at(n *tnode, s string, lit bool) val {
	return val{s: s, lit: lit, file: c.file, line: n.line}
}

// written is n as a val: a string's content, literal; any other value's
// text, or a table's keys, not literal.
func (c *catalog) written(n *tnode) val {
	switch {
	case n.str != nil:
		return c.at(n, *n.str, true)
	case n.table:
		return c.at(n, "{"+strings.Join(n.keys, ", ")+"}", false)
	}
	return c.at(n, n.text, false)
}

// version is the version an alias of [versions] declares, by its
// accessor's name: a string is literal, a rich version is not, and an
// alias the catalog does not declare is false.
func (c *catalog) version(name string) (val, bool) {
	e, ok := c.versions[name]
	if !ok {
		return val{}, false
	}
	return c.written(e.node), true
}

// versionOf is the version a library or a plugin declares in n, its
// version: a string; a table with ref alone, the version of that alias of
// [versions]; or a rich version, not literal. A ref to no alias is not
// literal either, since Gradle refuses it.
func (c *catalog) versionOf(n *tnode) val {
	if ref := n.get("ref"); ref != nil && ref.str != nil && len(n.keys) == 1 {
		if v, ok := c.version(accessor(*ref.str)); ok {
			return v
		}
		return c.at(ref, *ref.str, false)
	}
	return c.written(n)
}

// coords are a dependency's or a plugin's fields, each with where it is
// written; a field not declared is missing from the map.
type coords map[string]val

// library is the coordinates of the alias of [libraries] whose accessor
// is name: "group:name:version", or a table of module or group and name,
// and version.
func (c *catalog) library(name string) (coords, bool) {
	e, ok := c.tables["libraries"][name]
	if !ok {
		return nil, false
	}
	return c.libraryOf(e.node), true
}

// libraryOf is the coordinates n declares, an entry of [libraries].
func (c *catalog) libraryOf(n *tnode) coords {
	if n.str != nil {
		return c.notation(n, *n.str)
	}
	out := coords{}
	if m := n.get("module"); m != nil && m.str != nil {
		out = c.notation(m, *m.str)
	}
	for _, f := range []string{"group", "name"} {
		if v := n.get(f); v != nil {
			out[f] = c.written(v)
		}
	}
	if v := n.get("version"); v != nil {
		out["version"] = c.versionOf(v)
	}
	return out
}

// notation is the fields of "group:name" or "group:name:version", written
// in n.
func (c *catalog) notation(n *tnode, s string) coords {
	out := coords{}
	for i, part := range strings.SplitN(s, ":", 3) {
		out[[]string{"group", "name", "version"}[i]] = c.at(n, part, true)
	}
	return out
}

// plugin is the id and version of the alias of [plugins] whose accessor
// is name: "id:version", or a table of id and version.
func (c *catalog) plugin(name string) (coords, bool) {
	e, ok := c.tables["plugins"][name]
	if !ok {
		return nil, false
	}
	return c.pluginOf(e.node), true
}

// pluginOf is the id and version n declares, an entry of [plugins].
func (c *catalog) pluginOf(n *tnode) coords {
	out := coords{}
	if n.str != nil {
		id, version, found := strings.Cut(*n.str, ":")
		out["id"] = c.at(n, id, true)
		if found {
			out["version"] = c.at(n, version, true)
		}
		return out
	}
	if v := n.get("id"); v != nil {
		out["id"] = c.written(v)
	}
	if v := n.get("version"); v != nil {
		out["version"] = c.versionOf(v)
	}
	return out
}
