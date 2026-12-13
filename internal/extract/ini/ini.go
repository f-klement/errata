// Package ini is the ini extractor: every value of a key in a section of an
// INI file, read in the dialect of the tool that reads the file, through
// core's entry extractor.
package ini

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec returns every value of Key in Section of an INI file. Dialect names
// the INI the file is written in, as the tool that reads it reads it:
// plain (Python's configparser), tox, php, git, ansible, systemd or
// fail2ban. Left out, it is chosen by the file's name (dialectFor).
// Subsection is read only by git and Host only by ansible. Files, read only
// by fail2ban, names the files of a jail's configuration, which it reads in
// fail2ban's order and resolves to the one value fail2ban reads.
//
// Section and Key are matched as text, never parsed as a path: an INI file
// is two levels deep, a section name holds the characters the path grammar
// gives a meaning to (testenv:py311, remote "origin", url "https://x/"),
// and a key repeated in a section has every one of its values, where a key
// step of a path selects one node.
type Spec struct {
	core.Where
	Dialect    string  `json:"dialect,omitempty"`
	Section    string  `json:"section,omitempty"`
	Subsection *string `json:"subsection,omitempty"`
	Host       string  `json:"host,omitempty"`
	Key        string  `json:"key,omitempty"`
}

// The dialect seam. A dialect is a reader that visits a file's entries in
// file order, the rules a spec's names are checked and compared by, and the
// file names it is chosen for; a new one is one more value in iniDialects.
// The ini extractor keeps the entries its query wants, and nothing else, so
// a file of many keys costs no memory for each key. The systemd dialect
// came through this seam, with \ continuation and core.EntryReset, the
// empty assignment that clears what a list key collected. One more comes
// later: EditorConfig, whose extractor selects the sections whose glob
// matches a path rather than a section by name, from the entries the same
// reader returns.
type iniDialect struct {
	name string
	// files reports whether the dialect reads file when the spec names no
	// dialect. The plain dialect has none: it reads every other file.
	files func(file string) bool
	// query checks the spec's names against the dialect and returns them in
	// the form its entries are compared in. Its errors start without a kind.
	query func(Spec) (core.Query, error)
	read  core.ReadFunc
	// readFor, when set, is the reader of a file the spec names, where
	// the file's name changes how its tool reads it: php reads .user.ini
	// later than php.ini. read is still the reader of its tests.
	readFor func(file string) core.ReadFunc
	// notLiteral, for the file a spec names, is the test of an entry whose
	// value the file's tool computes rather than reads as written, such as
	// php's E_ALL & ~E_DEPRECATED; nil when the tool reads every value of
	// the file as written. Such a value is returned as written and marked
	// not literal (check.Value.NotLiteral).
	notLiteral func(file string) func(*core.Entry) bool
}

// The fixed work of the dialects' own steps, in units of about 1.5 ns, as
// core.LineWork is of a line: measured on the densest shapes, a php token
// and a tox key's map entry each cost tens of nanoseconds whatever their
// length.
const (
	tokenWork = 96  // a php token
	mapWork   = 256 // a tox section's or key's map entry
)

// iniDialects are the dialects in the order a file name is tried against
// them; plain comes last and takes every file.
var iniDialects = []*iniDialect{gitDialect, ansibleDialect, toxDialect, phpDialect, systemdDialect, fail2banDialect, plainDialect}

// dialectNames lists the dialects in a message.
func dialectNames() string {
	var names []string
	for _, d := range iniDialects {
		names = append(names, d.name)
	}
	return strings.Join(names, ", ")
}

