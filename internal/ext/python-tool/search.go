package pythontool

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// doc is one parsed file the tool may read, with the source it was read
// as.
type doc struct {
	path string
	src  *source
	root *node
}

// named is a table of a doc and the name a message gives it.
type named struct {
	name string
	node *node
	rest []string // the key's parts below it
}

// hit is a setting found in a doc.
type hit struct {
	table string
	key   []string // as the file writes it
	n     *node
}

// tree reports whether d's syntax names a table by its dotted path, as
// TOML and JSON do, rather than as one INI section.
func (d *doc) tree() bool { return d.src.syntax == synTOML || d.src.syntax == synJSONC }

// table is the table of d called name, nil when there is none.
func (d *doc) table(name string) *node {
	n := d.root.field[name]
	if d.tree() {
		n = d.root.at(tablePath(name)...)
	}
	if n == nil || n.shape != table {
		return nil
	}
	return n
}

// below is each table a prefix names: in TOML, each table directly below
// the dotted path the prefix ends with a dot after; in INI, each section
// whose name starts with it, DEFAULT aside.
func (d *doc) below(prefix string) []named {
	var out []named
	if d.tree() {
		parent := strings.TrimSuffix(prefix, ".")
		p := d.table(parent)
		if p == nil {
			return nil
		}
		for _, k := range p.keys {
			if t := p.field[k]; t.shape == table {
				out = append(out, named{name: parent + "." + k, node: t})
			}
		}
		return out
	}
	for _, k := range d.root.keys {
		if strings.HasPrefix(k, prefix) && k != iniDefault && d.root.field[k].shape == table {
			out = append(out, named{name: k, node: d.root.field[k]})
		}
	}
	return out
}

// places is each table of d that may hold key, with the parts of the key
// below it: a %s in a table's name takes the key's first part.
func (d *doc) places(key []string) []named {
	var out []named
	for _, pattern := range d.src.tables {
		name, rest := pattern, key
		if strings.Contains(pattern, "%s") {
			name, rest = strings.Replace(pattern, "%s", key[0], 1), key[1:]
		}
		if t := d.table(name); t != nil {
			out = append(out, named{name: name, node: t, rest: rest})
			if d.src.firstTable {
				break
			}
		}
	}
	for _, p := range d.src.prefixes {
		for _, t := range d.below(p) {
			t.rest = key
			out = append(out, t)
		}
	}
	return out
}

// hits is each setting of key in d, and each setting of a twin of key, a
// name that differs from it only between - and _. configparser lowers an
// option's name, so the key is lowered for an INI file it reads, and a
// key a section leaves out is DEFAULT's, as configparser's get finds it.
func (d *doc) hits(key []string, twins bool) ([]hit, []hit) {
	var found, alike []hit
	for _, place := range d.places(key) {
		for i, k := range variants(place.rest, d.src.syntax == synINI) {
			n := d.get(place.node, k)
			switch {
			case n == nil || slices.ContainsFunc(append(found, alike...), func(h hit) bool { return h.n == n }):
			case i == 0 || twins:
				found = append(found, hit{table: place.name, key: k, n: n})
			default:
				alike = append(alike, hit{table: place.name, key: k, n: n})
			}
		}
	}
	return found, alike
}

// get is the node at k in table t, or in DEFAULT for an INI file, as
// configparser's get falls back to it.
func (d *doc) get(t *node, k []string) *node {
	if n := t.at(k...); n != nil || d.src.syntax != synINI {
		return n
	}
	return d.root.field[iniDefault].at(k...)
}

// variants is key, then its twins: key with every - written _, and with
// every _ written -.
func variants(key []string, lower bool) [][]string {
	write := func(f func(string) string) []string {
		out := make([]string, len(key))
		for i, p := range key {
			if out[i] = f(p); lower {
				out[i] = strings.ToLower(out[i])
			}
		}
		return out
	}
	out := [][]string{write(func(p string) string { return p })}
	for _, w := range [][]string{write(func(p string) string { return strings.ReplaceAll(p, "-", "_") }), write(func(p string) string { return strings.ReplaceAll(p, "_", "-") })} {
		if !slices.ContainsFunc(out, func(o []string) bool { return slices.Equal(o, w) }) {
			out = append(out, w)
		}
	}
	return out
}

// lookup is one search for a spec's setting among a request's files.
type lookup struct {
	s     spec
	files map[string][]byte
	order []string // the request's paths, in its order
	left  int      // the tokens the files may still count (bound.go)
	limit int
	chain []*doc // the file the tool reads, then each file it extends
}

