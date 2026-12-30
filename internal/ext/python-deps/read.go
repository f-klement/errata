package pythondeps

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/toml"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// reader is one row of the table: a file's base name, the tool whose file
// it is, for a message, and how the kind reads it.
type reader struct {
	base, tool string
	read       func(rd *reading, data []byte) error
}

// readers is every file the kind reads, by its base name. docs/reference.md
// has the same table, in prose.
var readers = []reader{
	{"Pipfile", "Pipenv", readPipfile},
	{"Pipfile.lock", "Pipenv", readPipfileLock},
	{"environment.yml", "conda", readEnvironment},
	{"environment.yaml", "conda", readEnvironment},
	{"pixi.toml", "pixi", readPixi},
	{"pixi.lock", "pixi", readPixiLock},
	{"pdm.lock", "PDM", readPDMLock},
	{"setup.cfg", "setuptools", readSetupCfg},
}

// readerOf is the row of the file named name, nil for none.
func readerOf(name string) *reader {
	base := path.Base(name)
	for i := range readers {
		if readers[i].base == base {
			return &readers[i]
		}
	}
	return nil
}

// knownNames lists the base names the kind reads, for a message.
func knownNames() string {
	names := make([]string, len(readers))
	for i, r := range readers {
		names[i] = r.base
	}
	return strings.Join(names, ", ")
}

// read returns the package's values in files, each file's in the order of
// their lines. maxBytes bounds the nodes a parse may build.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	var out []wire.Value
	for _, f := range files {
		r := readerOf(f.Path)
		if r == nil {
			return nil, fmt.Errorf("%s: python-deps reads %s, and the file is none of them", f.Path, knownNames())
		}
		if err := checkBytes(f.Data); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		rd := reading{s: s, r: r, file: f.Path, maxBytes: maxBytes}
		if err := r.read(&rd, f.Data); err != nil {
			if errors.Is(err, core.ErrTooDense) {
				return nil, err
			}
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		slices.SortStableFunc(rd.out, func(a, b wire.Value) int { return a.Line - b.Line })
		out = append(out, rd.out...)
	}
	return out, nil
}

// checkBytes refuses a file whose lines errata and the tool could count
// apart, or whose text a reply cannot carry: one that is not UTF-8, which
// a reply's JSON string would change and TOML, JSON and YAML refuse, one
// that holds a NUL, and one that holds a CR that ends no CRLF, which errata
// counts as a line end and TOML and JSON do not.
func checkBytes(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("the file is not UTF-8")
	}
	for i, c := range data {
		switch {
		case c == 0:
			return core.LineError(lineend.Line(data, i), "the file holds a NUL byte")
		case c == '\r' && (i+1 == len(data) || data[i+1] != '\n'):
			return core.LineError(lineend.Line(data, i), "the file holds a CR that ends no CRLF, which errata counts as a line end and the tool may not")
		}
	}
	return nil
}

// nothing says why no file gave a value: none names the package.
func (s spec) nothing(files []wire.File) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Path
	}
	return fmt.Sprintf("no file names the package %s; read %s", s.name, strings.Join(names, ", "))
}

// reading is one file being read: the spec, the file's row and path, the
// bound on its parse, and the values found so far.
type reading struct {
	s        spec
	r        *reader
	file     string
	maxBytes int64
	out      []wire.Value
}

// found is one value a reader found: its text and line, whether the file
// only leaves it open or computes it, and what must hold for it to apply,
// "" for nothing.
type found struct {
	text       string
	line       int
	notLiteral bool
	condition  string
}

// add keeps f, refusing a text no version holds (core.CheckVersion).
func (rd *reading) add(f found) error {
	if err := core.CheckVersion(f.line, f.text); err != nil {
		return err
	}
	text := f.text
	if !f.notLiteral {
		text = writtenOut(text)
	}
	v := wire.Value{Text: &text, File: rd.file, Line: f.line, NotLiteral: f.notLiteral}
	if f.condition != "" {
		c := f.condition
		v.Condition = &c
	}
	rd.out = append(rd.out, v)
	return nil
}

// shortVersion is a version of one or two numbers, with a local version
// after a + or none, and shortClause such a version after <= or >, in a
// clause of a range with the blanks around it.
var (
	shortVersion = regexp.MustCompile(`^((?:[0-9]+!)?[0-9]+(?:\.[0-9]+)?)(\+[0-9A-Za-z.]+)?$`)
	shortClause  = regexp.MustCompile(`^(\s*(?:<=|>)\s*)([0-9]+(?:\.[0-9]+)?)(\s*)$`)
)

// writtenOut is text, a literal version or range, written so that
// errata's semver reads it as the file's tool does. PEP 440, PDM, pipenv
// and conda compare 1.26 as 1.26.0 (measured with packaging 26.2 and conda
// 26.9.4: 1.26 satisfies neither >=1.26.1 nor ==1.26.1, and 1.26.3 does
// not satisfy <=1.26), where errata reads a version of one or two numbers
// as every release it starts, and <=1.26 and >1.26 at that precision when
// a rule sets no syntax. So a version of one or two numbers is written out
// to three, alone or after <= or >; ==, !=, >=, < and ~= read alike either
// way, and a .* stays as it is.
func writtenOut(text string) string {
	if m := shortVersion.FindStringSubmatch(text); m != nil {
		return threeNumbers(m[1]) + m[2]
	}
	clauses := strings.Split(text, ",")
	for i, c := range clauses {
		if m := shortClause.FindStringSubmatch(c); m != nil {
			clauses[i] = m[1] + threeNumbers(m[2]) + m[3]
		}
	}
	return strings.Join(clauses, ",")
}

