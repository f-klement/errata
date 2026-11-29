package cfn

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// readOverrides is the parameter values files set, by the parameter's
// name: each a file of the CLI's JSON list or a samconfig.toml read in the
// environment env. A parameter two of them set is refused, since which
// wins is the deploy's to say.
func readOverrides(files []wire.File, env string, maxBytes int64) (map[string]override, error) {
	out := map[string]override{}
	for _, f := range files {
		set, err := readParamFile(f, env, maxBytes)
		if err != nil {
			return nil, err
		}
		for _, p := range set {
			if prev, ok := out[p.name]; ok {
				return nil, fmt.Errorf("%s:%d: sets the parameter %s, which %s sets too; name one parameter file for each", f.Path, p.line, strconv.Quote(p.name), prev.file)
			}
			out[p.name] = p.override
		}
	}
	return out, nil
}

// setParam is one parameter a parameter file sets, at line.
type setParam struct {
	name string
	line int
	override
}

// readParamFile is the parameters f sets, by its extension.
func readParamFile(f wire.File, env string, maxBytes int64) ([]setParam, error) {
	switch path.Ext(f.Path) {
	case ".json":
		return cliParams(f, maxBytes)
	case ".toml":
		return samconfigParams(f, env, maxBytes)
	}
	return nil, fmt.Errorf("%s: a parameter file is the CLI's JSON list, ending .json, or a samconfig.toml, ending .toml", f.Path)
}

// cliKeys are the keys an item of the CLI's list may hold.
var cliKeys = map[string]bool{"ParameterKey": true, "ParameterValue": true, "UsePreviousValue": true, "ResolvedValue": true}

