package table

import (
	"bytes"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// cell is one value of a row: a field, or one item of a list. Its text is
// a part of the file, or a column's default, and valid while the read
// runs.
type cell struct {
	text []byte
	line int
	// computed marks a cell of a template's line the engine computes, and
	// varies one whose text the engine writes (marker).
	computed, varies bool
}

// row is the cells of each column of one row, in the dialect's order: one
// for a field, the items for a list.
type row [][]cell

// cellWork is the work of one cell a row holds, besides its line's.
const cellWork = 16

// cSpace is the white space of C's isspace in the C locale: what glibc's
// strtol and strtoul skip before a number, and what glibc skips before
// each member of a group's user list.
const cSpace = " \t\n\v\f\r"

// eachLine calls f with each line of data, without its line end, its
// number, and whether a line end follows it, charging m for each. Lines
// end where core says they do: at a LF, a CRLF and a lone CR.
func eachLine(data []byte, m *core.Meter, f func(n int, line []byte, ended bool) error) error {
	for off, n := 0, 1; off < len(data); n++ {
		next := core.NextLine(data, off)
		if err := m.Charge(core.LineWork + next - off); err != nil {
			return err
		}
		line := data[off:next]
		line = bytes.TrimSuffix(line, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		if err := f(n, line, len(line) < next-off); err != nil {
			return err
		}
		off = next
	}
	return nil
}

// isSpace reports a space or a tab, the white space between the fields of
// fstab, which libmount splits at those alone.
func isSpace(r rune) bool { return r == ' ' || r == '\t' }

// isCSpace reports the white space of C's isspace, at which glibc splits a
// hosts line, sscanf a crypttab line and nfs-utils the words of exports.
func isCSpace(r rune) bool { return r < 0x80 && strings.ContainsRune(cSpace, r) }

// lineRule is how a tool reads a line of its file, without its line end
// and followed by one (ended) or not: into the text f reads for each line
// the tool reads from it, none for a line it refuses.
type lineRule func(line []byte, ended bool, f func(text []byte) error) error

// libmountLine reads line as libmount's getline does: a NUL ends the text
// on the last line, which no line end follows, and on any other line
// leaves the line unended, which libmount refuses; a CR before the end
// goes, as before a LF.
func libmountLine(line []byte, ended bool, f func([]byte) error) error {
	before, _, nul := bytes.Cut(line, []byte{0})
	if nul && ended {
		return nil
	}
	return f(bytes.TrimSuffix(before, []byte("\r")))
}

// glibcLine reads line as glibc's __nss_readline does: its text ends at a
// NUL, and the white space before it goes by a memmove of the text without
// its NUL, so on a line no LF ends, as the last line or one a NUL cuts, the
// text is followed by as many of its last bytes as white space went.
func glibcLine(line []byte, ended bool, f func([]byte) error) error {
	text, _, nul := bytes.Cut(line, []byte{0})
	trimmed := bytes.TrimLeft(text, cSpace)
	k := len(text) - len(trimmed)
	if k == 0 || ended && !nul {
		return f(trimmed)
	}
	return f(append(slices.Clip(trimmed), text[len(text)-k:]...))
}

// systemdLine reads line as systemd's read_line does, which ends a line at
// a NUL too: each part between NULs is a line.
func systemdLine(line []byte, _ bool, f func([]byte) error) error {
	for part := range bytes.SplitSeq(line, []byte{0}) {
		if err := f(part); err != nil {
			return err
		}
	}
	return nil
}

// cutAt is b up to the first c, or b.
func cutAt(b []byte, c byte) []byte {
	before, _, _ := bytes.Cut(b, []byte{c})
	return before
}

// layout is how a table's tool splits a line into fields.
type layout struct {
	// colon splits at :, the last column taking the rest of the line, as
	// glibc's nss_files reads passwd and group; otherwise fields are runs
	// of anything but blank.
	colon bool
	// blank is the white space between fields when they are not split at
	// colons.
	blank func(rune) bool
	// hashAnywhere ends a line at any #, as glibc reads hosts; otherwise
	// only a line whose first byte but spaces and tabs is # is a comment.
	hashAnywhere bool
	// required is the fields a row has at least; a line with fewer is
	// passed over, as the tool passes it over, but for compat's.
	required int
	// compat is the fields after the name of a row glibc reads from a line
	// of nss compat's, a name that starts with + or - and nothing after it
	// but a colon; nil for a table without them.
	compat []string
}

// fields are the fields of line in l, nil for a comment or a blank line.
// In a template, kinds are the kinds of tags its engine renders
// (renderedTags), and a field runs on through such an expression, whose
// spaces and colons split nothing.
func (l layout) fields(line []byte, columns int, kinds [][2]string) [][]byte {
	if l.colon {
		s := bytes.TrimLeft(line, " \t\v\f")
		if len(s) == 0 || s[0] == '#' {
			return nil
		}
		return splitColons(s, columns, kinds)
	}
	if l.hashAnywhere {
		line = cutAt(line, '#')
	}
	if s := bytes.TrimLeft(line, " \t"); len(s) > 0 && s[0] == '#' {
		return nil
	}
	return splitSpaces(line, l.blank, kinds)
}

// compatRow is f, the fields of a line of l, with the fields glibc gives a
// line of nss compat's that names a row alone, or f.
func (l layout) compatRow(f [][]byte) [][]byte {
	if l.compat == nil || !compatAlone(f) {
		return f
	}
	out := [][]byte{f[0]}
	for _, v := range l.compat {
		out = append(out, []byte(v))
	}
	return out
}

// splitColons is s split at :, into at most most fields, running on
// through a tag of kinds.
func splitColons(s []byte, most int, kinds [][2]string) [][]byte {
	if kinds == nil {
		return bytes.SplitN(s, []byte(":"), most)
	}
	sk := newTagSkipper(s, kinds)
	var out [][]byte
	start := 0
	for i := 0; i < len(s) && len(out) < most-1; {
		if s[i] == ':' {
			out = append(out, s[start:i])
			start = i + 1
		}
		i = sk.skip(i)
	}
	return append(out, s[start:])
}

// compatAlone reports f, the fields of a line, writing a name of nss
// compat's alone: one that starts with + or -, with nothing after it but a
// colon.
func compatAlone(f [][]byte) bool {
	named := bytes.HasPrefix(f[0], []byte("+")) || bytes.HasPrefix(f[0], []byte("-"))
	return named && (len(f) == 1 || len(f) == 2 && len(f[1]) == 0)
}

// splitSpaces is the runs of s between bytes blank reports, running on
// through a tag of kinds.
func splitSpaces(s []byte, blank func(rune) bool, kinds [][2]string) [][]byte {
	if kinds == nil {
		return bytes.FieldsFunc(s, blank)
	}
	sk := newTagSkipper(s, kinds)
	var out [][]byte
	start := -1
	for i := 0; i <= len(s); {
		if i == len(s) || blank(rune(s[i])) {
			if start >= 0 {
				out = append(out, s[start:i])
			}
			start = -1
			i++
			continue
		}
		if start < 0 {
			start = i
		}
		i = sk.skip(i)
	}
	return out
}

// tags are the start of each template engine's expressions and the end
// that closes it: Jinja's and Go's, ERB's and Terraform's.
var tags = [...][2]string{{"{{", "}}"}, {"{%", "%}"}, {"{#", "#}"}, {"<%", "%>"}, {"${", "}"}, {"%{", "}"}}

// renderedTags are the kinds of tags that test, a template's engine,
// renders, each tested once as an empty expression of its kind: a Jinja
// file writes ${ } as it stands. They are nil for a file that is no
// template, whose test is nil, and a split with no kind is the plain one.
func renderedTags(test func(*core.Entry) bool) [][2]string {
	if test == nil {
		return nil
	}
	var out [][2]string
	for _, t := range tags {
		if test(&core.Entry{Value: []byte(t[0] + t[1])}) {
			out = append(out, t)
		}
	}
	return out
}

// tagSkipper skips the expressions of a template line, s, of the tag kinds
// its engine renders. noEnd holds for each kind the offset from which no
// end of that kind follows on the line, past s until a scan finds none, so
// a run of openers no end closes is scanned once, not once for each.
type tagSkipper struct {
	s     []byte
	kinds [][2]string
	noEnd [len(tags)]int
}

// newTagSkipper is the skipper of line s for kinds.
func newTagSkipper(s []byte, kinds [][2]string) *tagSkipper {
	sk := &tagSkipper{s: s, kinds: kinds}
	for k := range sk.noEnd {
		sk.noEnd[k] = len(s) + 1
	}
	return sk
}

// skip is the offset past the expression that starts at i and the end
// that closes it, or past the byte at i when none of a kind starts there.
func (sk *tagSkipper) skip(i int) int {
	for k, t := range sk.kinds {
		if !bytes.HasPrefix(sk.s[i:], []byte(t[0])) {
			continue
		}
		from := i + len(t[0])
		if from >= sk.noEnd[k] {
			continue
		}
		if n := bytes.Index(sk.s[from:], []byte(t[1])); n >= 0 {
			return from + n + len(t[1])
		}
		sk.noEnd[k] = from
	}
	return i + 1
}

// read visits the rows of data in file order, charging m, each cell
// marked by mk: with the dialect's own reader, or a line for each row,
// split as its layout says.
func (d *dialect) read(data []byte, m *core.Meter, mk *marker, visit func(row) error) error {
	if d.own != nil {
		return d.own(data, m, mk, visit)
	}
	return eachLine(data, m, func(n int, line []byte, ended bool) error {
		if err := mk.line(n, line); err != nil {
			return err
		}
		return d.line(line, ended, func(text []byte) error {
			f := d.layout.fields(text, len(d.columns), mk.tags)
			if len(f) == 0 {
				return nil
			}
			if f = d.layout.compatRow(f); len(f) < d.layout.required {
				return nil
			}
			r := rowOf(d.columns, f, n, mk)
			if err := m.Charge(cellWork * cellCount(r)); err != nil {
				return err
			}
			if d.drops != nil && d.drops(r, len(f), text) {
				return nil
			}
			return visit(r)
		})
	})
}

// rowOf is the row of fields, the fields of line n.
func rowOf(columns []column, fields [][]byte, n int, mk *marker) row {
	r := make(row, len(columns))
	for i, c := range columns {
		r[i] = cellsOf(c, i, fields, r, n, mk)
	}
	return r
}

// cellsOf is the cells of c, column i of a row of fields at line n, whose
// columns before i are in r already.
func cellsOf(c column, i int, fields [][]byte, r row, n int, mk *marker) []cell {
	switch {
	case c.union != nil:
		return unionOf(r, c.union)
	case i >= len(fields):
		return defaultOf(c, n, mk)
	case c.list == listWords:
		return wordsOf(fields[i:], n, mk)
	case c.list != listNone:
		text := c.read(fields[i])
		return c.meant(listItems(mk.cell(text, n), text, c.list))
	}
	return []cell{mk.cell(c.read(fields[i]), n)}
}

// read is the text the tool reads for field, a field of c as the file
// writes it: with fstab's octal escapes decoded, and a word the tool reads
// as another, such as crypttab's - for none, as that word.
func (c column) read(field []byte) []byte {
	if c.unmangle {
		field = unmangle(field)
	}
	if v, ok := c.means[string(field)]; ok {
		return []byte(v)
	}
	return field
}

// meant is items, the items of a list of c, or none when they are one item
// c reads as no item, as crypttab's options of -, or none, with commas
// around: systemd's generator drops the empty items before
// systemd-cryptsetup reads the word.
func (c column) meant(items []cell) []cell {
	if len(items) != 1 {
		return items
	}
	if v, ok := c.means[string(items[0].text)]; ok && v == "" {
		return nil
	}
	return items
}

// unionOf is the cells of the columns cols of r, in order.
func unionOf(r row, cols []int) []cell {
	var out []cell
	for _, u := range cols {
		out = append(out, r[u]...)
	}
	return out
}

// defaultOf is the cells of c when a row of line n leaves it out: its
// default, the empty value for a column the tool reads as empty, or no
// cell.
func defaultOf(c column, n int, mk *marker) []cell {
	switch {
	case c.def != "":
		return []cell{mk.cell([]byte(c.def), n)}
	case c.blank:
		return []cell{mk.cell([]byte{}, n)}
	}
	return nil
}

// wordsOf is a cell for each of words, at line n.
func wordsOf(words [][]byte, n int, mk *marker) []cell {
	out := make([]cell, 0, len(words))
	for _, w := range words {
		out = append(out, mk.cell(w, n))
	}
	return out
}

// cellCount is the cells r holds.
func cellCount(r row) int {
	n := 0
	for _, cells := range r {
		n += len(cells)
	}
	return n
}

// listItems are the items of text, a list read as k says, each at the
// line of in and with its marks, empty items left out: split at commas,
// outside double quotes for listComma, as libmount reads options, and
// with the white space glibc skips taken off the start of each member for
// listMembers. A template's expression may hold a comma, so each item
// keeps the marks of the whole field.
func listItems(in cell, text []byte, k listKind) []cell {
	var out []cell
	quoted, start := false, 0
	for i := 0; i <= len(text); i++ {
		switch {
		case i < len(text) && text[i] == '"' && k == listComma:
			quoted = !quoted
		case i == len(text) || text[i] == ',' && !quoted:
			out = appendItem(out, in, text[start:i], k)
			start = i + 1
		}
	}
	return out
}

// appendItem is out with item, a cell of in, unless it is empty.
func appendItem(out []cell, in cell, item []byte, k listKind) []cell {
	if k == listMembers {
		item = bytes.TrimLeft(item, cSpace)
	}
	if len(item) == 0 {
		return out
	}
	return append(out, sub(in, item))
}

// octal is the byte the three octal digits that start b write, as
// libmount's unmangle and nfs-utils' xgettok read \ooo, and whether b
// starts with three; a value past 255 keeps its low byte, as C's char
// does.
func octal(b []byte) (byte, bool) {
	if len(b) < 3 || !isOctal(b[0]) || !isOctal(b[1]) || !isOctal(b[2]) {
		return 0, false
	}
	return b[0]&7<<6 | b[1]&7<<3 | b[2]&7, true
}

// isOctal reports an octal digit.
func isOctal(c byte) bool { return '0' <= c && c <= '7' }

// unmangle is b with each \ooo decoded, as libmount decodes a field of
// fstab: \040 is a space, and \000 ends the field, which libmount decodes
// into a C string.
func unmangle(b []byte) []byte {
	if bytes.IndexByte(b, '\\') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		v, ok := octal(b[i+1:])
		switch {
		case b[i] == '\\' && ok && v == 0:
			return out
		case b[i] == '\\' && ok:
			out = append(out, v)
			i += 3
		default:
			out = append(out, b[i])
		}
	}
	return out
}

// sub is a cell of text, a part of in's, at its line and with its marks.
func sub(in cell, text []byte) cell {
	in.text = text
	return in
}

// The dialects. Each column is named as the table's man page names it.

// fstab, as util-linux's libmount reads it (fstab(5) and tab_parse.c):
// fields split at white space, a line whose first field starts with # a
// comment, a row of three fields at least, each \ooo in the first four
// decoded, no option when a row leaves them out, freq and passno 0 when it
// leaves them out, and a row whose freq or passno is no number passed over.
var fstabDialect = &dialect{
	name:  "fstab",
	names: named("fstab"),
	columns: []column{
		{name: "spec", unmangle: true}, {name: "file", unmangle: true}, {name: "vfstype", unmangle: true},
		{name: "mntops", list: listComma, unmangle: true},
		{name: "freq", def: "0"}, {name: "passno", def: "0"},
	},
	layout: layout{blank: isSpace, required: 3},
	line:   libmountLine,
	drops:  badNumbers,
}

// badNumbers reports an fstab row of fields fields, read from text, whose
// freq or passno libmount refuses, and sets each it reads to the number it
// reads (mountNumber); a template's may render as a number, so it stays as
// it is. A field is followed by another, or by the blanks that end text.
func badNumbers(r row, fields int, text []byte) bool {
	trailing := len(bytes.TrimRight(text, " \t")) < len(text)
	for i := 4; i < 6 && i < fields; i++ {
		c := &r[i][0]
		if c.varies {
			continue
		}
		v, ok := mountNumber(c.text, i+1 < fields || trailing)
		if !ok {
			return true
		}
		c.text = v
	}
	return false
}

// mountNumber is the number libmount's next_s32 reads from t, a freq or
// a passno field, followed by more of the line or not, and whether
// libmount reads the row: strtol's white space, sign and decimal digits,
// past 64 bits the long it clamps to, kept to its low 32 bits as an int
// keeps it. A field with no digit, or with anything after its digits,
// fails the row, since next_s32 then leaves the line where the read
// stopped; so does a number past 64 bits with any byte of the line after
// it, a blank too.
func mountNumber(t []byte, followed bool) ([]byte, bool) {
	neg, digits, rest := splitNumber(bytes.TrimLeft(t, cSpace))
	if len(digits) == 0 || len(rest) > 0 {
		return nil, false
	}
	n, err := strconv.ParseInt(string(neg)+string(digits), 10, 64)
	if err != nil && followed {
		return nil, false
	}
	return []byte(strconv.FormatInt(low32(n), 10)), true
}

// low32 is n kept to its low 32 bits, read as a signed number, as C
// stores a long in an int.
func low32(n int64) int64 {
	n &= 1<<32 - 1
	if n >= 1<<31 {
		n -= 1 << 32
	}
	return n
}

// splitNumber is t as strtol reads it: its sign, "-" or none, the decimal
// digits after it, and the rest.
func splitNumber(t []byte) (neg, digits, rest []byte) {
	s := t
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			neg = s[:1]
		}
		s = s[1:]
	}
	i := 0
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		i++
	}
	return neg, s[:i], s[i:]
}

