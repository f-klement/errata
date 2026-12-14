package codeowners

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// GitLab's reading follows gitlab-org/gitlab at
// 2c21494d6841c6014cd988695700cf82e8a9cc19 (2026-12-13):
// ee/lib/gitlab/code_owners/file.rb (get_parsed_data, parse_entry,
// normalize_pattern), section_parser.rb, pattern_index.rb and
// reference_extractor.rb. Each function below names the method it ports.

// defaultSection is Section::DEFAULT, the name of the section the rules
// before the first header are in.
const defaultSection = "codeowners"

// glHeader is the section header the lines below it belong to: the
// section's name as GitLab files it, whether this header makes it
// optional, and its default owners with the line they are on.
type glHeader struct {
	name     string
	optional bool
	defaults string
	line     int
}

// glEntry is one entry of a section: its pattern as normalize_pattern
// writes it, whether it is an exclusion, whether its header was optional,
// its line, and its owners.
type glEntry struct {
	pattern   string
	exclusion bool
	optional  bool
	line      int
	owners    []owner
	dead      bool
}

// glSection is one section's entries, in the order parse_entry files
// them: an entry of a pattern already filed replaces it, as parse_entry's
// delete and insert do, and the replaced one is marked dead.
type glSection struct {
	name    string
	entries []*glEntry
	index   map[string]int
}

// glFile is a CODEOWNERS as GitLab parses it: its sections in the order
// parsed_sectional_data holds them, the default section first.
type glFile struct {
	sections []*glSection
	byName   map[string]*glSection
}

// gitlab is the owners GitLab gives s.path from f: for each section in
// order, the owners of the last entry that matches it, unless an exclusion
// of the section matches it (PatternIndex#entries_for_path); with
// s.required, only of the sections optional_section? says are required.
// why says why there are none.
func (s spec) gitlab(f wire.File, m *matcher) ([]owner, string, error) {
	cf, err := readFile(f, gitlabMaxBytes, gitlab.title)
	if err != nil {
		return nil, "", err
	}
	gf, err := parseGitLab(cf)
	if err != nil {
		return nil, "", err
	}
	path := "/" + s.path
	var owners []owner
	var why []string
	for _, sec := range gf.sections {
		o, reason := sec.owners(m, path, s.required)
		owners = append(owners, o...)
		if reason != "" {
			why = append(why, reason)
		}
	}
	if len(why) == 0 {
		why = []string{"no entry matches it"}
	}
	return owners, fmt.Sprintf("GitLab assigns %s no owner in %s: %s", s.path, f.Path, strings.Join(why, "; ")), nil
}

// owners is the owners sec gives path, leaving out an optional section's
// when required, and when it gives none though an entry matches, why.
func (sec *glSection) owners(m *matcher, path string, required bool) ([]owner, string) {
	e, excluded := sec.match(m, path)
	switch {
	case excluded:
		return nil, fmt.Sprintf("an exclusion in %s matches it", sec.label())
	case e == nil:
		return nil, ""
	case required && sec.optional():
		return nil, fmt.Sprintf("line %d matches it in %s, which is optional", e.line, sec.label())
	case len(e.owners) == 0:
		return nil, fmt.Sprintf("line %d matches it in %s and names no owner GitLab reads", e.line, sec.label())
	}
	return e.owners, ""
}

// match is the entry of sec whose owners path takes, nil for none, and
// whether an exclusion of sec matches path, which drops the section
// whatever its entries' order (PatternIndex#entries_for_path).
func (sec *glSection) match(m *matcher, path string) (*glEntry, bool) {
	var best *glEntry
	for _, e := range sec.entries {
		if e.dead || !m.fnmatch(e.pattern, path) {
			continue
		}
		if e.exclusion {
			return nil, true
		}
		if best == nil || e.line > best.line {
			best = e
		}
	}
	return best, false
}

// optional is optional_section?: the section has entries and the header
// above each of them is optional.
func (sec *glSection) optional() bool {
	live := 0
	for _, e := range sec.entries {
		if e.dead {
			continue
		}
		live++
		if !e.optional {
			return false
		}
	}
	return live > 0
}

// label is the section as a message names it.
func (sec *glSection) label() string {
	if sec.name == defaultSection {
		return "the default section"
	}
	return "section [" + sec.name + "]"
}

