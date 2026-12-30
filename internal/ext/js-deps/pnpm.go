package jsdeps

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/npmrange"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// workspaceName is the file a pnpm workspace's root holds.
const workspaceName = "pnpm-workspace.yaml"

// workspace is one pnpm-workspace.yaml: its path and each catalog it
// defines by name, the default one as default, each a mapping of a package
// to its range, as pnpm's getCatalogsFromWorkspaceManifest gives them.
type workspace struct {
	path     string
	catalogs map[string]*core.Node
	order    []string // the catalogs' names in the file's order
	keys     *keys    // how the file wrote its keys
}

// defaultCatalog is the name of the catalog a range catalog: names, which
// the workspace defines under catalog or catalogs.default.
const defaultCatalog = "default"

// readWorkspace reads the catalogs of f, a pnpm-workspace.yaml, with the
// checks pnpm's readWorkspaceManifest makes, which refuses the file in
// each case: a document that is no mapping, a packages that is no list of
// strings, a catalog that is no mapping or holds a range that is no
// string, and the default catalog defined twice. An empty file defines no
// catalog.
func readWorkspace(f wire.File, limit int64) (*workspace, error) {
	ks := newKeys(f.Data)
	t, err := core.Source{File: f.Path, Limit: limit}.ParseManifest(f.Data, workspaceName, core.YAMLFormat, ks.firstDocument, false)
	if err != nil {
		return nil, placed(f.Path, err)
	}
	w := &workspace{path: f.Path, catalogs: map[string]*core.Node{}, keys: ks}
	if t == nil || t.Shape == core.Scalar && t.Type == core.TypeNull {
		return w, nil
	}
	if t.Shape != core.Mapping {
		return nil, fail(f.Path, t, "the file is %s, and pnpm reads a mapping of its settings", kindOf(t))
	}
	if err := checkPackages(f.Path, t.Member("packages")); err != nil {
		return nil, err
	}
	return w, w.define(t)
}

// firstDocument is the first document of data, a YAML file, nil for a
// file of none, as js-yaml's load gives pnpm undefined for it, with ks
// reading its keys. ks's cursor reads data. A file with a tag pnpm's
// loader would refuse or read into no string, such as !custom, !!binary
// or !!int, anywhere in it, is refused: on a value (taggedLine, and
// keys.tagged for a !!str js-yaml drops) or on a key (keys), at the first
// line of any.
func (ks *keys) firstDocument(data []byte) (*core.Node, error) {
	tagged := 0
	docs, _, err := yaml.ParseKeyed(data, 0, func(n *core.Node, tag string, _ bool) {
		tagged = taggedLine(tagged, n, tag)
	}, ks.note, ks.tagged)
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	if len(docs) > 1 {
		return nil, core.LineError(docs[1].Line, "a second YAML document, which pnpm's loader refuses")
	}
	if line, why := ks.firstTag(tagged); line > 0 {
		return nil, core.LineError(line, "%s", why)
	}
	return docs[0], nil
}

// firstTag is the first line of the file that holds a tag the plugin
// refuses, and why, 0 for none: tagged, the first value's line taggedLine
// found, or the first key's or value's ks found, before it.
func (ks *keys) firstTag(tagged int) (int, string) {
	line, why := ks.line, ks.why
	if tagged > 0 && (line == 0 || tagged <= line) {
		return tagged, tagWhy
	}
	return line, why
}

// tagWhy is why firstDocument refuses a file with a tag.
const tagWhy = "a YAML tag the plugin does not read, such as !custom, !!binary or !!int; pnpm's loader refuses a tag it does not know, a tag of YAML's own it cannot resolve on its node, and reads !!binary, !!set, !!omap and !!pairs into no string, so remove the tag"

// taggedLine is the first line of a node refused for its tag, seen so far:
// first, or n's line when n is refused and lies before it. tag is the tag
// the file wrote on n, in yaml.v3's short form, which a verbatim
// !<tag:yaml.org,2002:seq> and a %TAG handle for YAML's domain take too.
// n is refused when the yaml reader marks it not literal, which it does to
// a node under a tag it does not know, each node below one, and a mapping
// with a key under one, or when tagRefused refuses tag on n. js-yaml,
// pnpm's loader, throws on a tag it does not know, such as !custom, and
// decodes !!binary, !!set, !!omap and !!pairs into values no catalog may
// hold; the plugin refuses all of them, wherever they are, so a mark it
// passed over cannot leave a literal where pnpm reads none.
func taggedLine(first int, n *core.Node, tag string) int {
	if (n.NotLiteral || tagRefused(n, tag)) && (first == 0 || n.Line < first) {
		return n.Line
	}
	return first
}