// dialectFor is the dialect for file when the spec names none: git for
// .gitconfig, .gitmodules, gitconfig, a name ending in .gitconfig, and
// config in a directory named .git or git; ansible for hosts, hosts.ini,
// inventory, inventory.ini and any file under a directory named inventory
// or inventories; tox for tox.ini; php for php.ini and a name ending in
// .ini under a directory named php, as /etc/php/8.3/fpm/conf.d/10-opcache.ini
// is; systemd for a unit or Quadlet file by its type, such as api.service
// or web.container, and a .conf file in a drop-in directory such as
// api.service.d; fail2ban for jail.conf, jail.local, fail2ban.conf,
// fail2ban.local and any file in a directory named jail.d or fail2ban.d;
// plain for every other file.
func dialectFor(file string) *iniDialect {
	for _, d := range iniDialects {
		if d.files == nil || d.files(file) {
			return d
		}
	}
	return plainDialect
}

// Describe is what i's extractor returns: flat values, not literal where
// the dialect's tool or a template engine computes them, as Build marks
// them, under a label that names the dialect i reads in and the file's
// name, since what a dialect's tool computes can hang on the file: "ini,
// plain dialect on pytest.ini". The label is "" when i names no dialect
// errata reads.
func Describe(i Spec) check.Description {
	file := firstFile(i.Where)
	d, err := chooseDialect(i.Dialect, file)
	if err != nil {
		return check.Description{}
	}
	_, base := core.FileParts(file)
	notLiteral := d.notLiteralIn(file) != nil || d == fail2banDialect
	return check.Description{Label: "ini, " + d.name + " dialect on " + base, NotLiteral: notLiteral}
}

// notLiteralIn is the test of an entry of file whose value the dialect's
// tool or a template engine computes, nil when the dialect computes none
// and the file is no template. The tool's test is the one for the file the
// template renders, so setup.cfg.j2 is marked as setup.cfg is.
func (d *iniDialect) notLiteralIn(file string) func(*core.Entry) bool {
	var test func(*core.Entry) bool
	if d.notLiteral != nil {
		test = d.notLiteral(core.Untemplated(file))
	}
	return core.TemplateNotLiteral(file, test)
}

// readerFor is the dialect's reader of file.
func (d *iniDialect) readerFor(file string) core.ReadFunc {
	if d.readFor != nil {
		return d.readFor(file)
	}
	return d.read
}

// chooseDialect is the dialect named, or the one for the file when none is:
// for a template, the file it renders, so php.ini.j2 is read in the php
// dialect and hosts.j2 in ansible's.
func chooseDialect(name, file string) (*iniDialect, error) {
	if name == "" {
		return dialectFor(core.Untemplated(file)), nil
	}
	for _, d := range iniDialects {
		if d.name == name {
			return d, nil
		}
	}
	return nil, fmt.Errorf("ini: dialect %s is not one errata reads; write one of %s, or leave it out to choose by the file's name",
		core.Quote(name), dialectNames())
}

// hostMatches reports whether a spec's host selects an entry's host: the
// host as written, or one of the hosts ansible reads from it (hostIn).
func hostMatches(host, want []byte, m *core.Meter) (bool, error) {
	if err := m.Charge(len(want)); err != nil {
		return false, err
	}
	if bytes.Equal(host, want) {
		return true, nil
	}
	ok, err := hostIn(host, want, m)
	if err != nil && !errors.Is(err, core.ErrWork) {
		return false, fmt.Errorf("the host %s %w", core.Quote(string(host)), err)
	}
	return ok, err
}

// Build checks i and returns its extractor, in the dialect it names or the
// file's name chooses.
func Build(i Spec) (check.Extractor, error) {
	d, err := chooseDialect(i.Dialect, firstFile(i.Where))
	if err != nil {
		return nil, err
	}
	if d == fail2banDialect {
		q, err := d.query(i)
		if err != nil {
			return nil, fmt.Errorf("ini: %s: %w", d.name, err)
		}
		return buildFail2ban(i, q)
	}
	if i.Files != nil {
		return nil, fmt.Errorf("ini: files is read only by the fail2ban dialect, which reads a jail's files in fail2ban's order; the %s dialect reads one file, so write file", d.name)
	}
	src, err := core.CheckSource(Kind.Key, i.File, i.MaxBytes)
	if err != nil {
		return nil, err
	}
	q, err := d.query(i)
	if err != nil {
		return nil, fmt.Errorf("ini: %s: %w", d.name, err)
	}
	// In a template, a value inside one of the engine's blocks is marked too.
	return core.EntryExtractor{Source: src, Query: q, Read: core.TemplateRead(i.File, d.readerFor(i.File)), NotLiteral: d.notLiteralIn(i.File)}, nil
}