// badIDs is the test of a passwd or group row whose columns ids glibc
// reads as numbers: it reports a row glibc passes over and sets each id
// to the number glibc reads (glibcID).
//
// A row whose name starts with + or - is one of nss compat's, which glibc
// reads with INT_FIELD_MAYBE_NULL: an empty id is 0 when a : follows it,
// since glibc expects more of the line there, in passwd and group alike.
func badIDs(ids ...int) func(row, int, []byte) bool {
	// Each id is a column the layout requires, so every row has it.
	return func(r row, fields int, _ []byte) bool {
		compat := bytes.HasPrefix(r[0][0].text, []byte("+")) || bytes.HasPrefix(r[0][0].text, []byte("-"))
		for _, i := range ids {
			if !readID(&r[i][0], compat && i+1 < fields) {
				return true
			}
		}
		return false
	}
}

// readID sets c, an id, to the number glibc reads, an empty one 0 when
// maybeNull is set, and reports false for a row glibc passes over. A
// template's id the engine writes stays as it is.
func readID(c *cell, maybeNull bool) bool {
	switch {
	case c.varies:
		return true
	case maybeNull && len(c.text) == 0:
		c.text = []byte("0")
		return true
	}
	v, ok := glibcID(c.text)
	if ok {
		c.text = v
	}
	return ok
}