// threeNumbers is v, a version of one or two numbers, with zeros added up
// to three.
func threeNumbers(v string) string {
	for strings.Count(v, ".") < 2 {
		v += ".0"
	}
	return v
}

// tree is the file's one mapping, read by parse after the node limit of
// format, as the dependency kind reads its manifests.
func (rd *reading) tree(data []byte, format *core.Format, parse func([]byte) (*core.Node, error)) (*core.Node, error) {
	t, err := core.Source{File: rd.file, Limit: rd.maxBytes}.ParseManifest(data, rd.r.base, format, parse, false)
	if err != nil {
		return nil, err
	}
	if t == nil || t.Shape != core.Mapping {
		return nil, core.LineError(1, "the file is no mapping of keys, as %s reads a %s", rd.r.tool, rd.r.base)
	}
	return t, nil
}

// tomlTree is a TOML file's table.
func (rd *reading) tomlTree(data []byte) (*core.Node, error) {
	return rd.tree(data, core.TOMLFormat, toml.Parse)
}

// jsonTree is a JSON file's object.
func (rd *reading) jsonTree(data []byte) (*core.Node, error) {
	return rd.tree(data, core.JSONFormat, json.Parse)
}

// yamlTree is a YAML file's one document, a mapping.
func (rd *reading) yamlTree(data []byte) (*core.Node, error) {
	return rd.tree(data, core.YAMLFormat, func(data []byte) (*core.Node, error) {
		docs, err := yaml.Parse(data)
		switch {
		case err != nil:
			return nil, err
		case len(docs) != 1:
			return nil, fmt.Errorf("the file holds %d YAML documents, and %s reads one", len(docs), rd.r.tool)
		}
		return docs[0], nil
	})
}

// section is the mapping under key in t, nil when t has none, or the
// refusal of one that is not a mapping, which the tool refuses too.
func section(t *core.Node, key string) (*core.Node, error) {
	n := t.Member(key)
	if n == nil || n.Shape == core.Mapping {
		return n, nil
	}
	return nil, core.LineError(n.Line, "%s is %s, not a table, which the tool refuses", key, shapeOf(n))
}

// str is n's text when n is a string, or the refusal of one that is not.
// what names n for the message.
func str(n *core.Node, what string) (string, error) {
	if !isString(n) {
		return "", core.LineError(n.Line, "%s is %s, not a string, which the tool refuses", what, shapeOf(n))
	}
	return n.Text, nil
}

// listOf is the items of the list under key in t, none when t has no such
// key, or the refusal of one that is not a list, a layout the kind does not
// know.
func listOf(t *core.Node, key string) ([]*core.Node, error) {
	n := t.Member(key)
	switch {
	case n == nil:
		return nil, nil
	case n.Shape != core.Sequence:
		return nil, core.LineError(n.Line, "%s is %s, not a list, a layout the plugin does not know", key, shapeOf(n))
	}
	return n.Items, nil
}

// isString reports whether n is a string, which a date or a time of TOML
// is not.
func isString(n *core.Node) bool {
	return n.Shape == core.Scalar && n.Type == core.TypeString && n.Form != core.FormDateTime
}

// shapeOf names what n is, for a message.
func shapeOf(n *core.Node) string {
	switch {
	case n.Shape == core.Mapping:
		return "a table"
	case n.Shape == core.Sequence:
		return "a list"
	case n.Type == core.TypeNumber:
		return "a number"
	case n.Type == core.TypeBool:
		return "a boolean"
	case n.Form == core.FormDateTime:
		return "a date or a time"
	case n.Type == core.TypeString:
		return "a string"
	default:
		return "null"
	}
}

// eachEntry calls entry with the value of each key of the tables names of
// t that names the package, and the table's name. A table that is not one
// the tool refuses.
func eachEntry(rd *reading, t *core.Node, names []string, entry func(v *core.Node, table string) error) error {
	for _, name := range names {
		sect, err := section(t, name)
		if err != nil {
			return err
		}
		if sect == nil {
			continue
		}
		for i, key := range sect.Keys {
			if !rd.s.is(key) {
				continue
			}
			if err := entry(sect.Vals[i], name); err != nil {
				return err
			}
		}
	}
	return nil
}

// location adds the value of the first of keys the table v holds, a
// location such as a git URL or a path, which names no version and is not
// literal, and reports whether it did.
func location(rd *reading, v *core.Node, keys []string) (bool, error) {
	for _, k := range keys {
		if loc := v.Member(k); loc != nil {
			s, err := str(loc, k)
			if err != nil {
				return true, err
			}
			return true, rd.add(found{text: s, line: loc.Line, notLiteral: true})
		}
	}
	return false, nil
}

// pep440Operator matches a version specifier that starts with one of PEP
// 440's operators, with the blanks after it; pipenv's COMPARE_OP (distlib's
// util.py) is this pattern.
var pep440Operator = regexp.MustCompile(`^(<=?|>=?|={2,3}|[~!]=)\s*`)
