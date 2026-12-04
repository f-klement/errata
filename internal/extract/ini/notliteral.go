package ini

import (
	"bytes"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
)

// The values each dialect's tool computes, which errata returns as written
// and marks not literal (iniDialect.notLiteral). A rule never compares such
// a value as text: it is unknown, or skip_not_literal leaves it out. What
// errata itself reads as the tool does (a php string's quotes, an ansible
// string's escapes, tox's comments and joined lines) is literal.

// computedEntry is the test of the dialects whose readers mark what their
// tool computes as they read it: php, and ansible but for its names.
func computedEntry(string) func(*core.Entry) bool {
	return func(e *core.Entry) bool { return e.Computed }
}

// ansibleNotLiteral is what ansible computes: a variable whose literal
// Python writes otherwise (pyValue), or a Jinja2 template, which ansible
// renders when it uses the variable, and a host with a range or a port
// parse_address takes off (portTaken), which ansible reads as the hosts the
// range expands to, without the port (web[01:03] is web01 to web03,
// db1:2222 is db1); readAnsible marks such a host. A group a children
// section names is returned as written.
func ansibleNotLiteral(string) func(*core.Entry) bool {
	return func(e *core.Entry) bool {
		if e.Kind == core.EntryName {
			return e.Host != nil && e.Computed
		}
		return e.Computed || core.HasJinja(e.Value)
	}
}

// toxNotLiteral is a tox value tox computes, by the one rule tox.ini and
// setup.cfg's tox sections share (toxChanges): the tox dialect returns
// process_raw's text, so only factors (toxProcess marks them) and
// substitutions are left to differ. In a [coverage:*] section, which
// coverage.py reads from tox.ini, coverage's rule holds instead.
func toxNotLiteral(string) func(*core.Entry) bool {
	return func(e *core.Entry) bool {
		if coverageSection(e.Section) {
			return coverageEntryChanges(e)
		}
		return e.Computed || toxSubstitutes(e.Value)
	}
}

// toxChanges reports whether tox's reading of v, a value as configparser
// returns it, differs from v: process_raw drops comments and joins the
// lines a \ ends (toxProcess), keeps a line with a factor condition only
// for the environments its factors select, and replace substitutes. The
// plain dialect returns v, which setup.cfg's [tox:tox] and [testenv*]
// hold.
func toxChanges(v []byte) bool {
	processed, factors := toxProcess(nil, v)
	return factors || !bytes.Equal(processed, v) || toxSubstitutes(processed)
}

// toxSubstitutes reports whether tox's replace pass changes v, as
// tox.config.loader.replacer parses it: a { with a } after it is a
// substitution ({posargs}, {env:X}, {[base]deps}; one tox cannot resolve
// stays as written, which errata cannot tell), [] is {posargs}, and a \
// before : { } [ or ] is dropped. A \\ is kept.
func toxSubstitutes(v []byte) bool {
	if bytes.Contains(v, []byte("[]")) {
		return true
	}
	if i := bytes.IndexByte(v, '{'); i >= 0 && bytes.IndexByte(v[i+1:], '}') >= 0 {
		return true
	}
	for i := 0; i+1 < len(v); i++ {
		if v[i] != '\\' {
			continue
		}
		switch v[i+1] {
		case '\\':
			i++
		case ':', '{', '}', '[', ']':
			return true
		}
	}
	return false
}

// toxFactorLine reports whether tox reads line as a factor condition
// (expand_factors): a : followed by white space or the end of the line, and
// before it factors find_factor_groups takes, such as py311, !pypy or
// {py311,py312}-django. tox keeps such a line only for the environments
// its factors select.
func toxFactorLine(line []byte) bool {
	at := -1
	for i := range line {
		if line[i] != ':' {
			continue
		}
		if i+1 == len(line) {
			at = i
			break
		}
		if r, _ := utf8.DecodeRune(line[i+1:]); unicode.IsSpace(r) {
			at = i
			break
		}
	}
	return at >= 0 && toxFactors(strings.TrimSpace(string(line[:at])))
}

// toxFactors reports whether find_factor_groups takes s: groups split at
// commas outside braces, each of text and {a,b} brace groups, every
// alternative and every text stripped of white space at its ends, made of
// factors of word characters, ., * and ?, joined by -, each with a ! before
// it or not. An empty s holds no factor, which tox also takes.
func toxFactors(s string) bool {
	for len(s) > 0 {
		open := strings.IndexByte(s, '{')
		comma := strings.IndexByte(s, ',')
		switch {
		case braceFirst(open, comma):
			var ok bool
			if s, ok = toxBraceGroup(s, open); !ok {
				return false
			}
		case comma >= 0:
			if !toxPart(s[:comma]) {
				return false
			}
			s = s[comma+1:]
		default:
			return toxPart(s)
		}
	}
	return true
}