// eachTextLine calls f with every line of data and its number, until f
// returns an error, as Python reads a file in text mode, where \r\n,
// a lone \r and \n each end a line, the line ends every extractor numbers
// lines by.
func eachTextLine(data []byte, m *core.Meter, f func(n int, line []byte) error) error {
	n := 1
	for {
		i := bytes.IndexAny(data, "\r\n")
		if i < 0 {
			if err := m.Charge(core.LineWork + len(data)); err != nil {
				return err
			}
			return f(n, data)
		}
		if err := m.Charge(core.LineWork + i + 1); err != nil {
			return err
		}
		if err := f(n, data[:i]); err != nil {
			return err
		}
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			i++
		}
		n++
		data = data[i+1:]
	}
}

// eachPyLine is eachTextLine as Python's str.splitlines splits the file's text,
// as ansible splits an inventory: at \n, \r\n, \r, \v, \f, \x1c, \x1d,
// \x1e, NEL, LS and PS. A byte that is not UTF-8 is a character of its own
// and ends no line, as Python's surrogateescape reads it. The number is the
// line as every extractor numbers it, at \n, \r\n and \r alone.
func eachPyLine(data []byte, m *core.Meter, f func(n int, line []byte) error) error {
	n, start := 1, 0
	for i := 0; i < len(data); {
		w, brk := pyLineBreak(data, i)
		if brk {
			if err := chargedLine(m, f, n, data[start:i], i+w-start); err != nil {
				return err
			}
			if c := data[i]; c == '\n' || c == '\r' {
				n++
			}
			start = i + w
		}
		i += w
	}
	return chargedLine(m, f, n, data[start:], len(data)-start)
}

// pyLineBreak is the width of the character at data[i], and whether
// str.splitlines ends a line at it.
func pyLineBreak(data []byte, i int) (int, bool) {
	switch data[i] {
	case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e:
		return 1, true
	case '\r':
		if i+1 < len(data) && data[i+1] == '\n' {
			return 2, true
		}
		return 1, true
	}
	if data[i] < utf8.RuneSelf {
		return 1, false
	}
	r, size := utf8.DecodeRune(data[i:])
	return size, isPyRuneBreak(r)
}