// find is the setting s names among files, as the tool would find it: its
// values, why there is none, or an error.
func (s spec) find(files []wire.File, maxBytes int64) ([]wire.Value, string, error) {
	l := &lookup{s: s, files: map[string][]byte{}}
	l.limit = tokenLimit(maxBytes)
	l.left = l.limit
	for _, f := range files {
		l.files[f.Path], l.order = f.Data, append(l.order, f.Path)
	}
	chosen, err := l.choose()
	if err != nil || chosen == nil {
		return nil, l.noFile(), err
	}
	if err := l.follow(chosen); err != nil {
		return nil, "", err
	}
	if s.tool.refuse != nil {
		if err := s.tool.refuse(s, *l); err != nil {
			return nil, "", fmt.Errorf("%s: %w", chosen.path, err)
		}
	}
	return l.value()
}

// dirs are the directories the tool looks in, in order: dir, then for a
// tool that walks, each directory above it up to the root, "".
func (s spec) dirs() []string {
	dirs := []string{s.dir}
	for d := s.dir; s.tool.walk && d != ""; {
		if d = path.Dir(d); d == "." {
			d = ""
		}
		dirs = append(dirs, d)
	}
	return dirs
}

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// choose is the file the tool takes for its configuration: in the first
// directory that holds one, the first of the tool's sources there that
// counts. A file the search reaches that does not parse is an error, and
// so is a file the tool itself refuses.
func (l *lookup) choose() (*doc, error) {
	for _, dir := range l.s.dirs() {
		for i := range l.s.tool.sources {
			src := &l.s.tool.sources[i]
			d, err := l.read(join(dir, src.name), src)
			if err != nil || d == nil {
				if err != nil {
					return nil, err
				}
				continue
			}
			if src.counted == nil || src.counted(d) {
				return d, l.rest(dir, i)
			}
		}
	}
	return nil, nil
}

// rest reads, for a tool that reads them, the sources of dir after the
// one at i, so a file the tool refuses there is refused here too, as pytest
// loads each later file of the directory to warn that it ignores it.
func (l *lookup) rest(dir string, i int) error {
	if !l.s.tool.readsRest {
		return nil
	}
	for j := i + 1; j < len(l.s.tool.sources); j++ {
		if _, err := l.read(join(dir, l.s.tool.sources[j].name), &l.s.tool.sources[j]); err != nil {
			return err
		}
	}
	return nil
}

// read parses the file at p as src, nil when the request does not hold it
// or the source is one the plugin only probes.
func (l *lookup) read(p string, src *source) (*doc, error) {
	data, ok := l.files[p]
	switch {
	case !ok:
		return nil, nil
	case src.probe != nil:
		return nil, fileError(p, src.probe(data))
	}
	if err := l.count(p, data); err != nil {
		return nil, err
	}
	root, err := parse(data, src.syntax, l.s.tool.dialect)
	if err != nil {
		return nil, fileError(p, err)
	}
	d := &doc{path: p, src: src, root: root}
	if src.check != nil {
		if err := src.check(d); err != nil {
			return nil, fileError(p, err)
		}
	}
	return d, nil
}

func parse(data []byte, syn syntax, dl dialect) (*node, error) {
	switch syn {
	case synINI:
		return parseINI(data, dl)
	case synIniconfig:
		return parseIniconfig(data)
	case synJSONC:
		return parseJSONC(data)
	default: // synTOML
		if err := checkPythonText(data, false); err != nil {
			return nil, err
		}
		return parseTOML(data)
	}
}

// lineAt is a parser's error that starts with the line it is about.
var lineAt = regexp.MustCompile(`^line ([0-9]+): `)

// fileError is err with the file's path before it, and before the line
// when err names one, as path:line: message; nil when err is nil.
func fileError(p string, err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if m := lineAt.FindStringSubmatch(msg); m != nil {
		return errors.New(p + ":" + m[1] + ": " + msg[len(m[0]):])
	}
	return errors.New(p + ": " + msg)
}

// follow builds the chain from chosen: chosen, then each file it extends,
// each named relative to the file that names it and read as the tool reads
// such a file. A base outside the repository, one the request does not
// hold, one whose name the tool would expand, and a cycle are errors.
func (l *lookup) follow(chosen *doc) error {
	l.chain = []*doc{chosen}
	for d := chosen; l.s.tool.extend != ""; {
		found, _ := d.hits([]string{l.s.tool.extend}, false)
		if len(found) == 0 {
			return nil
		}
		next, err := l.base(d, found[0])
		if err != nil {
			return err
		}
		l.chain, d = append(l.chain, next), next
	}
	return nil
}