// braceFirst reports whether a { at open comes before the comma at comma,
// either one -1 for none.
func braceFirst(open, comma int) bool {
	return open >= 0 && (comma < 0 || open < comma)
}

// toxBraceGroup reads the text before the { at open and the brace group
// that starts there, and returns what follows the group. It reports false
// for text tox's factor pattern refuses.
func toxBraceGroup(s string, open int) (string, bool) {
	if !toxPart(s[:open]) {
		return "", false
	}
	end := strings.IndexByte(s[open:], '}')
	if end <= 1 {
		return "", false // { with no }, or {}: text tox's factor pattern refuses
	}
	for _, alt := range strings.Split(s[open+1:open+end], ",") {
		if !toxPart(alt) {
			return "", false
		}
	}
	return s[open+end+1:], true
}

// toxPart reports whether t, stripped of white space at its ends, is
// factors joined by -, each with a ! before it or not.
func toxPart(t string) bool {
	t = strings.TrimSpace(t)
	start := true // at the start of a factor, where a ! may stand
	for _, r := range t {
		switch {
		case r == '-':
			start = true
			continue
		case r == '!' && start:
		case isToxFactorRune(r):
		default:
			return false
		}
		start = false
	}
	return true
}

// isToxFactorRune reports whether r can be in a factor: a word character,
// ., * or ?.
func isToxFactorRune(r rune) bool {
	return r == '.' || r == '*' || r == '?' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// plainNotLiteral is a value of a plain file that a tool reading the file
// changes. errata models each tool's transform, and a value is not literal
// exactly when the transform's output differs from the text errata
// returns:
//
//   - setup.cfg: setuptools reads every value with configparser's
//     interpolation, which changes every value with a % (%(name)s is
//     another key's value, %% is %, and any other % is an error), and an
//     attr: or a file: directive, read from the package or a file;
//   - mypy, in [mypy*] of setup.cfg, mypy.ini and .mypy.ini: its path
//     options, expanded with expanduser and expandvars (mypyChanges);
//   - coverage.py, in [coverage:*] of setup.cfg and in .coveragerc:
//     substitute_variables (coverageChanges), and expanduser on its file
//     options (coverageHome);
//   - tox, in [tox:tox] and [testenv*] of setup.cfg: process_raw, factors
//     and substitutions, as in tox.ini (toxChanges).
//
// Another plain file, such as pytest.ini or .flake8, is read as written:
// errata models no transform of its tool.
func plainNotLiteral(file string) func(*core.Entry) bool {
	switch _, base := core.FileParts(file); base {
	case "setup.cfg":
		return setupCfgChanges
	case "mypy.ini", ".mypy.ini":
		return func(e *core.Entry) bool { return mypySection(e.Section) && mypyChanges(e.Key, e.Value) }
	case ".coveragerc":
		return coverageEntryChanges
	}
	return nil
}

// setupCfgChanges is plainNotLiteral of an entry of setup.cfg.
func setupCfgChanges(e *core.Entry) bool {
	switch v := e.Value; {
	case bytes.IndexByte(v, '%') >= 0 || bytes.HasPrefix(v, []byte("attr:")) || bytes.HasPrefix(v, []byte("file:")):
		return true
	case mypySection(e.Section):
		return mypyChanges(e.Key, v)
	case coverageSection(e.Section):
		return coverageEntryChanges(e)
	case toxSection(e.Section):
		return toxChanges(v)
	}
	return false
}

// mypyPaths are the options mypy expands as paths (config_parser's
// expand_path, os.path.expandvars(os.path.expanduser(path))), and how mypy
// splits each into entries: mypy_path at , and :, files at , alone, whose
// entries it also globs.
var mypyPaths = map[string]string{
	"mypy_path": ",:", "files": ",",
	"cache_dir": "", "custom_typeshed_dir": "", "python_executable": "", "junit_xml": "", "quickstart_file": "",
}

// mypyChanges reports whether mypy's expansion changes the value of key:
// a ~ that starts the path, or an entry of a list, which expanduser
// replaces, a $name or ${name}, which expandvars replaces when the
// environment holds it (errata cannot know the environment, so a reference
// counts as a change), and in files a *, ? or [, which glob expands
// (split_and_match_files_list). mypy reads any other option as written.
// Keys are compared as configparser and mypy compare them, in lower case
// and with - as _.
func mypyChanges(key, v []byte) bool {
	name := strings.ReplaceAll(strings.ToLower(string(key)), "-", "_")
	seps, ok := mypyPaths[name]
	switch {
	case !ok:
		return false
	case hasPosixVar(v):
		return true
	}
	for _, entry := range bytes.FieldsFunc(v, func(r rune) bool { return strings.ContainsRune(seps, r) }) {
		entry = bytes.TrimSpace(entry)
		if bytes.HasPrefix(entry, []byte("~")) || name == "files" && bytes.ContainsAny(entry, "*?[") {
			return true
		}
	}
	return false
}

// hasPosixVar reports whether posixpath.expandvars finds a variable in v:
// a $ and ASCII word characters, or ${, anything and }.
func hasPosixVar(v []byte) bool {
	for i := range v {
		if v[i] != '$' || i+1 == len(v) {
			continue
		}
		switch c := v[i+1]; {
		case c == '_' || isAlpha(c) || isDigit(c):
			return true
		case c == '{' && bytes.IndexByte(v[i+2:], '}') >= 0:
			return true
		}
	}
	return false
}

// coverageChanges reports whether coverage.py's substitute_variables
// changes v: it replaces each match of
//
//	\$(?:(?P<dollar>\$)|(?P<word1>\w+)|\{(?P<word2>\w+)(?:(?P<strict>\?)|-(?P<defval>[^}]*))?})
//
// that is $$, a $ and a word, and ${word}, ${word?} or ${word-default}. A $
// before anything else, as in raise NotImplementedError$ or $ 5, and a ${
// the pattern does not close, as ${ x } or ${x, stay as written.
func coverageChanges(v []byte) bool {
	for i := range v {
		if v[i] != '$' || i+1 == len(v) {
			continue
		}
		if r, _ := utf8.DecodeRune(v[i+1:]); r == '$' || pyWordRune(r) {
			return true
		}
		if v[i+1] == '{' && coverageBraces(v[i+2:]) {
			return true
		}
	}
	return false
}

// coverageEntryChanges reports whether coverage.py reads e otherwise than
// written: substitute_variables changes its value (coverageChanges), or
// expanduser does (coverageHome).
func coverageEntryChanges(e *core.Entry) bool {
	return coverageChanges(e.Value) || coverageHome(e.Section, e.Key, e.Value)
}

// coverageFiles are the options coverage.py reads as file paths, the
// "file" options of CONFIG_FILE_OPTIONS (config.py:420-475 in 7.17.5),
// which getfile runs through process_file_value, os.path.expanduser.
var coverageFiles = map[string]bool{
	"run:data_file": true, "run:debug_file": true, "html:directory": true,
	"xml:output": true, "json:output": true, "lcov:output": true,
}

// coverageHome reports whether expanduser changes the value v of key in
// section ([run] or [coverage:run]): a file option, or an entry of a
// [paths] list (getlist's, split at line ends and commas), that starts
// with ~. errata cannot know the home directory, so a ~ that names no user
// counts as a change too.
func coverageHome(section, key, v []byte) bool {
	s := strings.TrimPrefix(string(section), "coverage:")
	switch {
	case coverageFiles[s+":"+strings.ToLower(string(key))]:
		return bytes.HasPrefix(bytes.TrimSpace(v), []byte("~"))
	case s != "paths":
		return false
	}
	for _, entry := range bytes.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' }) {
		if bytes.HasPrefix(bytes.TrimSpace(entry), []byte("~")) {
			return true
		}
	}
	return false
}

