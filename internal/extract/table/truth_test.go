package table

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// The ground truth: testdata/truth/<dialect>.cases are files made at random
// from the bytes each tool's grammar turns on (white space of every kind C's
// isspace knows but the line ends, octal escapes and \000, quotes, commas,
// joins, comments, numbers past 32 and 64 bits, signs, a raw NUL and a byte
// past ASCII), and testdata/truth/<dialect>.tool is what the tool read from
// each. The lab: Debian 13 in a throwaway pod; testdata/truth/h.c, a small
// C program over libmount 2.41.5 (mnt_table_parse_fstab, as findmnt -F
// reads a file), nfs-utils 2.8.3's own getexportent (the reader its export
// command calls, built from its source, without the merging and the name
// lookups the command does after it), and glibc 2.41's fgetpwent,
// fgetgrent and gethostent; and systemd 257.13's systemd-cryptsetup-generator, read by
// its ExecStart lines. The commands are in testdata/truth/README. findmnt
// -F itself crashes on a file with a line it cannot parse, so it is not
// the oracle. No case holds a CR: errata ends a
// line at a lone CR and at a CRLF, as core does for every reader, and these
// tools end one at a LF alone, so a CR would test core's line model, not the
// table's. No hosts case writes an IPv6 address but ::1 and the IPv4 mapped
// ones: gethostent reads the IPv4 rows alone and maps those two forms into
// them.

// truthCases is how many cases each dialect's corpus makes at random,
// before the forms of truthForms.
const truthCases = 400

// truthForms are cases written by hand after each dialect's random ones:
// the forms the tests of the readers name, read by the tool too.
var truthForms = map[string][]string{
	"fstab": {
		"x\\000y /u v w\n", "/a /b c x\\000y,z\n",
		"/a /b c d 99999999999999999999 \n/e /f g h 99999999999999999999\n",
		"/a /b c d \v1 2\n", "/a /b c\x00 d\n/e /f g\n", "/a /b c\x00x",
	},
	"passwd": {"a:x:1:2:g\x00h:/d:/s\n", "\ta:x:1:2:g", "+a\n-b:\n+c::\n"},
	"group":  {"-g:\n+h\n", "\tg:x:1:a,b"},
	"hosts":  {"1.2.3.4\vx\fy\n", "1.2.3.4\n", "\t1.2.3.4", "1.2.3.4 a\x00b\n"},
	"exports": {
		"/a\\000b c\n", "/a\vb(rw)\n", "/a \vb\n", "/a\x00b\n", "/a -sync -ro\n/b\n",
		"/a b(rw) -ro\n/c\n", "\v/a b\n/c d\n", "/a \\052(rw)\n",
	},
	"crypttab": {"a\vb\n", "c\fd -\n", "\v#a b\n", "a b\x00c d\n", "a b c d e\n"},
}