// glibcID is the number glibc's INT_FIELD reads from t, a uid or a gid,
// and whether it reads one: strtoul skips white space and takes a sign
// and decimal digits, which must run to the end of the field, and the
// value must fit 32 bits, so -0 is 0 and -1, past 32 bits once strtoul
// negates it, fails the row.
func glibcID(t []byte) ([]byte, bool) {
	neg, digits, rest := splitNumber(bytes.TrimLeft(t, cSpace))
	if len(digits) == 0 || len(rest) > 0 {
		return nil, false
	}
	n, err := strconv.ParseUint(string(digits), 10, 32)
	if err != nil || len(neg) > 0 && n != 0 {
		return nil, false
	}
	return []byte(strconv.FormatUint(n, 10)), true
}

// passwd, as glibc's nss_files reads it (passwd(5) and fgetpwent_r.c):
// fields split at :, the shell the rest of the line, a line that starts
// with # after white space a comment, and a row of four fields at least,
// gecos, directory and shell empty when it leaves them out.
var passwdDialect = &dialect{
	name:  "passwd",
	names: named("passwd"),
	columns: []column{
		{name: "name"}, {name: "password"}, {name: "uid"}, {name: "gid"},
		{name: "gecos", blank: true}, {name: "directory", blank: true}, {name: "shell", blank: true},
	},
	layout: layout{colon: true, required: 4, compat: []string{"", "0", "0", "", "", ""}},
	line:   glibcLine,
	drops:  badIDs(2, 3),
}