// coverageBraces reports whether v, the text after a ${, matches the rest
// of coverage's braced form: a word, then }, ?} or - and a }.
func coverageBraces(v []byte) bool {
	n := bytes.IndexFunc(v, func(r rune) bool { return !pyWordRune(r) })
	if n < 0 {
		return false // a word and no }
	}
	switch rest := v[n:]; {
	case n == 0:
		return false
	case rest[0] == '}':
		return true
	case rest[0] == '?':
		return len(rest) > 1 && rest[1] == '}'
	case rest[0] == '-':
		return bytes.IndexByte(rest, '}') >= 0
	}
	return false
}

// pyWordRune is a character of Python's \w in a str pattern: _, a letter,
// or a number of any kind, ² too.
func pyWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// mypySection is a section mypy reads: [mypy], and [mypy-pattern] for
// modules.
func mypySection(s []byte) bool {
	return string(s) == "mypy" || bytes.HasPrefix(s, []byte("mypy-"))
}

// coverageSection is a section coverage.py reads from setup.cfg or tox.ini.
func coverageSection(s []byte) bool { return bytes.HasPrefix(s, []byte("coverage:")) }

// toxSection is a section tox reads from setup.cfg: [tox:tox], and
// [testenv] and [testenv:name].
func toxSection(s []byte) bool {
	return string(s) == "tox:tox" || string(s) == "testenv" || bytes.HasPrefix(s, []byte("testenv:"))
}