// cliParams reads the list aws cloudformation deploy and create-stack take
// with --parameters file://: [{"ParameterKey": ..., "ParameterValue": ...}].
func cliParams(f wire.File, maxBytes int64) ([]setParam, error) {
	if !utf8.Valid(f.Data) || !json.Valid(f.Data) {
		return nil, fmt.Errorf("%s: is not JSON in UTF-8, which the CLI's parameter list is", f.Path)
	}
	root, err := parseJSON(f.Path, f.Data, maxBytes, lines{lineend.Starts(f.Data)})
	if err != nil {
		return nil, err
	}
	if root.kind != sequenceNode {
		return nil, fmt.Errorf("%s:%d: is no list; the CLI's parameter file is a list of {\"ParameterKey\": ..., \"ParameterValue\": ...}", f.Path, root.line)
	}
	out := make([]setParam, 0, len(root.vals))
	for _, item := range root.vals {
		p, err := cliParam(f.Path, item)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// cliParam reads one item of the CLI's list in file: a ParameterKey with a
// ParameterValue, or with UsePreviousValue true.
func cliParam(file string, item *node) (setParam, error) {
	if err := checkCLIItem(file, item); err != nil {
		return setParam{}, err
	}
	key, value, previous := field(item, "ParameterKey"), field(item, "ParameterValue"), field(item, "UsePreviousValue")
	if !isString(key) {
		return setParam{}, fmt.Errorf("%s:%d: an item has no ParameterKey string", file, item.line)
	}
	if previous != nil && previous.plain && previous.text == "true" {
		return setParam{name: key.text, line: previous.line, override: override{file: file, previous: true}}, nil
	}
	if !isString(value) {
		return setParam{}, fmt.Errorf("%s:%d: the parameter %s has no ParameterValue string, nor UsePreviousValue true", file, item.line, strconv.Quote(key.text))
	}
	return setParam{name: key.text, line: value.line, override: override{n: value, file: file}}, nil
}

// isString reports whether n is a JSON string.
func isString(n *node) bool { return n != nil && n.kind == scalarNode && !n.plain }

// checkCLIItem refuses an item of the CLI's list in file that is no
// object, or holds a key the CLI does not read.
func checkCLIItem(file string, item *node) error {
	if item.kind != mappingNode {
		return fmt.Errorf("%s:%d: an item of the list is no object", file, item.line)
	}
	for _, k := range item.keys {
		if !cliKeys[k.text] {
			return fmt.Errorf("%s:%d: the key %s is none of ParameterKey, ParameterValue, UsePreviousValue and ResolvedValue", file, k.line, strconv.Quote(k.text))
		}
	}
	return nil
}

// overrideToken is one Key=Value of parameter_overrides, in the one form
// errata reads: a key of letters and digits, and a value either in double
// quotes with no quote or backslash in it, or without either quote, a
// space, a comma or a backslash. SAM reads other forms too, with escapes
// and a ParameterKey=...,ParameterValue=... form of its own, which errata
// refuses rather than guess.
var overrideToken = regexp.MustCompile(`^([A-Za-z0-9]+)=("([^"\\]*)"|([^ "',\\]+))`)

// samconfigParams reads the parameter_overrides samconfig.toml sets for
// sam deploy in env: in [env.deploy.parameters], or else in
// [env.global.parameters], as sam reads it.
func samconfigParams(f wire.File, env string, maxBytes int64) ([]setParam, error) {
	if err := tomlNodes.check(f.Path, f.Data, maxBytes); err != nil {
		return nil, err
	}
	t := &samconfig{file: f.Path, env: env, data: f.Data, l: lines{lineend.Starts(f.Data)}, seen: map[string]bool{}, found: map[string][]setParam{}}
	if err := t.parse(); err != nil {
		return nil, err
	}
	for _, cmd := range []string{"deploy", "global"} {
		if set, ok := t.found[tomlPath(env, cmd, "parameters", "parameter_overrides")]; ok {
			return set, nil
		}
	}
	return nil, nil
}

// samconfig is a samconfig.toml being read: the tables and keys it has
// defined so far, each by its path, and the parameters each
// parameter_overrides errata may read sets, by its path. They are read as
// the parser meets them, since it reuses a node once it moves on.
type samconfig struct {
	file  string
	env   string
	data  []byte
	l     lines
	seen  map[string]bool
	found map[string][]setParam
}

// tomlPath is the path of keys as one string, each key quoted.
func tomlPath(keys ...string) string {
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(strconv.Quote(k) + ".")
	}
	return b.String()
}

// parse reads every expression of the file, refusing a table or key it
// defines twice.
func (t *samconfig) parse() error {
	var p unstable.Parser
	p.Reset(t.data)
	table := ""
	for p.NextExpression() {
		e := p.Expression()
		var err error
		switch e.Kind {
		case unstable.Table, unstable.ArrayTable:
			table, err = t.header(e)
		case unstable.KeyValue:
			err = t.keyValue(table, e)
		default: // a comment; an expression is a table header or a key and its value
		}
		if err != nil {
			return err
		}
	}
	if err := p.Error(); err != nil {
		return fmt.Errorf("%s: %w", t.file, err)
	}
	return nil
}

// lineOf is the line of n, which is a key or a scalar of the file.
func (t *samconfig) lineOf(n *unstable.Node) int { return t.l.lineAt(int(n.Raw.Offset)) }

// keysOf is the path of the keys it walks, and the line of the first.
func (t *samconfig) keysOf(it unstable.Iterator) (string, int) {
	var keys []string
	line := 0
	for it.Next() {
		if line == 0 {
			line = t.lineOf(it.Node())
		}
		keys = append(keys, string(it.Node().Data))
	}
	return tomlPath(keys...), line
}

// header opens the table e names, refusing one opened before.
func (t *samconfig) header(e *unstable.Node) (string, error) {
	name, line := t.keysOf(e.Key())
	if t.seen[name] && e.Kind == unstable.Table {
		return "", fmt.Errorf("%s:%d: the table %s is defined twice", t.file, line, name)
	}
	t.seen[name] = true
	if e.Kind == unstable.ArrayTable && t.covers(name, true) {
		return "", fmt.Errorf("%s:%d: %s is an array of tables, where errata reads parameter_overrides from a table", t.file, line, name)
	}
	return name, nil
}

// read reports whether path is that of a parameter_overrides errata
// reads: its deploy command's or its global one's.
func (t *samconfig) read(path string) bool {
	return path == tomlPath(t.env, "deploy", "parameters", "parameter_overrides") || path == tomlPath(t.env, "global", "parameters", "parameter_overrides")
}

// covers reports whether the table or key of path may hold the
// parameter_overrides errata reads: a table above it, or the table that
// holds it when self is set.
func (t *samconfig) covers(path string, self bool) bool {
	for _, cmd := range []string{"deploy", "global"} {
		table := tomlPath(t.env, cmd, "parameters")
		if strings.HasPrefix(table, path) && (self || len(path) < len(table)) {
			return true
		}
	}
	return false
}

// keyValue records the key e sets in table, refusing one set before, and
// an inline table that may set parameter_overrides where errata does not
// look for it.
func (t *samconfig) keyValue(table string, e *unstable.Node) error {
	name, line := t.keysOf(e.Key())
	full := table + name
	if t.seen[full] {
		return fmt.Errorf("%s:%d: the key %s is set twice", t.file, line, full)
	}
	t.seen[full] = true
	if t.read(full) {
		set, err := t.overrides(e.Value())
		if err != nil {
			return err
		}
		t.found[full] = set
	}
	if e.Value().Kind == unstable.InlineTable && t.covers(full, true) {
		return fmt.Errorf("%s:%d: %s is an inline table; write its keys under a [table] header, where errata reads parameter_overrides", t.file, line, full)
	}
	return nil
}

// overrides reads the tokens of parameter_overrides v: a string, or a list
// of strings, each of Key=Value tokens between spaces.
func (t *samconfig) overrides(v *unstable.Node) ([]setParam, error) {
	if v.Kind == unstable.String {
		return t.tokens(v)
	}
	if v.Kind != unstable.Array {
		return nil, fmt.Errorf("%s: parameter_overrides is no string nor list of strings", t.file)
	}
	var out []setParam
	for it := v.Children(); it.Next(); {
		item := it.Node()
		if item.Kind != unstable.String {
			return nil, fmt.Errorf("%s:%d: an item of parameter_overrides is no string", t.file, t.lineOf(item))
		}
		set, err := t.tokens(item)
		if err != nil {
			return nil, err
		}
		out = append(out, set...)
	}
	return out, nil
}

// tokens reads the Key=Value tokens of the string s, on one line.
func (t *samconfig) tokens(s *unstable.Node) ([]setParam, error) {
	line := t.lineOf(s)
	if raw := t.data[s.Raw.Offset:]; strings.HasPrefix(string(raw[:min(3, len(raw))]), `"""`) || strings.HasPrefix(string(raw[:min(3, len(raw))]), `'''`) {
		return nil, fmt.Errorf("%s:%d: parameter_overrides is a string of many lines; write it on one line, or as a list of strings", t.file, line)
	}
	var out []setParam
	for rest := strings.TrimLeft(string(s.Data), " "); rest != ""; rest = strings.TrimLeft(rest, " ") {
		p, n, err := t.token(rest, line)
		if err != nil {
			return nil, err
		}
		out, rest = append(out, p), rest[n:]
	}
	return out, nil
}

// token reads the token at the start of text, and how many bytes it takes.
func (t *samconfig) token(text string, line int) (setParam, int, error) {
	m := overrideToken.FindStringSubmatch(text)
	if m == nil || len(m[0]) < len(text) && text[len(m[0])] != ' ' {
		return setParam{}, 0, fmt.Errorf("%s:%d: parameter_overrides holds %s, which is not Key=Value or Key=\"Value\" with a key of letters and digits; errata reads no other form", t.file, line, strconv.Quote(text))
	}
	if m[1] == "ParameterKey" || m[1] == "ParameterValue" {
		return setParam{}, 0, errors.New(t.file + ":" + strconv.Itoa(line) + ": parameter_overrides is written as ParameterKey=...,ParameterValue=..., a form errata does not read; write Key=Value")
	}
	value := m[3] + m[4]
	return setParam{name: m[1], line: line, override: override{n: &node{text: value, line: line}, file: t.file}}, len(m[0]), nil
}