// tagRefused reports whether js-yaml may refuse tag, a tag of YAML's own
// the yaml reader reads, on n. js-yaml takes !!str, !!map and !!seq only on
// a node of their shape (pnpm 10 refused !!seq on a mapping and !!map on a
// string as unknown tags), and refuses an !!int, !!float, !!bool, !!null or
// !!timestamp whose text its own resolver does not read, which differs
// from yaml.v3's: it refused !!int 1_0 and !!null ”. The plugin refuses
// each of the latter wherever it is, and !!merge too, rather than copy
// js-yaml's resolvers; pnpm reads !!int 10 outside a catalog, so that
// errs on the safe side.
func tagRefused(n *core.Node, tag string) bool {
	switch tag {
	case "!!str":
		return n.Shape != core.Scalar
	case "!!map":
		return n.Shape != core.Mapping
	case "!!seq":
		return n.Shape != core.Sequence
	case "!!int", "!!float", "!!bool", "!!null", "!!timestamp", "!!merge":
		return true
	}
	return false
}

// checkPackages refuses a packages that is set and is no list of strings.
func checkPackages(file string, n *core.Node) error {
	if n == nil || n.Shape == core.Scalar && n.Type == core.TypeNull {
		return nil
	}
	if n.Shape != core.Sequence {
		return fail(file, n, "packages is %s, and pnpm reads a list of the workspace's directories", kindOf(n))
	}
	for _, it := range n.Items {
		if _, ok := str(it); !ok {
			return fail(file, it, "an item of packages is %s, and pnpm reads a string", kindOf(it))
		}
	}
	return nil
}

