package table

import (
	"bytes"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// The exports dialect, as nfs-utils 2.8 reads /etc/exports and the
// .exports files of /etc/exports.d: getexportent (support/nfs/exports.c)
// over the words xgettok reads (support/nfs/xio.c), ported here step for
// step, since nfs-utils reads the file as a stream of words, not of lines.
//
// A word runs to C's white space or a NUL outside double quotes, which are
// dropped; each \ooo of a value below 256 is the byte it writes, and a NUL
// so written ends the word as C reads it. A \ right before a LF joins the
// next line, as one space, the spaces and tabs after it gone. Between the
// words of an export only spaces, tabs and NULs are skipped, and a # there
// starts a comment to the end of the line; any other white space there
// ends the export's clients, the word after it starting the next client of
// the same export. Before a path LFs are skipped too, and a path that
// starts at other white space, or is no byte at all, is where nfs-utils
// stops reading the file.
//
// An export is a path and clients, each a host, a network, a wildcard or
// an @netgroup with its options in parentheses. A word that starts with -
// where a client would start adds to the default options, and the word
// after it is the client whatever it starts with, or the client * when the
// export's clients end there. Each client is one row of path, client and
// options, the defaults then its own; a client written as (options) alone,
// and a path with no client, are the client * too, every host. nfs-utils
// stops reading the file at an option list without its ) at the end of the
// word, an option it does not know, and a word longer than its buffer, and
// so does errata, unless the engine of a template writes the word. errata
// refuses a double quote left open at a line end, across which nfs-utils
// reads on in a file its author did not write, and at the end of the file;
// in a line the engine writes the quote ends at the line end.

// Word buffers of getexportent: e_path's NFS_MAXPATHLEN+1, 1025 bytes, for
// a path (nfs-utils 2.8.3, nfslib.h and nfs_prot.h), 512 for a client.
const (
	pathBuffer   = 1025
	clientBuffer = 512
)

// readExports reads an exports file into rows, as getexportent does.
func readExports(data []byte, m *core.Meter, mk *marker, visit func(row) error) error {
	x, err := newXReader(data, m, mk)
	if err != nil {
		return err
	}
	e := export{m: m, visit: visit}
	var exp cell
	for first := true; ; first = false {
		ok, done, err := e.next(x, &exp, first)
		if done || err != nil {
			return err
		}
		if err := e.client(x, &exp, ok); err != nil {
			return err
		}
	}
}

// next reads into exp the word of the next client, as getexportent does:
// once the clients of an export end, and first, the next export's path,
// then the word. It reports how the word was read, and the end of what
// nfs-utils reads of the file.
func (e *export) next(x *xreader, exp *cell, first bool) (ok int, done bool, err error) {
	if !first {
		if ok, err = x.word(exp, clientBuffer); ok != 0 || err != nil {
			return ok, false, err
		}
	}
	if done, err = e.start(x); done || err != nil {
		return 0, done, err
	}
	ok, err = x.word(exp, clientBuffer)
	return ok, false, err
}

// start reads the path of the next export, with no default option yet, and
// reports the end of the file, or of what nfs-utils reads of it.
func (e *export) start(x *xreader) (bool, error) {
	e.defaults = e.defaults[:0]
	x.skip(" \t\n")
	at := x.at()
	ok, err := x.word(&e.path, pathBuffer)
	switch {
	case err != nil:
		return true, err
	case ok == 0 && at < len(x.data) && !x.varies(at):
		return true, core.LineError(x.line(at), "the path is empty, at which nfs-utils stops reading the file")
	}
	return ok == 0, nil
}

// client visits the row of the client word exp, read as ok says: a word
// that starts with -, whose options add to the defaults, and then the next
// word, or the client * when the export's clients end there. As in
// getexportent, exp keeps the last word read, and the test for - reads it
// even when no word was read, so a - word read last before an export's end
// is read again as its defaults.
func (e *export) client(x *xreader, exp *cell, ok int) error {
	if c := cString(exp.text); len(c) > 0 && c[0] == '-' {
		opts, err := options(*exp, c[1:])
		if err != nil {
			return err
		}
		// Each row copies the defaults (emit), so they grow in place.
		e.defaults = append(e.defaults, opts...)
		if ok, err = x.word(exp, clientBuffer); err != nil {
			return err
		}
	}
	w := *exp
	if ok == 0 {
		// getexportent empties exp for the client every host.
		exp.text, w = nil, sub(e.path, nil)
	}
	name, own, err := client(w)
	if err != nil {
		return err
	}
	return e.emit(name, own)
}

// export is one export's path and the default options its words set so
// far, and where its rows go.
type export struct {
	m        *core.Meter
	visit    func(row) error
	path     cell
	defaults []cell
}

// xreader reads the bytes of an exports file as nfs-utils' XFILE does,
// with the line and the marks of each byte's line.
type xreader struct {
	data []byte
	off  int
	// back holds the bytes put back that are not the bytes before off, the
	// last put back first, as glibc's ungetc keeps them.
	back []int
	// starts is the offset each line starts at, and marks its marks.
	starts []int
	marks  []*marker
	mk     *marker
}

// newXReader is the reader of data, charging m for each line and marking
// each as mk does. It reads each line end core reads, a CRLF and a lone CR
// too, as the LF nfs-utils reads, as every reader of errata ends a line.
func newXReader(data []byte, m *core.Meter, mk *marker) (*xreader, error) {
	x := &xreader{mk: mk}
	err := eachLine(data, m, func(n int, line []byte, ended bool) error {
		if err := mk.line(n, line); err != nil {
			return err
		}
		x.starts = append(x.starts, len(x.data))
		x.marks = append(x.marks, &marker{computed: mk.computed, varies: mk.varies})
		x.data = append(x.data, line...)
		if ended {
			x.data = append(x.data, '\n')
		}
		return nil
	})
	return x, err
}

// eof is getc's end of the file.
const eof = -1

// getc is the next byte, or eof.
func (x *xreader) getc() int {
	if n := len(x.back); n > 0 {
		c := x.back[n-1]
		x.back = x.back[:n-1]
		return c
	}
	if x.off == len(x.data) {
		return eof
	}
	x.off++
	return int(x.data[x.off-1])
}

// ungetc puts c back, unless it is eof.
func (x *xreader) ungetc(c int) {
	switch {
	case c == eof:
	case len(x.back) == 0 && x.off > 0 && int(x.data[x.off-1]) == c:
		x.off--
	default:
		x.back = append(x.back, c)
	}
}

// xgetc is xio.c's: the next byte, but a space for a \ right before a LF,
// the spaces and tabs after the LF skipped.
func (x *xreader) xgetc() int {
	c := x.getc()
	if c != '\\' {
		return c
	}
	if c = x.getc(); c != '\n' {
		x.ungetc(c)
		return '\\'
	}
	for c = x.getc(); c == ' ' || c == '\t'; c = x.getc() {
	}
	x.ungetc(c)
	return ' '
}

// skip is xskip: it skips the bytes of set and NULs, which C's strchr
// finds in any set, and a comment from a # to the end of its line.
func (x *xreader) skip(set string) {
	c := x.xgetc()
	for c != eof {
		if c == '#' {
			c = x.skipComment()
		}
		if c == eof || c != 0 && !strings.ContainsRune(set, rune(c)) { //nolint:gosec // c is a byte getc read, eof is ruled out before it
			break
		}
		c = x.xgetc()
	}
	x.ungetc(c)
}

// skipComment reads to the end of the line, joins and all, and returns its
// LF, or eof.
func (x *xreader) skipComment() int {
	c := x.getc()
	for c != eof && c != '\n' {
		c = x.getc()
	}
	return c
}

// word reads into w the next word of a client or a path, after the spaces
// and tabs before a client, as getexport and xgettok do, in a buffer of
// size bytes: ok is 1 for a word and 0 for none, which leaves w as it was.
// A word too long for the buffer, and a double quote left open, are
// refused, as the package comment says.
func (x *xreader) word(w *cell, size int) (ok int, err error) {
	if size == clientBuffer {
		x.skip(" \t")
	}
	start := x.at()
	tok, c, quoted, err := x.token(start, size)
	if c == '\n' {
		x.ungetc(c)
	}
	if err == nil && !x.varies(start) {
		err = tokenFault(x.line(start), tok, size, quoted && c == eof)
	}
	if err != nil || len(tok) == 0 {
		return 0, err
	}
	*w = x.cellAt(tok, start)
	return 1, nil
}

// token is the bytes of the word that starts at offset start, read as
// xgettok reads them in a buffer of size bytes, the byte that ended it,
// and whether it ended inside double quotes. A quote left open at a line
// end is refused there, but in a line the engine writes, where it ends the
// word.
func (x *xreader) token(start, size int) (tok []byte, c int, quoted bool, err error) {
	for len(tok) < size {
		if c = x.xgetc(); endsWord(c, quoted) {
			break
		}
		if c == '"' {
			quoted = !quoted
			continue
		}
		if c == '\n' {
			if !x.varies(start) {
				err = core.LineError(x.line(x.off-1), "a double quote is left open at the line end, where nfs-utils reads on into the next line")
			}
			break
		}
		tok = unescapeTail(append(tok, byte(c))) //nolint:gosec // c is a byte getc read, endsWord ruled out eof
	}
	return tok, c, quoted, err
}

// endsWord reports c, read inside double quotes or not, ending a word: the
// end of the file, or outside quotes white space or a NUL.
func endsWord(c int, quoted bool) bool {
	return c == eof || !quoted && (c == 0 || isCSpace(rune(c))) //nolint:gosec // c is a byte getc read, eof is ruled out before it
}

// tokenFault is the refusal of tok, a word of a buffer of size bytes that
// starts on line n and ends inside a quote at the end of the file or not
// (open): a quote left open there, and a word too long for the buffer.
func tokenFault(n int, tok []byte, size int, open bool) error {
	switch {
	case open:
		return core.LineError(n, "a double quote is left open at the end of the file")
	case len(tok) >= size:
		return core.LineError(n, "a word is longer than the %d bytes nfs-utils reads, at which it stops reading the file", size-1)
	}
	return nil
}

// unescapeTail is tok with a \ooo it ends with, of a value below 256,
// replaced by the byte it writes, as xgettok decodes each word as it reads
// it.
func unescapeTail(tok []byte) []byte {
	n := len(tok)
	if n < 4 || tok[n-4] != '\\' || tok[n-3] > '3' {
		return tok
	}
	if v, ok := octal(tok[n-3:]); ok {
		return append(tok[:n-4], v)
	}
	return tok
}

// cString is b as C reads it: up to its first NUL.
func cString(b []byte) []byte {
	before, _, _ := bytes.Cut(b, []byte{0})
	return before
}

// at is the offset of the next byte read, past any put back.
func (x *xreader) at() int { return x.off - len(x.back) }

// line is the line of the byte at off.
func (x *xreader) line(off int) int {
	i, found := slices.BinarySearch(x.starts, off)
	if !found {
		i--
	}
	return max(i, 0) + 1
}

// varies reports whether the engine of a template writes the line of the
// byte at off.
func (x *xreader) varies(off int) bool { return x.markOf(off).varies }

// markOf is the marker of the line of the byte at off.
func (x *xreader) markOf(off int) *marker {
	if len(x.marks) == 0 {
		return x.mk
	}
	return x.marks[x.line(off)-1]
}

// cellAt is a cell of text, a word that starts at offset off, as C reads
// it, with the marks of its line.
func (x *xreader) cellAt(text []byte, off int) cell {
	return x.markOf(off).cell(cString(text), x.line(off))
}

// emit visits the row of one client of the export, whose options are the
// defaults and then its own, charging the meter for its cells before it
// makes them: the defaults are copied for each client.
func (e *export) emit(name cell, own []cell) error {
	if err := e.m.Charge(cellWork * (2 + len(e.defaults) + len(own))); err != nil {
		return err
	}
	return e.visit(row{{e.path}, {name}, append(slices.Clip(e.defaults), own...)})
}

// client is the name of the client w writes, * when it writes none or w is
// empty, and its options: the items in the parentheses after the name,
// which must end the word.
func client(w cell) (name cell, own []cell, err error) {
	i := bytes.IndexByte(w.text, '(')
	switch {
	case len(w.text) == 0:
		return anyHost(w), nil, nil
	case i < 0:
		return w, nil, nil
	}
	name = sub(w, w.text[:i])
	if i == 0 {
		name = anyHost(w)
	}
	inner := w.text[i+1:]
	if j := bytes.IndexByte(inner, ')'); (j < 0 || j != len(inner)-1) && !w.varies {
		return name, nil, core.LineError(w.line, "the client %s has no ) at the end of its options, at which nfs-utils stops reading the file", core.Quote(string(w.text)))
	}
	opts, err := options(w, bytes.TrimSuffix(inner, []byte(")")))
	return name, opts, err
}

// options are the items of text, an option list of w, as nfs-utils'
// parseopts reads them: split at commas, but for a comma before a digit
// in a squash_uids or squash_gids list, which parsesquash reads on over;
// a trailing comma ends the list, and an empty item before it is an
// option parseopts does not know. Each is an option it knows, with a
// value it reads. A template's list the engine writes is split at every
// comma and not checked.
func options(w cell, text []byte) ([]cell, error) {
	if w.varies {
		return listItems(w, text, listPlain), nil
	}
	var opts []cell
	for i := 0; i < len(text); {
		end := optionEnd(text, i)
		o := text[i:end]
		if fault := optionFault(string(o)); fault != "" {
			return nil, core.LineError(w.line, "the option %s %s, at which nfs-utils stops reading the file", core.Quote(string(o)), fault)
		}
		opts = append(opts, sub(w, o))
		i = end + 1
	}
	return opts, nil
}

// optionEnd is where the option of text that starts at i ends: at a comma,
// but for one a digit follows in a squash list.
func optionEnd(text []byte, i int) int {
	squash := bytes.HasPrefix(text[i:], []byte("squash_uids=")) || bytes.HasPrefix(text[i:], []byte("squash_gids="))
	for j := i; j < len(text); j++ {
		if text[j] == ',' && (!squash || j+1 == len(text) || !isDigit(text[j+1])) {
			return j
		}
	}
	return len(text)
}

// isDigit reports a decimal digit.
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// optionFault is why parseopts refuses the option o, "" when it reads it:
// a keyword of exportOptions, or a key of exportKeys with = and a value
// the key's test takes.
func optionFault(o string) string {
	if slices.Contains(exportOptions, o) {
		return ""
	}
	key, value, found := strings.Cut(o, "=")
	test, known := exportKeys[key]
	switch {
	case !found || !known:
		return "is none nfs-utils knows"
	case test != nil && !test(value):
		return "has a value nfs-utils does not read"
	}
	return ""
}

// exportOptions and exportKeys are the options nfs-utils' parseopts
// reads (support/nfs/exports.c), the keywords alone and the keys that
// take a value, each with the test of the values it reads, nil for a
// value errata does not check.
var (
	exportOptions = []string{
		"ro", "rw", "secure", "insecure", "sync", "async", "wdelay", "no_wdelay", "hide", "nohide",
		"crossmnt", "nocrossmnt", "subtree_check", "no_subtree_check", "root_squash", "no_root_squash",
		"all_squash", "no_all_squash", "secure_locks", "insecure_locks", "auth_nlm", "no_auth_nlm",
		"acl", "no_acl", "mountpoint", "mp", "nordirplus", "security_label", "pnfs", "no_pnfs", "sign_fh",
	}
	exportKeys = map[string]func(string) bool{
		"anonuid": decimal, "anongid": decimal, "fsid": fsid,
		"sec":        oneOf(":", "krb5", "krb5i", "krb5p", "unix", "sys", "null", "none"),
		"xprtsec":    oneOf(":", "none", "tls", "mtls"),
		"reexport":   oneOf("", "auto-fsidnum", "predefined-fsidnum", "none"),
		"mountpoint": nil, "mp": nil, "refer": nil, "replicas": nil, "squash_uids": nil, "squash_gids": nil,
	}
)

// decimal reports a value strtol reads whole in base 10, as anonuid= and
// anongid= take it: white space, a sign, and at least one digit, with
// nothing after them.
func decimal(v string) bool {
	_, digits, rest := splitNumber(bytes.TrimLeft([]byte(v), cSpace))
	return len(digits) > 0 && len(rest) == 0
}

// fsid reports a value fsid= takes: root, a number strtoul reads whole in
// base 0, or a UUID, which nfs-utils' valid_uuid reads as any text of 32
// hex digits.
func fsid(v string) bool {
	if v == "root" || cNumber(v) {
		return true
	}
	hex := 0
	for _, c := range []byte(v) {
		if isHex(c) {
			hex++
		}
	}
	return hex == 32
}

// cNumber reports a value strtoul reads whole in base 0: after white
// space and a sign, 0x and hex digits, 0 and octal digits, or decimal
// digits.
func cNumber(v string) bool {
	b := bytes.TrimLeft([]byte(v), cSpace)
	if len(b) > 0 && (b[0] == '+' || b[0] == '-') {
		b = b[1:]
	}
	b, digit := cBase(b)
	return len(b) > 0 && !slices.ContainsFunc(b, func(c byte) bool { return !digit(c) })
}

// cBase is b, the digits of a number strtoul reads in base 0, without
// its 0x, and the test of its digits: hex after 0x, octal after a 0,
// decimal otherwise.
func cBase(b []byte) ([]byte, func(byte) bool) {
	switch {
	case bytes.HasPrefix(b, []byte("0x")) || bytes.HasPrefix(b, []byte("0X")):
		return b[2:], isHex
	case len(b) > 0 && b[0] == '0':
		return b, isOctal
	}
	return b, isDigit
}

// isHex reports a hex digit.
func isHex(c byte) bool { return isDigit(c) || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' }

// oneOf is the test of a value whose parts, split at sep, or the whole
// value when sep is "", are each one of words.
func oneOf(sep string, words ...string) func(string) bool {
	return func(v string) bool {
		parts := []string{v}
		if sep != "" {
			parts = strings.Split(v, sep)
		}
		for _, p := range parts {
			if !slices.Contains(words, p) {
				return false
			}
		}
		return true
	}
}

// anyHost is the client * at the line of c: every host, which nfs-utils
// reads for a client that names none.
func anyHost(c cell) cell { return sub(c, []byte(anyClient)) }

// anyClient is the client that names every host.
const anyClient = "*"