// parseGitLab is get_parsed_data: each line stripped, a blank line and one
// that starts with # skipped, a section header read as one, a line that
// starts as a header and is none skipped, and every other line an entry of
// the section above it.
func parseGitLab(cf codeownersFile) (glFile, error) {
	gf := glFile{byName: map[string]*glSection{}}
	gf.section(defaultSection)
	cur := glHeader{name: defaultSection}
	for i, raw := range cf.lines {
		line := trimBlanks(raw)
		if line == "" || line[0] == '#' {
			continue
		}
		h, isHeader, opens := parseHeader(line)
		switch {
		case isHeader:
			name, err := gf.sectionName(h.name)
			if err != nil {
				return glFile{}, fmt.Errorf("%s:%d: %w", cf.path, i+1, err)
			}
			h.name, h.line = name, i+1
			cur = h
			gf.section(name)
		case !opens:
			gf.byName[cur.name].add(parseEntry(line, cur, i+1))
		}
	}
	return gf, nil
}

// section files the section of name at the end when it is new, as
// parsed_sectional_data[name] ||= {} files it.
func (gf *glFile) section(name string) {
	if _, ok := gf.byName[name]; ok {
		return
	}
	sec := &glSection{name: name, index: map[string]int{}}
	gf.sections = append(gf.sections, sec)
	gf.byName[name] = sec
}

// sectionName is SectionParser#find_section_name: name as written while
// the last section filed is the default one, which it is until the first
// header, and otherwise the first section filed whose name equals it in
// any case. Ruby's casecmp? folds case by Unicode's full folding, where
// ß is ss, and Go's EqualFold by the simple one; the two agree but on the
// characters full folding writes as several (fullFolds), so a name that
// holds one of those is refused rather than compared.
func (gf *glFile) sectionName(name string) (string, error) {
	if gf.sections[len(gf.sections)-1].name == defaultSection {
		return name, nil
	}
	for _, sec := range gf.sections {
		if sec.name == name {
			return name, nil
		}
		if fullFolds(sec.name) || fullFolds(name) {
			return "", fmt.Errorf("the sections [%s] and [%s] differ, and one holds a character Unicode's full case folding, by which GitLab compares them, writes as several", sec.name, name)
		}
		if strings.EqualFold(sec.name, name) {
			return sec.name, nil
		}
	}
	return name, nil
}

// fullFolds reports whether s holds a character whose full case folding
// differs from its simple one: those of status F in Unicode's
// CaseFolding.txt, such as ß, İ and the ligatures ﬀ to ﬆ.
func fullFolds(s string) bool {
	for _, r := range s {
		for _, rg := range fullFolding {
			if rg[0] <= r && r <= rg[1] {
				return true
			}
		}
	}
	return false
}

// fullFolding is the ranges of the characters of status F in Unicode
// 16's CaseFolding.txt.
var fullFolding = [][2]rune{
	{0x00DF, 0x00DF}, {0x0130, 0x0130}, {0x0149, 0x0149}, {0x01F0, 0x01F0}, {0x0390, 0x0390},
	{0x03B0, 0x03B0}, {0x0587, 0x0587}, {0x1E96, 0x1E9A}, {0x1E9E, 0x1E9E}, {0x1F50, 0x1F50},
	{0x1F52, 0x1F52}, {0x1F54, 0x1F54}, {0x1F56, 0x1F56}, {0x1F80, 0x1FAF}, {0x1FB2, 0x1FB4},
	{0x1FB6, 0x1FB7}, {0x1FBC, 0x1FBC}, {0x1FC2, 0x1FC4}, {0x1FC6, 0x1FC7}, {0x1FCC, 0x1FCC},
	{0x1FD2, 0x1FD3}, {0x1FD6, 0x1FD7}, {0x1FE2, 0x1FE4}, {0x1FE6, 0x1FE7}, {0x1FF2, 0x1FF4},
	{0x1FF6, 0x1FF7}, {0x1FFC, 0x1FFC}, {0xFB00, 0xFB06}, {0xFB13, 0xFB17},
}

// add files e, replacing the live entry of the same pattern.
func (sec *glSection) add(e *glEntry) {
	if i, ok := sec.index[e.pattern]; ok {
		sec.entries[i].dead = true
	}
	sec.index[e.pattern] = len(sec.entries)
	sec.entries = append(sec.entries, e)
}