// isPyRuneBreak reports whether r, a character that is not ASCII, ends a
// line to str.splitlines: NEL, LS or PS.
func isPyRuneBreak(r rune) bool {
	switch r {
	case 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// chargedLine charges m for a line of width bytes, its break included, and
// calls f with its number n and its text.
func chargedLine(m *core.Meter, f func(n int, line []byte) error, n int, line []byte, width int) error {
	if err := m.Charge(core.LineWork + width); err != nil {
		return err
	}
	return f(n, line)
}

// notUTF8 refuses data that is not UTF-8 for a dialect whose tool decodes it
// strictly, at the line of the first byte that is not; refusal says what
// the tool does with such a file.
func notUTF8(data []byte, refusal string) error {
	if utf8.Valid(data) {
		return nil
	}
	i := 0
	for i < len(data) {
		r, w := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && w == 1 {
			break
		}
		i += w
	}
	return core.LineError(core.LineOf(data, i), "the file is not UTF-8, %s", refusal)
}

// pySpace is white space as Python's str.strip and \s read it, which the
// plain and ansible dialects strip as configparser and ansible do: Go's
// white space and the four separators U+001C to U+001F.
func pySpace(r rune) bool {
	return unicode.IsSpace(r) || (0x1c <= r && r <= 0x1f)
}

// pyStrip is b without white space at either end, as Python strips it.
func pyStrip(b []byte) []byte { return pyTrimRight(pyTrimLeft(b)) }

// pyTrimLeft and pyTrimRight look at an ASCII byte without decoding it,
// which a file of short lines does for most of its bytes.
func pyTrimLeft(b []byte) []byte {
	for len(b) > 0 {
		if c := b[0]; c < utf8.RuneSelf {
			if !asciiSpace(c) {
				break
			}
			b = b[1:]
			continue
		}
		r, w := utf8.DecodeRune(b)
		if !pySpace(r) {
			break
		}
		b = b[w:]
	}
	return b
}

func pyTrimRight(b []byte) []byte {
	for len(b) > 0 {
		if c := b[len(b)-1]; c < utf8.RuneSelf {
			if !asciiSpace(c) {
				break
			}
			b = b[:len(b)-1]
			continue
		}
		r, w := utf8.DecodeLastRune(b)
		if !pySpace(r) {
			break
		}
		b = b[:len(b)-w]
	}
	return b
}

// asciiSpace is pySpace for an ASCII byte.
func asciiSpace(c byte) bool { return c == ' ' || ('\t' <= c && c <= '\r') || (0x1c <= c && c <= 0x1f) }

// pyIndent is how many characters of white space line starts with.
func pyIndent(line []byte) int {
	n := 0
	for len(line) > 0 {
		r, w := utf8.DecodeRune(line)
		if !pySpace(r) || (r == utf8.RuneError && w == 1) {
			break
		}
		n++
		line = line[w:]
	}
	return n
}

// onlyDialect refuses subsection outside git and host outside ansible.
func onlyDialect(i Spec, subsection, host bool) error {
	switch {
	case i.Subsection != nil && !subsection:
		return fmt.Errorf("subsection is read only by the git dialect; set dialect: git to read %s as a git config file", core.Quote(firstFile(i.Where)))
	case i.Host != "" && !host:
		return fmt.Errorf("host is read only by the ansible dialect; set dialect: ansible to read %s as an inventory", core.Quote(firstFile(i.Where)))
	}
	return nil
}

// Kind is the ini kind, which a rule writes under the key ini.
var Kind = core.Kind[Spec]{Key: "ini", Place: Place, Resolve: Resolve, Describe: Describe}

// Resolve is i with its max_bytes and the dialect it reads in written out:
// the dialect it names, or the one Build chooses by the file's name. The
// dialect stays as written when i names none errata reads, which Build
// refuses. A subsection is copied.
func Resolve(i Spec) Spec {
	if d, err := chooseDialect(i.Dialect, firstFile(i.Where)); err == nil {
		i.Dialect = d.name
	}
	if i.Subsection != nil {
		sub := *i.Subsection
		i.Subsection = &sub
	}
	i.Where = i.Resolved()
	return i
}

// Place is i with only what decides where it reads, as extract's Spec.Place
// says: the file cleaned, no max_bytes, the dialect the file reads in, and
// the names in the form the dialect compares them in.
func Place(i Spec) Spec {
	i.Where = i.Place()
	d, err := chooseDialect(i.Dialect, firstFile(i.Where))
	if err != nil {
		return i
	}
	i.Dialect = d.name
	q, err := d.query(i)
	if err != nil {
		return i
	}
	switch d {
	case gitDialect:
		i.Section, i.Subsection, i.Key = string(q.Section), nil, string(q.Key)
	case ansibleDialect, toxDialect, fail2banDialect:
		// ansible's web and web:hosts are one section, and tox and
		// fail2ban lower keys.
		i.Section, i.Key = string(q.Section), string(q.Key)
	}
	return i
}

// hasDir reports whether one of dirs is one of names.
func hasDir(dirs []string, names ...string) bool {
	return slices.ContainsFunc(dirs, func(d string) bool { return slices.Contains(names, d) })
}

// newline is a line break, as bytes.Count takes it.
var newline = []byte("\n")

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// firstFile is the file w names, or the first entry of its files.
func firstFile(w core.Where) string {
	if w.File == "" && len(w.Files) > 0 {
		return w.Files[0]
	}
	return w.File
}
