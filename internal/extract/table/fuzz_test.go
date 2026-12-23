package table

import (
	"bytes"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Every dialect's reader reads any file, as a template or not, into rows
// of one cell list for each column, the rows in file order, each cell at a
// line inside the file. A cell holds no line end, and its text is a part
// of one field of its line as the tool decodes the line, decoded here
// field by field apart from the readers (holds), or its column's default.
// A read stops on no file but one past its work budget, or an exports file
// nfs-utils stops reading, at the line it names.
func FuzzTable(f *testing.F) {
	f.Add("UUID=a / ext4 rw,\"x,y\" 0\n# c\n/dev/b /srv\r\n", uint8(0), false)
	f.Add("root:x:0:0::/root:/bin/sh\n # c\n+\n", uint8(1), false)
	f.Add("wheel:x:10:a,,b\n", uint8(2), true)
	f.Add("10.0.0.1 a B # c\r1.2.3.4\n", uint8(3), false)
	f.Add("/srv -ro a(rw) \\\n @n (x)\n\"/a b\"\n/c \\", uint8(4), false)
	f.Add("/s\\040\"x y\"#z -a -b h(\\054) #c \\\n/t\\377 \\ \n", uint8(4), false)
	f.Add("/a /b\\040c t o\\054p 0 x\n/d /e f\n", uint8(0), false)
	f.Add("x::0:0\ng:x:1: a,\tb\n", uint8(2), false)
	f.Add("a:x:+00:-0\nb:x:1x:0\n", uint8(1), false)
	f.Add("/a /b c d 0 99999999999999999999\n/e /f g h 1x 2\n", uint8(0), false)
	f.Add("\"/a \\\n  b\" h(ro) -rw\n/c -ro -sync d\n", uint8(4), false)
	f.Add("/a b(rw\n", uint8(4), false)
	f.Add("c d - -\ne f none none\n", uint8(5), false)
	f.Add("c UUID=x\n# d\nx y none a,b\n", uint8(5), false)
	f.Add("{{ a }} {% b %} x y\n{% if c %}\n/d /e f g\n{% endif %}\n", uint8(0), true)
	f.Add("/a /b c d \\054{{ f }} {{ \"\\061\" }}\n", uint8(0), true)
	f.Add("x\\000y /u v w\n/a /b c x\\000y,z\n/a /b c\x00 d\n", uint8(0), false)
	f.Add("\ta:x:1:2:g\x00h:/d", uint8(1), false)
	f.Add("1.2.3.4\vx\fy\n\t1.2.3.4", uint8(3), false)
	f.Add("/a\\000b c\n/a\vb(rw)\n/a \vb\x00c\n", uint8(4), false)
	f.Add("a\vb\n\v#a b\na b\x00c d\n", uint8(5), false)
	f.Add("\"/"+strings.Repeat("p", 1000)+"\x00"+strings.Repeat("p", 23)+strings.Repeat("r", 600)+"\" c {{ d }}\n", uint8(4), true)
	f.Fuzz(func(t *testing.T, data string, which uint8, tmpl bool) {
		d := dialects[int(which)%len(dialects)]
		file := d.name
		if tmpl {
			file += ".j2"
		}
		raw := []byte(data)
		last := core.LastLine(raw)
		m := core.NewMeter(len(raw))
		mk, err := newMarker(file, raw, m)
		if err != nil {
			if errors.Is(err, core.ErrWork) {
				return
			}
			t.Fatal(err)
		}
		prev := 0
		err = d.read(raw, m, mk, func(r row) error {
			prev = checkFuzzRow(t, d, raw, last, prev, r)
			return nil
		})
		if err != nil && !errors.Is(err, core.ErrWork) && !refused(d, err) {
			t.Fatalf("%s: %v", d.name, err)
		}
	})
}

// checkFuzzRow holds r, a row of raw read in d after a row whose first
// cell is at line prev, to FuzzTable's rules, and is the line of its first
// cell.
func checkFuzzRow(t *testing.T, d *dialect, raw []byte, last, prev int, r row) int {
	t.Helper()
	if len(r) != len(d.columns) || len(r[0]) != 1 {
		t.Fatalf("%s: a row of %d columns, its first of %d cells", d.name, len(r), len(r[0]))
	}
	if r[0][0].line < prev {
		t.Fatalf("%s: a row at line %d after one at %d", d.name, r[0][0].line, prev)
	}
	for i, cells := range r {
		for _, c := range cells {
			checkFuzzCell(t, d, d.columns[i], raw, last, c)
		}
	}
	return r[0][0].line
}

// checkFuzzCell holds c, a cell of column col, to FuzzTable's rules.
func checkFuzzCell(t *testing.T, d *dialect, col column, raw []byte, last int, c cell) {
	t.Helper()
	if c.line < 1 || c.line > last {
		t.Fatalf("%s: a cell at line %d in a file of %d lines", d.name, c.line, last)
	}
	if bytes.ContainsAny(c.text, "\r\n") && d != fstabDialect && d != exportsDialect {
		t.Fatalf("%s: the cell %q at line %d holds a line end", d.name, c.text, c.line)
	}
	if line := extracttest.RawLine(raw, c.line); string(c.text) != col.def && !holds(d, col, raw, c) {
		t.Fatalf("%s: line %d is %q, which does not hold the %s cell %q", d.name, c.line, line, col.name, c.text)
	}
}

// TestHoldsReadsFstabNumbersAsWritten holds FuzzTable's oracle to libmount:
// a template's freq or passno is on its line as the file writes it, since
// libmount decodes no escape there, and the first four fields are on their
// line as libmount decodes it.
func TestHoldsReadsFstabNumbersAsWritten(t *testing.T) {
	raw := []byte("\\101 z a b \\054{{\n")
	for _, tc := range []struct {
		col  int
		text string
		want bool
	}{
		{4, `\054{{`, true},
		{4, ",{{", false},
		{0, "A", true},
		{0, `\101`, false},
	} {
		c := cell{text: []byte(tc.text), line: 1, computed: true, varies: true}
		if got := holds(fstabDialect, fstabDialect.columns[tc.col], raw, c); got != tc.want {
			t.Errorf("the %s cell %q: holds is %v", fstabDialect.columns[tc.col].name, tc.text, got)
		}
	}
}

// refused reports an error of exports' that names the line nfs-utils
// stops reading the file at, the only error but ErrWork a read returns.
func refused(d *dialect, err error) bool {
	return d == exportsDialect && strings.HasPrefix(err.Error(), "line ")
}

// numbers are the columns whose value is the number the tool reads, not
// the text the file writes.
var numbers = []string{"freq", "passno", "uid", "gid"}

// holds reports whether raw holds c, a cell of col, as d reads it: a
// number is one, unless a template's engine writes it, when it stays as
// written, a part of its line as the file writes it, since libmount
// decodes no escape in fstab's freq and passno. Any other cell is a part
// of one field of its line as the tool decodes the line, field by field
// (toolFields), or, in a template, whose fields run on through the
// engine's expressions, each of its parts between blanks is.
func holds(d *dialect, col column, raw []byte, c cell) bool {
	line := extracttest.RawLine(raw, c.line)
	switch {
	case compatID(d, col, raw, c):
		return true
	case slices.Contains(numbers, col.name) && !c.varies:
		_, err := strconv.Atoi(string(c.text))
		return err == nil
	case slices.Contains(numbers, col.name):
		return strings.Contains(line, string(c.text))
	}
	fields := toolFields(d, raw, c.line)
	inField := func(p []byte) bool {
		return slices.ContainsFunc(fields, func(f []byte) bool { return bytes.Contains(f, p) })
	}
	if inField(c.text) {
		return true
	}
	return c.computed && !slices.ContainsFunc(bytes.FieldsFunc(c.text, cBlank), func(p []byte) bool { return !inField(p) })
}

// compatID reports c, a cell of col, being the 0 glibc gives an id a
// compat line does not write: a passwd or group line whose name starts
// with a plus or a minus sign, and that ends before the id's field.
func compatID(d *dialect, col column, raw []byte, c cell) bool {
	if string(c.text) != "0" || !slices.Contains(numbers, col.name) || d != passwdDialect && d != groupDialect {
		return false
	}
	fields := toolFields(d, raw, c.line)
	at := slices.IndexFunc(d.columns, func(o column) bool { return o.name == col.name })
	return len(fields[0]) > 0 && (fields[0][0] == '+' || fields[0][0] == '-') && len(fields) <= at
}

// cBlank reports the white space of C's isspace, and a NUL.
func cBlank(r rune) bool { return r == 0 || r < 0x80 && strings.ContainsRune(" \t\n\v\f\r", r) }

// toolFields are the fields of line n of raw as d's tool reads and
// decodes them, written apart from the readers: libmount's fields of the
// text before a NUL (none when a line end follows the NUL), split at
// spaces and tabs, each \ooo the byte it writes and \000 their end;
// glibc's of the text before a NUL, its leading white space moved off as
// __nss_readline moves it, split at colons, the last field the rest of
// the line as passwd's shell and group's members are, or for hosts cut
// at # and split at white space; systemd's of each part between NULs, split at
// white space; and nfs-utils' words that start on line n, read on past a
// double quote left open at a line end and read with the quote ended
// there, as errata reads a line a template's engine writes, and read with
// that and a word cut where it fills a client's buffer or a path's, the
// next word starting after it, as errata reads a word the engine writes
// that nfs-utils would refuse as too long.
func toolFields(d *dialect, raw []byte, n int) [][]byte {
	line, ended := rawLine(raw, n)
	switch d {
	case exportsDialect:
		return slices.Concat(wordsAt(raw, n, false, 0), wordsAt(raw, n, true, 0), wordsAt(raw, n, true, clientBuffer), wordsAt(raw, n, true, pathBuffer))
	case crypttabDialect:
		var out [][]byte
		for _, part := range bytes.Split(line, []byte{0}) {
			out = append(out, bytes.FieldsFunc(part, cBlank)...)
		}
		return out
	case fstabDialect:
		text, _, nul := bytes.Cut(line, []byte{0})
		if nul && ended {
			return nil
		}
		var out [][]byte
		for _, f := range bytes.FieldsFunc(bytes.TrimSuffix(text, []byte("\r")), func(r rune) bool { return r == ' ' || r == '\t' }) {
			out = append(out, octalField(f))
		}
		return out
	}
	text := movedLine(line, ended)
	if d == hostsDialect {
		text, _, _ = bytes.Cut(text, []byte("#"))
		return bytes.FieldsFunc(text, cBlank)
	}
	return bytes.SplitN(text, []byte(":"), len(d.columns))
}

// rawLine is line n of raw without its line end, and whether one follows
// it.
func rawLine(raw []byte, n int) ([]byte, bool) {
	off := lineStart(raw, n)
	next := core.NextLine(raw, off)
	line := bytes.TrimRight(raw[off:next], "\r\n")
	return line, len(line) < next-off
}

// octalField is f with each \ooo the byte it writes, up to one of 0.
func octalField(f []byte) []byte {
	var out []byte
	for i := 0; i < len(f); i++ {
		if f[i] == '\\' && i+3 < len(f) {
			if v, err := strconv.ParseUint(string(f[i+1:i+4]), 8, 16); err == nil && !bytes.ContainsAny(f[i+1:i+4], "+-") {
				if byte(v) == 0 {
					return out
				}
				out = append(out, byte(v))
				i += 3
				continue
			}
		}
		out = append(out, f[i])
	}
	return out
}

// movedLine is line as glibc reads it: the text before a NUL without its
// leading white space, and when no LF ends that text, its last bytes once
// more, as many as the white space.
func movedLine(line []byte, ended bool) []byte {
	text, _, nul := bytes.Cut(line, []byte{0})
	k := 0
	for k < len(text) && cBlank(rune(text[k])) {
		k++
	}
	out := slices.Clone(text[k:])
	if nul || !ended {
		out = append(out, text[len(text)-k:]...)
	}
	return out
}

// wordsAt are the words of raw that start on line n, as nfs-utils reads a
// word, with each line end core reads a LF: a \ right before a LF and the spaces and tabs after it are one
// space, a # where a word would start comments out the line, double quotes
// are dropped and what they hold is kept whole, and the bytes are decoded
// as each comes, each \ooo below \400 the byte it writes, the word ending
// at its first NUL. With shut, a double quote left open at a LF ends
// there. With a cut above 0, a word ends once it holds cut bytes, outside
// quotes, and the next starts at the byte after it.
func wordsAt(raw []byte, n int, shut bool, cut int) [][]byte {
	var out [][]byte
	var word []byte
	var starts []int
	var lf []byte
	for o := 0; o < len(raw); o = core.NextLine(raw, o) {
		starts = append(starts, len(lf))
		line, ended := rawLine(raw[o:], 1)
		lf = append(lf, line...)
		if ended {
			lf = append(lf, '\n')
		}
	}
	raw = lf
	in, quoted, at := false, false, 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' && i+1 < len(raw) && raw[i+1] == '\n' {
			for i += 2; i < len(raw) && (raw[i] == ' ' || raw[i] == '\t'); i++ {
			}
			i, c = i-1, ' '
		}
		if shut && c == '\n' {
			quoted = false
		}
		switch {
		case !in && c == '#':
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
		case !quoted && cBlank(rune(c)):
			if in && at == n {
				out = append(out, cEnd(word))
			}
			in, word = false, nil
		default:
			if !in {
				in, at = true, sort.SearchInts(starts, i+1)
			}
			if c == '"' {
				quoted = !quoted
				continue
			}
			word = decodeLast(append(word, c))
			if len(word) == cut {
				if at == n {
					out = append(out, cEnd(word))
				}
				in, quoted, word = false, false, nil
			}
		}
	}
	if in && at == n {
		out = append(out, cEnd(word))
	}
	return out
}

// decodeLast is w with a \ooo of a value below \400 at its end the byte
// it writes.
func decodeLast(w []byte) []byte {
	k := len(w) - 4
	if k < 0 || w[k] != '\\' || bytes.ContainsAny(w[k+1:], "+-") {
		return w
	}
	if v, err := strconv.ParseUint(string(w[k+1:]), 8, 16); err == nil && v < 256 {
		return append(w[:k], byte(v))
	}
	return w
}

// cEnd is w up to its first NUL.
func cEnd(w []byte) []byte {
	if i := bytes.IndexByte(w, 0); i >= 0 {
		return w[:i]
	}
	return w
}

// lineStart is the offset of line n of data.
func lineStart(data []byte, n int) int {
	off := 0
	for i := 1; i < n; i++ {
		off = core.NextLine(data, off)
	}
	return off
}