// parseHeader is SectionParser's HEADER_REGEX,
// ^(\^)?\[(.*?)\](?:\[([\s\d]*)\])?(\s*[@\w.\-/\s]*)?, matched against a
// stripped line: a ^ for optional, the name up to the first ], an optional
// [n] of approvals, and the default owners, the longest run of @, ASCII
// word characters, ., -, / and blanks after them, stripped. Every part
// after the name is optional, so any line that starts with [ or ^[ and
// holds a ] is a header, whatever follows; opens reports a line that
// starts so and holds no ], which INVALID_SECTION_REGEX matches and
// get_parsed_data skips.
func parseHeader(line string) (glHeader, bool, bool) {
	var h glHeader
	i := 0
	if line[0] == '^' {
		h.optional, i = true, 1
	}
	if at(line, i) != '[' {
		return h, false, false
	}
	end := strings.IndexByte(line[i+1:], ']')
	if end < 0 {
		return h, false, true
	}
	h.name = line[i+1 : i+1+end]
	rest := skipApprovals(line[i+2+end:])
	n := 0
	for n < len(rest) && isOwnerByte(rest[n]) {
		n++
	}
	h.defaults = trimBlanks(rest[:n])
	return h, true, false
}

// skipApprovals is rest past (?:\[([\s\d]*)\])? at its start.
func skipApprovals(rest string) string {
	if at(rest, 0) != '[' {
		return rest
	}
	for j := 1; j < len(rest); j++ {
		switch b := rest[j]; {
		case b == ']':
			return rest[j+1:]
		case isBlank(b) || '0' <= b && b <= '9':
		default:
			return rest
		}
	}
	return rest
}

// isOwnerByte is [@\w.\-/\s]: \w is ASCII's word characters in Ruby.
func isOwnerByte(b byte) bool {
	return b == '@' || b == '.' || b == '-' || b == '/' || isBlank(b) || isWordByte(b)
}

// isWordByte is Ruby's \w: an ASCII letter, digit or _.
func isWordByte(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9' || b == '_'
}

// parseEntry is parse_entry: the pattern up to the first blank with no \
// before it (extract_entry_info's partition(/(?<!\\)\s+/)), a ! before it
// for an exclusion, and the rest of the line its owners, or the header's
// default owners when the rest is empty (validate_and_get_owners). An
// exclusion has no owners. The owners are the references
// ReferenceExtractor finds in that text (references.go).
func parseEntry(line string, h glHeader, n int) *glEntry {
	pattern, rest := splitEntry(line)
	e := &glEntry{line: n, optional: h.optional}
	if strings.HasPrefix(pattern, "!") {
		e.exclusion, pattern = true, pattern[1:]
	}
	e.pattern = normalizePattern(pattern)
	if e.exclusion {
		return e
	}
	text, at := rest, n
	if text == "" {
		text, at = h.defaults, h.line
	}
	for _, ref := range references(text) {
		e.owners = append(e.owners, owner{text: ref, line: at, section: h.name, keyed: h.name != defaultSection})
	}
	return e
}

// splitEntry is line.partition(/(?<!\\)\s+/) on a stripped line: before
// the first blank no \ comes before, and after the run of blanks there.
func splitEntry(line string) (string, string) {
	for i := 1; i < len(line); i++ {
		if !isBlank(line[i]) || line[i-1] == '\\' {
			continue
		}
		j := i
		for j < len(line) && isBlank(line[j]) {
			j++
		}
		return line[:i], line[j:]
	}
	return line, ""
}

// normalizePattern is normalize_pattern: * is /**/*; a \# that starts the
// pattern is #; each \ before a run of blanks is one space; a pattern that
// does not start with / starts with /**/; and one that ends with / ends
// with /**/* instead, which matches every file below the directory and,
// as * matches nothing too, the directory's own path with its /.
func normalizePattern(p string) string {
	if p == "*" {
		return "/**/*"
	}
	if strings.HasPrefix(p, `\#`) {
		p = p[1:]
	}
	p = spaceEscapes(p)
	if !strings.HasPrefix(p, "/") {
		p = "/**/" + p
	}
	if strings.HasSuffix(p, "/") {
		p += "**/*"
	}
	return p
}

// spaceEscapes is gsub(/\\\s+/, ' ') on a pattern splitEntry wrote: each
// \ followed by a blank, and the blank, written as one space. splitEntry
// ends the pattern at a blank no \ comes before, so one blank at most
// follows a \ in it, and \s+ takes that one.
func spaceEscapes(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' && i+1 < len(p) && isBlank(p[i+1]) {
			b.WriteByte(' ')
			i++
			continue
		}
		b.WriteByte(p[i])
	}
	return b.String()
}
