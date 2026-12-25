package pythondeps

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/core/pep508"
	"github.com/f-klement/errata/internal/extract/ini"
)

// cfgDefault is configparser's default section, whose keys every other
// section has too.
const cfgDefault = "DEFAULT"

// cfgEntry is one key of setup.cfg: its value, as configparser joins its
// lines, and the line of its key.
type cfgEntry struct {
	key, value string
	line       int
}

// cfgFile is setup.cfg as configparser reads it: each section's keys in the
// file's order, by the section's name.
type cfgFile struct {
	sections map[string][]cfgEntry
	keys     map[string]bool // section NUL key, for the refusal of one written twice
}

// readSetupCfg reads the ranges a setup.cfg gives the package, as
// setuptools reads it: ConfigParser() with its defaults, keys as written
// (optionxform = str), then [options] install_requires and each key of
// [options.extras_require] as a list of PEP 508 requirements, one a line,
// or, on one line, split at ;. A value that holds a %, which
// configparser's interpolation reads, and a file: value, which setuptools
// reads from another file, are not literal.
func readSetupCfg(rd *reading, data []byte) error {
	c := cfgFile{sections: map[string][]cfgEntry{}, keys: map[string]bool{}}
	if err := ini.ReadPlain(data, core.NewMeter(len(data)), c.header, c.entry); err != nil {
		return err
	}
	lines := strings.Split(string(lineend.Fold(data)), "\n")
	for _, e := range c.view("options", true) {
		if e.key == "install_requires" {
			if err := cfgRequirements(rd, e, lines); err != nil {
				return err
			}
		}
	}
	for _, e := range c.view("options.extras_require", false) {
		if err := cfgRequirements(rd, e, lines); err != nil {
			return err
		}
	}
	return nil
}

// header opens a section, refusing one written twice but DEFAULT, as
// configparser's strict mode does.
func (c *cfgFile) header(section []byte, line int) error {
	name := string(section)
	if _, ok := c.sections[name]; ok && name != cfgDefault {
		return core.LineError(line, "the section %s is written twice, which configparser refuses", core.Quote(name))
	}
	if _, ok := c.sections[name]; !ok {
		c.sections[name] = nil
	}
	return nil
}

// entry keeps a key of the file, refusing one before the first header or
// written twice in its section.
func (c *cfgFile) entry(e *core.Entry) error {
	if e.SectionSeq == 0 {
		return core.LineError(e.Line, "a key before the first section header, which configparser refuses")
	}
	section, key := string(e.Section), string(e.Key)
	if c.keys[section+"\x00"+key] {
		return core.LineError(e.Line, "the key %s is written twice in [%s], which configparser refuses", core.Quote(key), section)
	}
	c.keys[section+"\x00"+key] = true
	c.sections[section] = append(c.sections[section], cfgEntry{key: key, value: string(e.Value), line: e.Line})
	return nil
}

// view is the keys of section as setuptools gets them, last one winning:
// the section's own in the file's order, then DEFAULT's that the section
// does not set, as configparser's options() lists them; with normalize, as
// setuptools' _enforce_underscore and _enforce_option_lowercase write each
// key of a setuptools section, with _ for - and in lower case. A section
// the file does not hold has no keys, DEFAULT's included.
func (c *cfgFile) view(section string, normalize bool) []cfgEntry {
	own, ok := c.sections[section]
	if !ok {
		return nil
	}
	all := append([]cfgEntry(nil), own...)
	set := map[string]bool{}
	for _, e := range own {
		set[e.key] = true
	}
	for _, e := range c.sections[cfgDefault] {
		if !set[e.key] {
			all = append(all, e)
		}
	}
	var out []cfgEntry
	at := map[string]int{}
	for _, e := range all {
		if normalize {
			e.key = strings.ToLower(strings.ReplaceAll(e.key, "-", "_"))
		}
		if i, ok := at[e.key]; ok {
			out[i] = e
			continue
		}
		at[e.key] = len(out)
		out = append(out, e)
	}
	return out
}

// cfgRequirements adds the range of each requirement of e's value that
// names the package, as setuptools' _parse_requirements_list splits it.
// lines are the file's lines, which place each line of the value.
func cfgRequirements(rd *reading, e cfgEntry, lines []string) error {
	if v := strings.TrimSpace(e.value); strings.HasPrefix(v, "file:") {
		first, _, _ := strings.Cut(v, "\n")
		return rd.add(found{text: strings.TrimSpace(first), line: e.line, notLiteral: true})
	}
	interpolated := strings.Contains(e.value, "%")
	chunks, err := cfgChunks(e, lines)
	if err != nil {
		return err
	}
	for _, c := range chunks {
		if err := cfgRequirement(rd, c, interpolated); err != nil {
			return err
		}
	}
	return nil
}

// cfgRequirement adds the range of the requirement c when it names the
// package. In a value interpolated, which holds a %, a requirement that
// starts with no name may name the package once configparser has read it,
// so it comes as written and not literal, and so does every range.
func cfgRequirement(rd *reading, c cfgChunk, interpolated bool) error {
	r := pep508.Parse(c.text)
	if !interpolated && !cfgValid(c.text, r) {
		// A build refuses the file, so no requirement of it is read.
		return core.LineError(c.line, "%s is no requirement, which setuptools refuses; a single line value is split at each ;", core.Quote(c.text))
	}
	switch {
	case interpolated && r.Name == "":
		return rd.add(found{text: c.text, line: c.line, notLiteral: true})
	case r.Name == "" || !rd.s.is(r.Name):
		return nil
	case r.HasURL:
		return rd.add(found{text: r.URL, line: c.line, notLiteral: true})
	case r.Spec == "":
		return nil
	}
	return rd.add(found{text: r.Spec, line: c.line, notLiteral: interpolated})
}