// base is the file h, a setting of d's extend key, names. An error of its
// own names the line of h; one of the file it names names that file.
func (l *lookup) base(d *doc, h hit) (*doc, error) {
	next, err := l.baseAt(d, h)
	var own baseError
	if errors.As(err, &own) {
		return nil, fileError(d.path+":"+strconv.Itoa(h.n.line), own.error)
	}
	return next, err
}

// baseError is an error of the extend setting itself, not of the file
// it names.
type baseError struct{ error }

func (l *lookup) baseAt(d *doc, h hit) (*doc, error) {
	name := h.n.text
	if h.n.shape != scalar {
		return nil, baseError{fmt.Errorf("%s names no single file", l.s.tool.extend)}
	}
	if err := l.baseName(name); err != nil {
		return nil, err
	}
	p := path.Clean(path.Join(path.Dir(d.path), name))
	switch {
	case p == ".." || strings.HasPrefix(p, "../"):
		return nil, baseError{fmt.Errorf("%s is %s, a path outside the repository", l.s.tool.extend, strconv.Quote(name))}
	case slices.ContainsFunc(l.chain, func(c *doc) bool { return c.path == p }):
		return nil, baseError{fmt.Errorf("%s names %s, which the chain of files extends already: a cycle, which %s refuses", l.s.tool.extend, p, l.s.tool.name)}
	}
	src := l.s.tool.base(path.Base(p))
	next, err := l.read(p, &src)
	if err == nil && next == nil {
		err = baseError{fmt.Errorf("%s names %s, which the entry's files do not hold; add it to files", l.s.tool.extend, p)}
	}
	return next, err
}