// pyComputed reports whether ansible's value for lit, a Python literal
// other than a string, written alone, differs from its text as Python
// writes it (str of the value): a number written otherwise (0x10, 1_000,
// +5, 1.50, 1e3, 2.0j, and 1+2j, which is (1+2j)), a list or a dict
// written otherwise than repr writes it (reprReader), a tuple, which
// ansible holds as a list, and a set. True,
// False, None, a decimal integer, a float and an imaginary number written
// as Python writes them are literal, and so is ..., which ansible turns
// back into the text "...", as it turns a complex number into its str.
func pyComputed(lit []byte) bool {
	t := string(lit)
	if computed, decided := pyFormComputed(t); decided {
		return computed
	}
	neg := t[0] == '-'
	if neg {
		rest := t[1:]
		if blankAfterSign(rest) {
			return true // blanks after the sign go
		}
		t = rest
	}
	return numberComputed(t, neg)
}

// pyFormComputed is pyComputed of t where its form decides it: a word, ...,
// a set, a container or a tuple. decided is false for a number.
func pyFormComputed(t string) (computed, decided bool) {
	switch t {
	case "True", "False", "None", "...":
		return false, true
	}
	switch {
	case t == "" || strings.HasPrefix(t, "set"):
		return true, true
	case strings.ContainsAny(t[:1], "[{"):
		r := &reprReader{s: t}
		return !r.value() || r.i != len(t), true
	case t[0] == '(' || t[0] == '+':
		return true, true
	}
	return false, false
}

// blankAfterSign reports whether rest, the text after a -, is empty or
// starts with a blank.
func blankAfterSign(rest string) bool {
	return len(rest) == 0 || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\f'
}

// numberComputed is pyComputed of t, a number without its -, where neg
// reports the -.
func numberComputed(t string, neg bool) bool {
	switch {
	case strings.IndexByte(t, '_') >= 0:
		return true // underscores go
	case t[len(t)-1] == 'j' || t[len(t)-1] == 'J':
		return imaginaryComputed(t, neg)
	case isRadixInt(t):
		return true
	case strings.ContainsAny(t, ".eE"):
		return floatComputed(t, neg)
	}
	return t[0] == '0' && (len(t) > 1 || neg) // 00 is 0, and -0 is 0
}

// isRadixInt reports whether t starts with 0x, 0o or 0b, in either case.
func isRadixInt(t string) bool {
	return len(t) >= 2 && t[0] == '0' && strings.IndexByte("xXoObB", t[1]) >= 0
}

// imaginaryComputed is numberComputed of an imaginary number. str of a
// complex number with a real part of +0 is its imaginary part as repr
// writes it, without a .0, and j; -1j is (-0-1j).
func imaginaryComputed(t string, neg bool) bool {
	f, err := strconv.ParseFloat(t[:len(t)-1], 64)
	if neg || err != nil && !math.IsInf(f, 0) {
		return true
	}
	return t != pyImagRepr(f)
}

// floatComputed is numberComputed of a float.
func floatComputed(t string, neg bool) bool {
	f, err := strconv.ParseFloat(t, 64)
	if err != nil && !math.IsInf(f, 0) {
		return true
	}
	if neg {
		return "-"+t != pyFloatRepr(-f)
	}
	return t != pyFloatRepr(f)
}

// pyImagRepr is str(complex(0, f)) as Python writes it: repr's digits and
// form, without the .0 a float gets, then j.
func pyImagRepr(f float64) string {
	return strings.TrimSuffix(pyFloatRepr(f), ".0") + "j"
}