// cfgValid reports whether packaging's Requirement takes the requirement
// text, read as r: text parses as packaging's grammar reads it (cfgParses),
// to the same name pep508 reads, with no white space inside but blanks and
// tabs, the only white space packaging's tokenizer skips (numpy\f>=1.0 is
// refused). packaging takes numpy_>=1 as the name numpy_, which pep508
// trims to numpy, so the kind refuses it.
func cfgValid(text string, r pep508.Requirement) bool {
	name, ok := cfgParses(text)
	return ok && name == r.Name && !strings.ContainsFunc(text, cfgOddSpace)
}

// cfgOddSpace reports white space, as Python's str.isspace reads it, other
// than a blank or a tab.
func cfgOddSpace(r rune) bool {
	return r != ' ' && r != '\t' && (unicode.IsSpace(r) || 0x1c <= r && r <= 0x1f)
}

// The parts of a version in a specifier, as packaging's Specifier writes
// them (_version_regex_str): an epoch, the release, a pre, post and dev
// release and a local label, each optional but the release. Each is
// matched against a text in lower case, since packaging ignores the case
// of ASCII letters.
const (
	cfgRelease = `v?(?:[0-9]+!)?[0-9]+(?:\.[0-9]+)*`
	cfgSuffix  = `(?:[-_.]?(?:alpha|a|beta|b|preview|pre|c|rc)[-_.]?[0-9]*)?` +
		`(?:-[0-9]+|[-_.]?(?:post|rev|r)[-_.]?[0-9]*)?` +
		`(?:[-_.]?dev[-_.]?[0-9]*)?`
	cfgLocal = `(?:\+[a-z0-9]+(?:[-_.][a-z0-9]+)*)?`
	// cfgClause is one clause: === before any text up to a blank, ; or ),
	// == and != before a version with .* or a local label after it, ~=
	// before one of two release numbers or more, and the other four
	// before a version with neither.
	cfgClause = `(?:===\s*[^\s;)]*` +
		`|(?:==|!=)\s*` + cfgRelease + `(?:\.\*|` + cfgSuffix + cfgLocal + `)` +
		`|~=\s*v?(?:[0-9]+!)?[0-9]+(?:\.[0-9]+)+` + cfgSuffix +
		`|(?:<=|>=|<|>)\s*` + cfgRelease + cfgSuffix + `)`
)

// cfgClauseAt matches a clause at the start of a text in lower case as
// packaging's tokenizer reads one, the first match a backtracking engine
// finds, and cfgClauseOnly a text that is one clause, as packaging's
// Specifier takes it. packaging ignores the case of ASCII letters alone,
// so the texts are lowered with asciiLower and not matched with (?i),
// which would take ſ for s and K (U+212A) for k.
var (
	cfgClauseAt   = regexp.MustCompile(`^` + cfgClause)
	cfgClauseOnly = regexp.MustCompile(`^` + cfgClause + `[ \t]*$`)
)

// cfgChunk is one requirement of a value and the line it is on.
type cfgChunk struct {
	text string
	line int
}

// cfgChunks are the requirements of e's value as setuptools' _parse_list
// splits it: when it has a \n, at every line end str.splitlines takes,
// else at ;, each stripped, with the empty ones and the comments dropped,
// and then cut at its first " #", as setuptools' _reqs.parse_strings drops
// a comment after a requirement (jaraco.text's drop_comment), so
// numpy>=1 # c reads numpy>=1 and numpy>=1#c stays whole.
// A line of the value is the next line of the file below the last that
// holds it, the key's for the first, since configparser joins the lines of
// a value in order, leaving out only comment lines.
func cfgChunks(e cfgEntry, lines []string) ([]cfgChunk, error) {
	var out []cfgChunk
	keep := func(text string, line int) {
		if t := pyStrip(text); t != "" && !strings.HasPrefix(t, "#") {
			t, _, _ = strings.Cut(t, " #")
			out = append(out, cfgChunk{t, line})
		}
	}
	if !strings.Contains(e.value, "\n") {
		for _, part := range strings.Split(e.value, ";") {
			keep(part, e.line)
		}
		return out, nil
	}
	at := e.line // the line, from 1, of the value's line before
	for i, part := range strings.Split(e.value, "\n") {
		if i > 0 {
			if at = nextLine(lines, at, part); at == 0 {
				return nil, core.LineError(e.line, "a line of the value of %s is on no line of the file errata can tell", core.Quote(e.key))
			}
		}
		for _, piece := range strings.FieldsFunc(part, pyLineBreak) {
			keep(piece, at)
		}
	}
	return out, nil
}

// pyLineBreak reports a character Python's str.splitlines ends a line at,
// which setuptools splits a value of several lines with, besides the \n
// configparser joined its lines with: \v, \f, \x1c to \x1e, \x85, U+2028
// and U+2029. The \r it takes too never reaches here, since the kind
// refuses a CR that ends no CRLF before it parses. Each piece stays on the
// line of the file it is on.
func pyLineBreak(r rune) bool {
	switch r {
	case '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// nextLine is the line, from 1, of the first line of lines below after
// whose text, stripped, is part, or 0 when none is.
func nextLine(lines []string, after int, part string) int {
	for n := after + 1; n <= len(lines); n++ {
		if pyStrip(lines[n-1]) == pyStrip(part) {
			return n
		}
	}
	return 0
}

// pyStrip is s without the white space Python's str.strip takes off, which
// configparser and setuptools strip with: Go's and \x1c to \x1f.
func pyStrip(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || 0x1c <= r && r <= 0x1f })
}