// truthGens make one case of each dialect from r.
var truthGens = map[string]func(r *rand.Rand) string{
	"fstab": func(r *rand.Rand) string {
		return lines(r, func() string {
			return spaced(r, cBlanks, 1, 8, func() string {
				return pieces(r, 1, 3, "/a", "b", "UUID=x", `\040`, `\000`, `\101`, `\134`, `\`, `\08`, "#", "0", "1", "-1", "+2",
					"99999999999999999999", "2147483648", "x", ",", `"`, `"a,b"`, "\x00", "\x80", "=")
			})
		})
	},
	"passwd": func(r *rand.Rand) string {
		return lines(r, func() string {
			return lead(r) + colons(r, 2, 8, func() string {
				return pieces(r, 0, 2, "a", "+", "-", "0", "1", " 1", "\t2", "\v3", "-0", "-1", "4294967295", "4294967296",
					"1x", "/d", `\040`, "#", " ", "\x00", "\x80")
			})
		})
	},
	"group": func(r *rand.Rand) string {
		return lines(r, func() string {
			return lead(r) + colons(r, 2, 5, func() string {
				return pieces(r, 0, 3, "a", "+", "-", "0", "7", " 1", "-0", "-1", "4294967296", "1x", ",", ", ", ",\t",
					",\v", " ", "#", "\x00", "\x80")
			})
		})
	},
	"hosts": func(r *rand.Rand) string {
		return lines(r, func() string {
			return wordsAfter(r, pieces(r, 1, 1, "1.2.3.4", "127.0.0.1", "::1", "::ffff:1.2.3.4", "01.2.3.4", "1.2.3", "::1%lo", "#", "a"),
				0, 4, func() string {
					return pieces(r, 1, 2, "a", "B", "#", "x#y", `\040`, "\x00", "\x80", "-", "1.2.3.4")
				})
		})
	},
	"exports": func(r *rand.Rand) string {
		return lines(r, func() string {
			path := pieces(r, 1, 3, "/a", "/b", `"`, `"/c d"`, `\040`, `\000`, `\101`, `\400`, `\`, "#", "-ro", "\x00", "\x80")
			line := wordsAfter(r, path, 0, 3, func() string {
				w := pieces(r, 0, 2, "*", "a*", "?b", "10.0.0.0/8", `"`, `"x *"`, `\052`, `\000`, "#", "\x80", "(", ")")
				w += []string{"", "", "(rw)", "(ro,sync)", "(no_root_squash,insecure)", "(async,nohide)", "(bogus)", "(rw,)", "(rw", "(rw)x"}[r.IntN(10)]
				if r.IntN(4) == 0 {
					w = []string{"-", "-rw", "-ro,async", "-insecure", "-bogus"}[r.IntN(5)] + cBlanks[r.IntN(len(cBlanks))] + w
				}
				return w
			})
			if r.IntN(4) == 0 {
				line += `\`
			}
			return line
		})
	},
	"crypttab": func(r *rand.Rand) string {
		return lines(r, func() string {
			return spaced(r, cBlanks, 1, 6, func() string {
				return pieces(r, 1, 2, "a", "b", "%n", "/dev/x", `\040`, "#", "-", "none", "luks", "discard,luks", ",",
					"x=1", "\x00", "\x80")
			})
		})
	},
}

// cBlanks are the white space C's isspace knows but the line ends, one or
// two of them, that the generators put between fields.
var cBlanks = []string{" ", "\t", "  ", "\v", "\f", " \v", "\t\f"}

// lines is one to three lines of line, each ended by a LF, the last one
// sometimes not.
func lines(r *rand.Rand, line func() string) string {
	var b strings.Builder
	n := 1 + r.IntN(3)
	for i := range n {
		b.WriteString(line())
		if i < n-1 || r.IntN(4) > 0 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// spaced is least to most words joined by blanks, with blanks before or
// after them now and then.
func spaced(r *rand.Rand, blanks []string, least, most int, word func() string) string {
	blank := func() string { return blanks[r.IntN(len(blanks))] }
	var b strings.Builder
	if r.IntN(5) == 0 {
		b.WriteString(blank())
	}
	n := least + r.IntN(most-least+1)
	for i := range n {
		if i > 0 {
			b.WriteString(blank())
		}
		b.WriteString(word())
	}
	if r.IntN(4) == 0 {
		b.WriteString(blank())
	}
	return b.String()
}

// wordsAfter is first and then least to most words, joined by blanks,
// with blanks before or after them now and then.
func wordsAfter(r *rand.Rand, first string, least, most int, word func() string) string {
	blank := func() string { return cBlanks[r.IntN(len(cBlanks))] }
	var b strings.Builder
	if r.IntN(5) == 0 {
		b.WriteString(blank())
	}
	b.WriteString(first)
	for range least + r.IntN(most-least+1) {
		b.WriteString(blank() + word())
	}
	if r.IntN(4) == 0 {
		b.WriteString(blank())
	}
	return b.String()
}

// colons is least to most fields joined by colons.
func colons(r *rand.Rand, least, most int, field func() string) string {
	n := least + r.IntN(most-least+1)
	out := make([]string, n)
	for i := range out {
		out[i] = field()
	}
	return strings.Join(out, ":")
}

// lead is white space or a # to start a line with, now and then.
func lead(r *rand.Rand) string {
	return []string{"", "", "", "", " ", "\t", "\v", "\f", "#", " #"}[r.IntN(10)]
}

// pieces is least to most of from, joined.
func pieces(r *rand.Rand, least, most int, from ...string) string {
	var b strings.Builder
	for range least + r.IntN(most-least+1) {
		b.WriteString(from[r.IntN(len(from))])
	}
	return b.String()
}

// truthDir is the ground truth's directory.
const truthDir = "testdata/truth"

// TestTruthWriteCases writes each dialect's corpus, and each case as a file
// of its own under the directory ERRATA_TABLE_TRUTH names, for the lab to
// read. It runs only when that is set.
func TestTruthWriteCases(t *testing.T) {
	out := os.Getenv("ERRATA_TABLE_TRUTH")
	if out == "" {
		t.Skip("ERRATA_TABLE_TRUTH names no directory to write the cases to")
	}
	for i, d := range dialects {
		r := rand.New(rand.NewPCG(378, uint64(i)))
		var quoted bytes.Buffer
		dir := filepath.Join(out, d.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cases := make([]string, truthCases)
		for n := range cases {
			cases[n] = truthGens[d.name](r)
		}
		for n, c := range append(cases, truthForms[d.name]...) {
			quoted.WriteString(strconv.Quote(c) + "\n")
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d", n)), []byte(c), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(truthDir, d.name+".cases"), quoted.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestTableReadsAsTheToolsRead reads each case of the ground truth and holds
// the rows errata reads to the rows the tool read from it, both put in one
// form by the tool's decoder below, which reads the tool's output and never
// the file. Where errata refuses an exports file it reads the tool's rows,
// all of them, since nfs-utils stops at the line errata refuses, or the
// first of them where it refuses a double quote left open, which nfs-utils
// reads on past.
func TestTableReadsAsTheToolsRead(t *testing.T) {
	for _, d := range dialects {
		cases := truthFile(t, d.name+".cases")
		tool := toolRecords(t, d.name)
		if want := truthCases + len(truthForms[d.name]); len(cases) != want || len(tool) != want {
			t.Fatalf("%s: %d cases and %d tool records, want %d of each", d.name, len(cases), len(tool), want)
		}
		bad, refusals, rows := 0, 0, 0
		for n, q := range cases {
			c, err := strconv.Unquote(q)
			if err != nil {
				t.Fatalf("%s case %d: %v", d.name, n, err)
			}
			got, refusal := errataRows(t, d, c)
			want := toolRows[d.name](tool[n])
			rows += len(want)
			if refusal != nil {
				refusals++
			}
			if !slices.Equal(got, want) && !readsAPrefix(got, want, refusal) {
				bad++
				t.Errorf("%s case %d %q:\nerrata %q\ntool   %q", d.name, n, c, got, want)
			}
		}
		t.Logf("%s: %d of %d cases read otherwise; the tool read %d rows; errata refused %d files", d.name, bad, len(cases), rows, refusals)
	}
}

// truthFile is the lines of a ground truth file.
func truthFile(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(truthDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// toolRecords are the tool's output for each case of dialect name, in case
// order: the lines after each "=== NNNN" header.
func toolRecords(t *testing.T, name string) [][]string {
	t.Helper()
	f, err := os.Open(filepath.Join(truthDir, name+".tool"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out [][]string
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		if n, ok := strings.CutPrefix(line, "=== "); ok {
			if want := fmt.Sprintf("%04d", len(out)); n != want {
				t.Fatalf("%s.tool: header %q, want %q", name, n, want)
			}
			out = append(out, []string{})
			continue
		}
		if len(out) == 0 {
			t.Fatalf("%s.tool: %q before the first header", name, line)
		}
		out[len(out)-1] = append(out[len(out)-1], line)
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// errataRows are the rows errata reads from c in d, each in the form
// rowKey writes, and its refusal of the file after them, or nil.
func errataRows(t *testing.T, d *dialect, c string) ([]string, error) {
	t.Helper()
	raw := []byte(c)
	m := core.NewMeter(len(raw))
	mk, err := newMarker(d.name, raw, m)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	named := map[string]bool{}
	err = d.read(raw, m, mk, func(r row) error {
		if !shown(d, r, named) {
			return nil
		}
		out = append(out, errataKey[d.name](r))
		return nil
	})
	if err != nil && !refused(d, err) {
		t.Fatalf("%s %q: %v", d.name, c, err)
	}
	return sortedFor(d.name, out), err
}

// shown reports whether the lab's tool shows r, a row errata reads in d,
// whose names so far named holds: gethostent reads the IPv4 rows alone,
// and ::1 and the IPv4 mapped addresses as IPv4, so it shows no row of
// another IPv6 address; the generator writes one unit for each name, and a
// later line of a name fails to write its own.
func shown(d *dialect, r row, named map[string]bool) bool {
	switch d {
	case hostsDialect:
		a := netip.MustParseAddr(string(r[0][0].text))
		return a.Is4() || a.Is4In6() || a == netip.IPv6Loopback()
	case crypttabDialect:
		name := string(r[0][0].text)
		defer func() { named[name] = true }()
		return !named[name]
	}
	return true
}

// sortedFor is rows in the order the tool's output is compared in: file
// order, but for crypttab's generator, which writes a unit for each name,
// whose rows are sorted, without repeats.
func sortedFor(name string, rows []string) []string {
	if name == "crypttab" {
		slices.Sort(rows)
		return slices.Compact(rows)
	}
	return rows
}

// rowKey is fields in one string.
func rowKey(fields ...string) string { return strings.Join(fields, " | ") }

// texts is the text of each of cells.
func texts(cells []cell) []string {
	out := make([]string, len(cells))
	for i, c := range cells {
		out[i] = string(c.text)
	}
	return out
}

// errataKey puts a row errata reads in the form toolRows puts the tool's.
var errataKey = map[string]func(r row) string{
	"fstab": func(r row) string {
		return rowKey(string(r[0][0].text), string(r[1][0].text), string(r[2][0].text), strings.Join(texts(r[3]), ","),
			string(r[4][0].text), string(r[5][0].text))
	},
	"passwd": func(r row) string {
		return rowKey(slices.Concat(texts(r[0]), texts(r[1]), texts(r[2]), texts(r[3]), texts(r[4]), texts(r[5]), texts(r[6]))...)
	},
	"group": func(r row) string {
		return rowKey(string(r[0][0].text), string(r[1][0].text), string(r[2][0].text), strings.Join(texts(r[3]), ","))
	},
	"hosts": func(r row) string {
		a := netip.MustParseAddr(string(r[0][0].text)).Unmap()
		if a == netip.IPv6Loopback() {
			a = netip.MustParseAddr("127.0.0.1")
		}
		return rowKey(a.String(), string(r[1][0].text), strings.Join(texts(r[2]), ","))
	},
	"exports": func(r row) string {
		return rowKey(string(r[0][0].text), string(r[1][0].text), exportFlags(texts(r[2])))
	},
	"crypttab": func(r row) string {
		return rowKey(string(r[0][0].text), string(r[1][0].text), string(r[2][0].text), strings.Join(texts(r[3]), ","))
	},
}

// exportPairs are the options the exports corpus writes, each pair an
// option and its opposite, the first the default, and the flag of
// nfs-utils' e_flags (linux/nfsd/export.h) that set means the option set;
// exportFlags reads the options a row ends with in them, the last of a
// pair winning.
var exportPairs = []struct {
	on, off, set string
	flag         uint64
}{
	{"ro", "rw", "ro", 0x1}, {"sync", "async", "async", 0x10}, {"hide", "nohide", "nohide", 0x200},
	{"secure", "insecure", "insecure", 0x2}, {"root_squash", "no_root_squash", "root_squash", 0x4},
}

// exportFlags is the options opts leave set, one of each pair.
func exportFlags(opts []string) string {
	var out []string
	for _, p := range exportPairs {
		v := p.on
		for _, o := range opts {
			if o == p.on || o == p.off {
				v = o
			}
		}
		out = append(out, v)
	}
	return strings.Join(out, ",")
}

// toolRows read the tool's output for a case into rows of the form
// errataKey writes.
var toolRows = map[string]func(lines []string) []string{
	"fstab":    fstabRows,
	"passwd":   hexRows,
	"group":    groupRows,
	"hosts":    hostsRows,
	"exports":  exportentRows,
	"crypttab": execStartRows,
}

// fstabRows reads the C program's fstab lines: "row", the source, the
// target, the type and the options, each a string as = and its bytes in
// hex, and freq and passno; the options split at commas outside double
// quotes, as libmount's mnt_optstr_next_option reads them, the empty ones
// left out. A line of a line libmount refuses is no row.
func fstabRows(lines []string) []string {
	var out []string
	for _, l := range lines {
		if !strings.HasPrefix(l, "row ") {
			continue
		}
		f := strings.Fields(l)[1:]
		for i := range f {
			f[i] = unhexField(f[i])
		}
		out = append(out, rowKey(f[0], f[1], f[2], strings.Join(commaItems(f[3]), ","), f[4], f[5]))
	}
	return out
}

// commaItems are the items of s split at commas outside double quotes,
// the empty ones left out.
func commaItems(s string) []string {
	var out []string
	quoted, start := false, 0
	for i := 0; i <= len(s); i++ {
		switch {
		case i < len(s) && s[i] == '"':
			quoted = !quoted
		case i == len(s) || s[i] == ',' && !quoted:
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// hexRows reads the C program's lines: "row" and then each field, a
// string as = and its bytes in hex, a number in decimal.
func hexRows(lines []string) []string {
	var out []string
	for _, l := range lines {
		f := strings.Fields(l)[1:]
		for i := range f {
			f[i] = unhexField(f[i])
		}
		out = append(out, rowKey(f...))
	}
	return out
}

// unhexField is a field of the C program's: a string's bytes, or a number.
func unhexField(f string) string {
	h, ok := strings.CutPrefix(f, "=")
	if !ok {
		return f
	}
	b, err := hex.DecodeString(h)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// groupRows reads the C program's group lines: name, password and gid,
// then the members.
func groupRows(lines []string) []string {
	var out []string
	for _, l := range lines {
		f := strings.Fields(l)[1:]
		for i := range f {
			f[i] = unhexField(f[i])
		}
		out = append(out, rowKey(f[0], f[1], f[2], strings.Join(f[3:], ",")))
	}
	return out
}

// hostsRows reads the C program's hosts lines: the address as inet_ntop
// writes it, the canonical name and the aliases.
func hostsRows(lines []string) []string {
	var out []string
	for _, l := range lines {
		f := strings.Fields(l)[1:]
		for i := range f {
			f[i] = unhexField(f[i])
		}
		out = append(out, rowKey(f[0], f[1], strings.Join(f[2:], ",")))
	}
	return out
}

// exportentRows reads the C program's exports lines: "row", the path and
// the client as getexportent returns them, each a string as = and its bytes
// in hex, and e_flags in hex, read into the options of exportPairs. A
// client getexportent leaves empty, for a path written with none, is *,
// since nfs-utils' client_gettype reads both as every host.
func exportentRows(lines []string) []string {
	var out []string
	for _, l := range lines {
		f := strings.Fields(l)[1:]
		client := unhexField(f[1])
		if client == "" {
			client = anyClient
		}
		flags, err := strconv.ParseUint(f[2], 16, 64)
		if err != nil {
			panic(err)
		}
		var opts []string
		for _, p := range exportPairs {
			set := map[bool]string{true: p.set, false: p.on}
			if p.set == p.on {
				set[false] = p.off
			}
			opts = append(opts, set[flags&p.flag != 0])
		}
		out = append(out, rowKey(unhexField(f[0]), client, strings.Join(opts, ",")))
	}
	return out
}

// execStartRows reads the generator's ExecStart lines: systemd-cryptsetup
// attach and the name, device, key file and options, each in single quotes
// with each % doubled. A key file of "", the one left out, or of -, is
// none, and options of -, or none, are no option, as systemd-cryptsetup
// reads them.
func execStartRows(lines []string) []string {
	var out []string
	for _, l := range lines {
		_, args, _ := strings.Cut(l, " attach ")
		f := singleQuoted(args)
		key, opts := f[2], f[3]
		if key == "" || key == "-" {
			key = "none"
		}
		if opts == "-" || opts == "none" {
			opts = ""
		}
		out = append(out, rowKey(f[0], f[1], key, strings.Join(commaItems(opts), ",")))
	}
	return sortedFor("crypttab", out)
}

// singleQuoted are the single quoted words of s, each %% a %.
func singleQuoted(s string) []string {
	var out []string
	for {
		_, rest, ok := strings.Cut(s, "'")
		if !ok {
			return out
		}
		w, after, _ := strings.Cut(rest, "'")
		out = append(out, strings.ReplaceAll(w, "%%", "%"))
		s = after
	}
}

// readsAPrefix reports got, the rows of a file errata refuses with
// refusal, being the first of want, the rows the tool read: refusal is of a
// double quote left open, which nfs-utils reads on past and errata refuses
// by the owner's decision on #378. Any other refusal is of a line at which
// the tool stops reading too, so got must be all of want.
func readsAPrefix(got, want []string, refusal error) bool {
	open := refusal != nil && strings.Contains(refusal.Error(), "a double quote is left open")
	return open && len(got) <= len(want) && slices.Equal(got, want[:len(got)])
}