// baseName refuses a base's name that errata cannot follow as the tool
// would: one with a backslash, one the tool expands, and an absolute path.
func (l *lookup) baseName(name string) error {
	switch {
	case strings.Contains(name, `\`):
		return baseError{fmt.Errorf("%s is %s, which holds a backslash; write the path with /", l.s.tool.extend, strconv.Quote(name))}
	case strings.ContainsAny(name, "$~"):
		return baseError{fmt.Errorf("%s is %s, which %s expands from the environment or the home directory, which errata does not see", l.s.tool.extend, strconv.Quote(name), l.s.tool.name)}
	case path.IsAbs(name):
		return baseError{fmt.Errorf("%s is %s, a path outside the repository", l.s.tool.extend, strconv.Quote(name))}
	default:
		return nil
	}
}

// value is the setting in the first file of the chain that sets it, or
// why there is none.
func (l *lookup) value() ([]wire.Value, string, error) {
	for _, d := range l.chain {
		found, alike := d.hits(l.s.path, l.s.tool.twins)
		switch {
		case len(found) > 1:
			return nil, "", fmt.Errorf("%s: %s sets %s twice, at lines %d (in %s) and %d (in %s), and the plugin does not say which %s takes", d.path, d.path, l.s.key, found[0].n.line, tableName(found[0].table), found[1].n.line, tableName(found[1].table), l.s.tool.name)
		case len(found) == 1:
			vs, err := l.values(d, found[0])
			return vs, "", err
		case len(alike) > 0:
			return nil, "", fmt.Errorf("%s:%d: sets %s, not %s, and %s does not read the one as the other; write the key as the file does", d.path, alike[0].n.line, strings.Join(alike[0].key, "."), l.s.key, l.s.tool.name)
		}
	}
	if err := l.foreignLater(); err != nil {
		return nil, "", err
	}
	return nil, l.unset(), nil
}

// foreignLater refuses a key the chosen file leaves out when it is a file
// that counts by setting an option and a later file of its directory sets
// the key: the tool takes the first only when it sets an option the tool
// knows, which the plugin cannot tell.
func (l *lookup) foreignLater() error {
	chosen := l.chain[0]
	if !chosen.src.foreign {
		return nil
	}
	i := slices.IndexFunc(l.s.tool.sources, func(s source) bool { return s.name == chosen.src.name })
	for j := i + 1; j < len(l.s.tool.sources); j++ {
		src := &l.s.tool.sources[j]
		d, err := l.read(join(dir(chosen.path), src.name), src)
		if err != nil {
			return err
		}
		if found, _ := d.hitsOrNone(l.s.path); len(found) > 0 {
			return fmt.Errorf("%s: %s takes its settings from it only when it sets an option %s knows, and %s, which sets %s, comes after it; the plugin cannot tell which %s reads", chosen.path, l.s.tool.name, l.s.tool.name, d.path, l.s.key, l.s.tool.name)
		}
	}
	return nil
}

// hitsOrNone is d's hits, none for a nil d.
func (d *doc) hitsOrNone(key []string) ([]hit, []hit) {
	if d == nil {
		return nil, nil
	}
	return d.hits(key, false)
}

func tableName(t string) string {
	if t == "" {
		return "the top of the file"
	}
	return "[" + t + "]"
}

// values are the values of h, found in d: a scalar's text, or each item of
// a list, at its own line. A table, or a list that holds one, has no text.
func (l *lookup) values(d *doc, h hit) ([]wire.Value, error) {
	items := []*node{h.n}
	if h.n.shape == list {
		items = h.n.items
	}
	key := strings.Join(h.key, ".")
	out := []wire.Value{}
	for _, n := range items {
		if n.shape != scalar {
			return nil, fmt.Errorf("%s:%d: %s is a table or holds one, which has no value to compare; name a key inside it", d.path, n.line, l.s.key)
		}
		if len(out) == wire.MaxValues {
			return nil, fmt.Errorf("%s:%d: %s holds more than %d values, the limit", d.path, n.line, l.s.key, wire.MaxValues)
		}
		text := n.text
		out = append(out, wire.Value{Text: &text, File: d.path, Line: n.line, Key: &key, NotLiteral: l.notLiteral(d, h, n)})
	}
	return out, nil
}

// notLiteral reports whether the tool reads n, a scalar of d and the
// value of h or an item of it, as other text than the file writes: a TOML
// value str() writes otherwise (restated), a value holding a character
// the tool expands, % in an INI file the tool interpolates, and a value
// the tool's computes marks. The key is the spec's, lowered as
// configparser lowers an option's name.
func (l *lookup) notLiteral(d *doc, h hit, n *node) bool {
	t := l.s.tool
	key := strings.ToLower(l.s.key)
	item := h.n.shape == list
	expands := ""
	if t.expands != nil {
		expands = t.expands(key)
	}
	if d.src.syntax == synINI && t.dialect.interpolation {
		expands += "%"
	}
	return l.restated(h, n, key, item) || strings.ContainsAny(n.text, expands) || t.computes != nil && t.computes(key, n.text, item)
}

// restated reports whether a tool that reads n, of hit h, through Python's
// str() gets other text than the file writes: a TOML number str() writes
// otherwise for every tool (3.10 is 3.1, 1_00 is 100), and a boolean,
// date or time for a tool that stringifies it at key in h's table.
func (l *lookup) restated(h hit, n *node, key string, item bool) bool {
	f := l.s.tool.stringifies
	return n.restated || n.native() && f != nil && f(key, h.table, item)
}

// noFile is why there is no value when no file the tool reads is among the
// request's files.
func (l *lookup) noFile() string {
	names := make([]string, len(l.s.tool.sources))
	for i, src := range l.s.tool.sources {
		names[i] = src.name
	}
	where := "in " + l.s.where()
	if l.s.tool.walk && l.s.dir != "" {
		where += " and each directory above it up to the root"
	}
	return fmt.Sprintf("%s takes none of the entry's files for its configuration: it looks %s for %s, and the entry's files hold none it takes; %s", l.s.tool.name, where, strings.Join(names, ", "), l.s.tool.none)
}

// unset is why there is no value when the file the tool reads does not set
// the key.
func (l *lookup) unset() string {
	paths := make([]string, len(l.chain))
	for i, d := range l.chain {
		paths[i] = d.path
	}
	msg := fmt.Sprintf("%s reads %s, and it does not set %s", l.s.tool.name, paths[0], l.s.key)
	if len(paths) > 1 {
		msg = fmt.Sprintf("%s reads %s, which extends %s, and none of them sets %s", l.s.tool.name, paths[0], strings.Join(paths[1:], ", "), l.s.key)
	}
	if l.s.tool.unset != nil {
		if note := l.s.tool.unset(l.s, l.chain); note != "" {
			return msg + note
		}
	}
	return msg + "; " + l.s.tool.name + " then uses its default"
}