// define adds the catalogs of t, a workspace file's mapping, in its order.
func (w *workspace) define(t *core.Node) error {
	for i, key := range t.Keys {
		var err error
		switch key {
		case "catalog":
			err = w.catalog(defaultCatalog, t.Vals[i])
		case "catalogs":
			err = w.named(t.Vals[i])
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// named adds each catalog of n, the workspace's catalogs.
func (w *workspace) named(n *core.Node) error {
	if isNull(n) {
		return nil
	}
	if n.Shape != core.Mapping {
		return fail(w.path, n, "catalogs is %s, and pnpm reads a mapping of each catalog by its name", kindOf(n))
	}
	for i, name := range n.Keys {
		if err := w.plainKey("catalog name", n, name, n.Vals[i]); err != nil {
			return err
		}
		if isNull(n.Vals[i]) {
			// pnpm's check takes null for an object, and its read of the
			// entries then throws.
			return fail(w.path, n.Vals[i], "the catalog %s is null, which pnpm fails to read; write {} for a catalog of no package", core.Quote(name))
		}
		if err := w.catalog(name, n.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// catalog adds n, the catalog of the name given, after pnpm's checks: a
// mapping whose every range is a string, and the default catalog defined
// once. catalog: left null defines none.
func (w *workspace) catalog(name string, n *core.Node) error {
	if isNull(n) {
		return nil
	}
	if n.Shape != core.Mapping {
		return fail(w.path, n, "the catalog %s is %s, and pnpm reads a mapping of each package to its range", core.Quote(name), kindOf(n))
	}
	for i, pkg := range n.Keys {
		if err := w.plainKey("package", n, pkg, n.Vals[i]); err != nil {
			return err
		}
		if _, ok := str(n.Vals[i]); !ok {
			return fail(w.path, n.Vals[i], "the range of %s in the catalog %s is %s, and pnpm reads a string; quote it", core.Quote(pkg), core.Quote(name), kindOf(n.Vals[i]))
		}
	}
	if w.catalogs[name] != nil {
		return fail(w.path, n, "the default catalog is defined twice, under catalog and under catalogs.default, which pnpm refuses")
	}
	w.catalogs[name] = n
	w.order = append(w.order, name)
	return nil
}

// plainKey refuses key, a catalog name or a package of the mapping m, a
// catalogs or a catalog, when the file did not write it as a string
// (keys.quoted) and its text is one js-yaml, pnpm's loader, types as
// other than a string (jsTyped): it makes the key a property name with
// String(), so pnpm reads the catalog 1.10 as 1.1, 1e3 as 1000, and ~ and
// null as one key, which it refuses as a repeat. A quoted '1.10' is the
// string pnpm reads, and so is a key under a tag on its text's line, ! 1.10
// among them (keys). A key a merge key gave m, whose writing is not m's,
// is refused, on the safe side. A quoted key js-yaml would
// type is refused in a mapping with a merge key: a merged plain key of
// its text, which yaml.v3's merge drops, is another key to js-yaml, so
// pnpm read the catalogs '1.10' and 1.1 from '1.10' beside a merge of
// 1.10. val is the key's value, whose KeyLine is the key's line.
func (w *workspace) plainKey(what string, m *core.Node, key string, val *core.Node) error {
	typ := jsTyped(key)
	if typ == "" {
		return nil
	}
	line := int(val.KeyLine)
	if line == 0 {
		line = val.Line
	}
	if !w.keys.quoted(m, key) {
		return fmt.Errorf("%s:%d: the %s %s, not quoted, is %s to pnpm's YAML loader, which pnpm may read under another name; quote it", w.path, line, what, core.Quote(key), typ)
	}
	if w.keys.merges[m] {
		return fmt.Errorf("%s:%d: the %s %s is quoted in a mapping with a merge key <<, and a merged %s, not quoted, is %s to pnpm's YAML loader, which keeps it as another key where the plugin's reader drops it; write the merged keys out", w.path, line, what, core.Quote(key), key, typ)
	}
	return nil
}

// The plain scalars js-yaml 4.3.3's default schema types as a number or a
// date: its int, float and timestamp, each widened to take _ in a number,
// a sign before a leading dot and a one digit month or day, which only
// refuses more.
var (
	jsNumber    = regexp.MustCompile(`^[-+]?(0b[01_]+|0o[0-7_]+|0x[0-9a-fA-F_]+|[0-9][0-9_]*(\.[0-9_]*)?([eE][-+]?[0-9]+)?|\.[0-9_]+([eE][-+]?[0-9]+)?|\.(inf|Inf|INF|nan|NaN|NAN))$`)
	jsTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}([Tt \t]|$)`)
)

// jsTyped is what js-yaml types the plain scalar text as, "" for a string:
// null, a boolean, a number or a date. TestAKeyJSYAMLTypesIsRefused holds
// it to js-yaml 4.3.3's typing of each text it lists.
func jsTyped(text string) string {
	switch {
	case slices.Contains([]string{"", "~", "null", "Null", "NULL"}, text):
		return "null"
	case slices.Contains([]string{"true", "True", "TRUE", "false", "False", "FALSE"}, text):
		return "a boolean"
	case jsNumber.MatchString(text):
		return "a number"
	case jsTimestamp.MatchString(text):
		return "a date"
	}
	return ""
}

// isNull reports whether n is YAML's null, a setting left empty.
func isNull(n *core.Node) bool { return n.Shape == core.Scalar && n.Type == core.TypeNull }

// workspaceFile adds the package's range in each catalog of f, a
// pnpm-workspace.yaml newReading has read, with the catalog's name as the
// condition.
func (r *reading) workspaceFile(f wire.File) error {
	w := r.workspaces[path.Dir(f.Path)]
	for _, name := range w.order {
		c := w.catalogs[name]
		for i, key := range c.Keys {
			if err := r.catalogRange(w, key, c.Vals[i], "catalog "+name); err != nil {
				return err
			}
		}
	}
	return nil
}

// catalogRange adds the range n that a catalog gives the package key, as
// the package's when it is, by its key or as an alias.
func (r *reading) catalogRange(w *workspace, key string, n *core.Node, cond string) error {
	v, _ := str(n)
	text, ok := r.rangeOf(key, v)
	if !ok {
		return nil
	}
	return r.add(found{file: w.path, line: n.Line, text: written(text), notLiteral: n.NotLiteral || npmrange.NotLiteral(text), cond: cond})
}

// rangeOf is the range v, the range of the entry key, gives the package:
// v itself under the package's key, or an alias's range, npm:name@range,
// which installs the package under another key; false when the entry
// installs another package.
func (r *reading) rangeOf(key, v string) (string, bool) {
	if alias, rng, ok := npmrange.Alias(v); ok {
		return rng, alias == r.s.name
	}
	return v, key == r.s.name
}

// written is a range as a value's text: the empty range, which npm reads as
// any version, written "".
func written(rng string) string {
	if rng == "" {
		return `""`
	}
	return rng
}

// packageJSON adds the range each section of f, a package.json, gives the
// package, read as the dependency extractor reads it, and a range
// catalog: or catalog:<name> as the catalog gives it (catalogRef).
func (r *reading) packageJSON(f wire.File) error {
	t, err := jsonTree(f, r.limit)
	if err != nil {
		return err
	}
	for _, section := range npmrange.Sections {
		deps := t.Member(section)
		if deps == nil || deps.Shape != core.Mapping {
			continue
		}
		for i, key := range deps.Keys {
			if err := r.npmEntry(f.Path, key, deps.Vals[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// npmEntry adds the range n of the entry key of a package.json's section
// when the entry names the package. One that is no string is refused when
// its key is the package's, as npm refuses it, and passed over otherwise.
func (r *reading) npmEntry(file, key string, n *core.Node) error {
	v, ok := str(n)
	if !ok {
		if key == r.s.name {
			return fail(file, n, "the range of %s is %s, not a string, which npm refuses", core.Quote(key), kindOf(n))
		}
		return nil
	}
	if name, ok := catalogName(v); ok {
		return r.catalogRef(file, key, n, name)
	}
	text, ok := r.rangeOf(key, v)
	if !ok {
		return nil
	}
	return r.add(found{file: file, line: n.Line, text: written(text), notLiteral: npmrange.NotLiteral(text)})
}

// catalogName is the catalog a range catalog:<name> names, as pnpm's
// parseCatalogProtocol reads it: the text after catalog:, trimmed as
// JavaScript's trim trims, and default for none; false for a range that is
// no catalog's.
func catalogName(v string) (string, bool) {
	rest, ok := strings.CutPrefix(v, "catalog:")
	if !ok {
		return "", false
	}
	if rest = strings.TrimFunc(rest, jsSpace); rest == "" {
		rest = defaultCatalog
	}
	return rest, true
}

// jsSpace reports whether JavaScript's String.prototype.trim trims c: its
// WhiteSpace and LineTerminator (ECMA-262, 12.2 and 12.3), which differ
// from Go's unicode.IsSpace at U+0085, which JavaScript keeps, and at
// U+FEFF, which it trims.
func jsSpace(c rune) bool {
	switch c {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return 0x2000 <= c && c <= 0x200a
}

// catalogRef adds the range the catalog name gives the entry key, written
// catalog: at n in file, a package.json: at the catalog's line in its
// workspace file, with the package.json's line in the condition. A
// package.json no workspace file of the request governs, a catalog the
// workspace does not define, one that does not hold the entry, and one
// whose range pnpm refuses (usable), make the rule unknown when the key
// is the package's. pnpm refuses each, so an entry of another key cannot
// install the package and is passed over.
func (r *reading) catalogRef(file, key string, n *core.Node, name string) error {
	w := r.governing(path.Dir(file))
	c, err := r.lookUp(w, file, name, key)
	if err != nil {
		if key == r.s.name {
			return fail(file, n, "%s", err)
		}
		return nil
	}
	return r.catalogRange(w, key, c, fmt.Sprintf("catalog %s of %s:%d", name, file, n.Line))
}

// lookUp is the range node the catalog name of w gives key, or why there
// is none, for a package.json at file.
func (r *reading) lookUp(w *workspace, file, name, key string) (*core.Node, error) {
	if w == nil {
		return nil, fmt.Errorf("the range catalog:%s is read from the workspace's %s, and the entry's files hold none in %s or a directory above it; add it to files", name, workspaceName, path.Dir(file))
	}
	c := w.catalogs[name]
	if c == nil {
		return nil, fmt.Errorf("the catalog %s, which %s does not define, and pnpm refuses the range", core.Quote(name), w.path)
	}
	v := c.Field[key]
	if v == nil {
		return nil, fmt.Errorf("the catalog %s of %s holds no %s, and pnpm refuses the range", core.Quote(name), w.path, core.Quote(key))
	}
	if err := usable(v.Text); err != nil {
		return nil, fmt.Errorf("the catalog %s of %s gives %s %s, %w", core.Quote(name), w.path, core.Quote(key), core.Quote(v.Text), err)
	}
	return v, nil
}

// usable is why pnpm's resolveFromCatalog refuses a catalog's range v, nil
// when it takes it: a range that names a catalog again, or whose protocol,
// the text before its first :, is workspace, link or file.
func usable(v string) error {
	if _, ok := catalogName(v); ok {
		return errors.New("a catalog range, which pnpm refuses in a catalog")
	}
	switch protocol, _, _ := strings.Cut(v, ":"); protocol {
	case "workspace", "link", "file":
		return fmt.Errorf("a range of the %s protocol, which pnpm refuses in a catalog", protocol)
	}
	return nil
}