// group, as glibc's nss_files reads it (group(5) and fgetgrent_r.c):
// fields split at :, a row of three fields at least, and the members the
// rest of the line, split at commas, the white space before each skipped.
var groupDialect = &dialect{
	name:    "group",
	names:   named("group"),
	columns: []column{{name: "group_name"}, {name: "password"}, {name: "gid"}, {name: "user_list", list: listMembers}},
	layout:  layout{colon: true, required: 3, compat: []string{"", "0"}},
	line:    glibcLine,
	drops:   badIDs(2),
}

// hosts, as glibc's nss_files reads it (hosts(5) and files-hosts.c): a #
// anywhere starts a comment, fields split at white space, the aliases
// every word after the canonical name, and names the canonical name and
// the aliases, all compared in any case as glibc compares them. A row
// whose address is no IPv4 or IPv6 address is passed over, as glibc
// passes it over.
var hostsDialect = &dialect{
	name:  "hosts",
	names: named("hosts"),
	columns: []column{
		{name: "ip_address"}, {name: "canonical_hostname", fold: true, blank: true},
		{name: "aliases", list: listWords, fold: true}, {name: "names", fold: true, union: []int{1, 2}},
	},
	layout: layout{blank: isCSpace, hashAnywhere: true, required: 1},
	line:   glibcLine,
	drops:  badAddress,
}