// pyFloatRepr is repr(f) as Python writes a float: the shortest digits that
// read back as f, fixed when its exponent is -4 to 15 and with a .0 when it
// has no fraction, else in e notation with at least two exponent digits.
func pyFloatRepr(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64)
	exp, _ := strconv.Atoi(e[strings.IndexByte(e, 'e')+1:])
	if exp < -4 || exp >= 16 {
		return e
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// reprReader reads a container literal as repr writes the list or dict it
// is, and refuses any other text: [1, 2] and {'a': [True, None]} are
// written as repr writes them, and [1,2], ["a"], {1: 2} and [...] are not.
// ansible holds a tuple as a list, so (1,) is [1] to it and every tuple is
// refused (TestAnsibleAgreesWithAnsible's corpus holds one). A refusal marks the value not literal,
// so the reader takes only what it can be sure of: a string element is
// '...' of printable ASCII with no \ or ', or "..." of the same with a '
// in it and no ", as repr quotes it; a dict's keys are such strings, each
// once, since a key written twice, or 1 beside True, is one key to Python;
// a number is one pyComputed leaves literal. A set is refused, since its
// order is the hashes'.
type reprReader struct {
	s     string
	i     int
	depth int
}

// value reads one element at r.i.
func (r *reprReader) value() bool {
	if r.i >= len(r.s) {
		return false
	}
	switch c := r.s[r.i]; {
	case c == '[':
		return r.items(']')
	case c == '{':
		return r.dict()
	case c == '\'' || c == '"':
		_, ok := r.str()
		return ok
	case c == '-' || isDigit(c):
		return r.number()
	}
	return r.word()
}

// number reads a number that pyComputed leaves literal, a - before it or
// not.
func (r *reprReader) number() bool {
	j := r.i
	if r.s[j] == '-' {
		j++
	}
	n := pyNumberLen([]byte(r.s[j:]))
	if n == 0 || pyComputed([]byte(r.s[r.i:j+n])) {
		return false
	}
	r.i = j + n
	return true
}

// word reads True, False or None.
func (r *reprReader) word() bool {
	for _, w := range []string{"True", "False", "None"} {
		if strings.HasPrefix(r.s[r.i:], w) {
			r.i += len(w)
			return true
		}
	}
	return false
}

// enter counts a level of nesting, and refuses one deeper than Python's
// tokenizer takes.
func (r *reprReader) enter() bool {
	r.depth++
	r.i++
	return r.depth <= pyMaxLevel
}

// items reads a list from its bracket: elements joined by ", ".
func (r *reprReader) items(close byte) bool {
	if !r.enter() {
		return false
	}
	defer func() { r.depth-- }()
	if strings.HasPrefix(r.s[r.i:], string(close)) {
		r.i++
		return true
	}
	for {
		if !r.value() {
			return false
		}
		if end, ok := r.after(string(close)); end || !ok {
			return ok
		}
	}
}

// after reads what follows an element: close, which ends the container
// (end), or ", ". It reports false for anything else.
func (r *reprReader) after(close string) (end, ok bool) {
	switch rest := r.s[r.i:]; {
	case strings.HasPrefix(rest, close):
		r.i++
		return true, true
	case strings.HasPrefix(rest, ", "):
		r.i += 2
		return false, true
	}
	return false, false
}

// dict reads a dict from its brace: key: value pairs joined by ", ", each
// key a string written once.
func (r *reprReader) dict() bool {
	if !r.enter() {
		return false
	}
	defer func() { r.depth-- }()
	if strings.HasPrefix(r.s[r.i:], "}") {
		r.i++
		return true
	}
	keys := map[string]bool{}
	for {
		if !r.pair(keys) {
			return false
		}
		if end, ok := r.after("}"); end || !ok {
			return ok
		}
	}
}

// pair reads a dict's key, a string not in keys, which it adds, then : and
// the value.
func (r *reprReader) pair(keys map[string]bool) bool {
	key, ok := r.str()
	if !ok || keys[key] || !strings.HasPrefix(r.s[r.i:], ": ") {
		return false
	}
	keys[key] = true
	r.i += 2
	return r.value()
}

// str reads a string as repr quotes it, and returns its text.
func (r *reprReader) str() (string, bool) {
	if r.i >= len(r.s) || r.s[r.i] != '\'' && r.s[r.i] != '"' {
		return "", false
	}
	q := r.s[r.i]
	end := strings.IndexByte(r.s[r.i+1:], q)
	if end < 0 {
		return "", false
	}
	text := r.s[r.i+1 : r.i+1+end]
	if !reprPrintable(text) {
		return "", false
	}
	if q == '"' && strings.IndexByte(text, '\'') < 0 {
		return "", false
	}
	r.i += end + 2
	return text, true
}

// reprPrintable reports whether text is printable ASCII with no \, which
// repr writes as it is.
func reprPrintable(text string) bool {
	for _, c := range []byte(text) {
		if c < ' ' || c > '~' || c == '\\' {
			return false
		}
	}
	return true
}