// badAddress reports a hosts row whose address inet_pton does not read,
// which glibc passes over; a template's may render as one.
func badAddress(r row, _ int, _ []byte) bool {
	c := r[0][0]
	a, err := netip.ParseAddr(string(c.text))
	return (err != nil || a.Zone() != "") && !c.varies
}

// exports, read by readExports (exports(5)).
var exportsDialect = &dialect{
	name: "exports",
	names: func(dirs []string, base string) bool {
		stem, ok := strings.CutSuffix(base, ".exports")
		return base == "exports" || ok && stem != "" && dirs[len(dirs)-1] == "exports.d"
	},
	columns: []column{{name: "path"}, {name: "client", def: anyClient}, {name: "options", list: listPlain}},
	own:     readExports,
}

// crypttab, as systemd-cryptsetup-generator reads it (crypttab(5)): fields
// split at white space, a line whose first field starts with # a comment,
// the key file none when a row leaves it out or writes -, and no option
// when it leaves them out.
var crypttabDialect = &dialect{
	name:  "crypttab",
	names: named("crypttab"),
	columns: []column{
		{name: "target"}, {name: "source"}, {name: "key_file", def: "none", means: map[string]string{"-": "none"}}, {name: "options", list: listComma, means: map[string]string{"-": "", "none": ""}},
	},
	layout: layout{blank: isCSpace, required: 2},
	line:   systemdLine,
}
