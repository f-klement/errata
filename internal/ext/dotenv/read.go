package dotenv

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// binding is one key a loader sets, as it holds it once it has read the
// whole file: the last value the file gives the key, at the line of that
// key.
type binding struct {
	key     string
	line    int
	text    string // the value the loader holds
	written string // the value as the file writes it, its quotes taken off
	literal bool   // the value is the same whatever the environment holds
}

// lineError is a file the loader refuses, or one errata cannot vouch for,
// at a line of it; line 0 is the file as a whole.
type lineError struct {
	line int
	msg  string
}

func (e *lineError) Error() string { return e.msg }

// errAt is a lineError at line.
func errAt(line int, format string, args ...any) error {
	return &lineError{line: line, msg: fmt.Sprintf(format, args...)}
}

// bytesPerLine is the bytes of max_bytes each line of a file needs. A
// binding the plugin holds costs about 120 bytes beside its text, so a file
// may hold one line for every 16 bytes of max_bytes, 2097152 at the
// default, and the plugin stays near 8 times max_bytes.
const bytesPerLine = 16

// workPerByte is the work, in bytes scanned and written, a read may spend
// for each byte of max_bytes. A real file costs about 2 bytes of work for
// each of its bytes; what passes 16 is a file whose quotes open and never
// close on line after line, or whose references expand without end, which
// its loader too would take time or memory without bound to read.
const workPerByte = 16

// read is the values s names in f: each key the dialect's loader sets, or
// the one s names, at the line of its key. A file the loader refuses, one
// whose line it skips, and one errata cannot read as the loader would are
// errors naming the file and the line; so is a value past room, the values
// the request's earlier files left of wire.MaxValues. Each value takes its
// bytes from left, as within does.
func (s spec) read(f wire.File, maxBytes int64, room int, left *reply) ([]wire.Value, error) {
	bs, err := s.bindings(f.Data, maxBytes)
	if err != nil {
		var le *lineError
		if errors.As(err, &le) && le.line > 0 {
			return nil, fmt.Errorf("%s:%d: %s", f.Path, le.line, le.msg)
		}
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	out := []wire.Value{}
	for _, b := range bs {
		if s.name != nil && b.key != *s.name {
			continue
		}
		if len(out) == room {
			return nil, fmt.Errorf("%s:%d: the files hold more than %d values, the limit; name a key or narrow the files", f.Path, b.line, wire.MaxValues)
		}
		v, err := left.within(b, f.Path)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", f.Path, b.line, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// reply is what the values of a reply may still hold, in bytes counted as
// errata counts them against max_bytes: each value's text and its key.
type reply struct {
	left, maxBytes int64
}

// newReply is the room of a reply whose values hold at most maxBytes.
func newReply(maxBytes int64) *reply { return &reply{left: maxBytes, maxBytes: maxBytes} }

// within is b as the reply carries it, its bytes taken from r. A literal
// value that does not fit is carried as the file writes it, not literal:
// the loader holds it, but errata would refuse the whole reply. One that
// does not fit even so is refused.
func (r *reply) within(b binding, path string) (wire.Value, error) {
	if b.literal && int64(len(b.key)+len(b.text)) > r.left {
		b.literal = false
	}
	v := b.value(path)
	if r.left -= int64(len(b.key) + len(*v.Text)); r.left < 0 {
		return wire.Value{}, fmt.Errorf("the values hold more than max_bytes, %d bytes, in all, counting each key, even with the values past it as the files write them; raise max_bytes", r.maxBytes)
	}
	return v, nil
}

// value is b as a reply carries it: the value the loader holds, or the
// value as the file writes it, marked not literal.
func (b binding) value(path string) wire.Value {
	key, text := b.key, b.text
	if !b.literal {
		text = b.written
	}
	return wire.Value{Text: &text, File: path, Line: b.line, Key: &key, NotLiteral: !b.literal}
}

// bindings reads data as s's dialect reads it, and returns what the
// loader holds, one binding for each key, in the order of their lines.
func (s spec) bindings(data []byte, maxBytes int64) ([]binding, error) {
	text, err := s.prepare(data, maxBytes)
	if err != nil {
		return nil, err
	}
	b := &budget{left: maxBytes * workPerByte, maxValue: maxBytes}
	var bs []binding
	switch s.dialect {
	case dialectNode:
		bs, err = readNode(text, s.expand, b)
	case dialectVite:
		bs, err = readVite(text, b)
	case dialectPython:
		bs, err = readPython(text, s.expand, b)
	default:
		bs, err = readRuby(text, b)
	}
	slices.SortFunc(bs, func(x, y binding) int { return cmp.Compare(x.line, y.line) })
	return bs, err
}

// prepare is data as the dialect's loader reads it: every line end one LF,
// as all four turn a CRLF and a lone CR into one, so a line of the text is
// the line errata counts. A file that is not UTF-8 is refused, since node
// reads each bad byte as U+FFFD and python and ruby refuse it, and so is a
// file that holds a NUL, which no environment holds. Ruby drops a
// byte order mark; the others keep it. Node and Vite end a line at U+2028
// and U+2029 too, which the plugin does not, so a file that holds one is
// refused there. So is a file of more lines than bytesPerLine allows.
func (s spec) prepare(data []byte, maxBytes int64) (string, error) {
	if !utf8.Valid(data) {
		return "", errAt(line(data, invalidAt(data)), "the file is not UTF-8, and %s reads text", dialectLoader(s.dialect))
	}
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return "", errAt(line(data, i), "a NUL byte, at which process.env cuts a value and which os.environ and ruby's ENV refuse")
	}
	if s.dialect == dialectRuby {
		data = bytes.TrimPrefix(data, []byte("\ufeff"))
	}
	if s.dialect == dialectNode || s.dialect == dialectVite {
		if i := bytes.IndexAny(data, "\u2028\u2029"); i >= 0 {
			return "", errAt(line(data, i), "a line or paragraph separator, U+2028 or U+2029, which %s reads as a line end and errata does not", dialectLoader(s.dialect))
		}
	}
	text := string(lineend.Fold(data))
	if n := int64(strings.Count(text, "\n")) + 1; n > maxBytes/bytesPerLine {
		return "", fmt.Errorf("the file has %d lines, more than the %d that max_bytes %d allows, one for every %d bytes; raise max_bytes", n, maxBytes/bytesPerLine, maxBytes, bytesPerLine)
	}
	return text, nil
}

// invalidAt is the offset of the first byte of data that is not UTF-8.
func invalidAt(data []byte) int {
	for i := 0; i < len(data); {
		r, n := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && n == 1 {
			return i
		}
		i += n
	}
	return len(data)
}

// line is the line of data's byte at off, as errata counts lines.
func line(data []byte, off int) int { return lineend.Line(data, off) }

// lines counts the lines of a text whose line ends are LF alone, for
// offsets that mostly come in order.
type lines struct {
	text string
	off  int // the offset counted to
	n    int // the line of off
}

func newLines(text string) *lines { return &lines{text: text, n: 1} }

// at is the line of the byte at off, from 1.
func (l *lines) at(off int) int {
	if off < l.off {
		l.off, l.n = 0, 1
	}
	l.n += strings.Count(l.text[l.off:off], "\n")
	l.off = off
	return l.n
}

// budget is the work a read may still spend, and the longest value it may
// build, so a file whose references grow without end, or a quote that
// never closes on line after line, is refused before it costs more.
type budget struct {
	left     int64
	maxValue int64
}

// spend takes n bytes of work from the budget, and refuses past it.
func (b *budget) spend(n int) error {
	b.left -= int64(n)
	if b.left < 0 {
		return fmt.Errorf("reading the file costs more than %d times max_bytes of work, the limit; a quote that opens and does not close, or references that expand without end, cost that much", workPerByte)
	}
	return nil
}

// value refuses a value longer than max_bytes, at the line of its key.
func (b *budget) value(line int, v string) error { return b.length(line, len(v)) }

// length refuses a value of n bytes when n is more than max_bytes, at the
// line of its key.
func (b *budget) length(line, n int) error {
	if int64(n) > b.maxValue {
		return errAt(line, "the value expands to more than max_bytes, %d bytes", b.maxValue)
	}
	return nil
}

// keep holds the last binding of each key, in the order the keys are first
// set, as each loader's object, dict or hash keeps them.
type keep struct {
	order []string
	by    map[string]binding
}

func newKeep() *keep { return &keep{by: map[string]binding{}} }

// set gives key the binding b, the key's last.
func (k *keep) set(b binding) {
	if _, ok := k.by[b.key]; !ok {
		k.order = append(k.order, b.key)
	}
	k.by[b.key] = b
}

// all is each key's last binding, in the order the keys were first set.
func (k *keep) all() []binding {
	out := make([]binding, len(k.order))
	for i, key := range k.order {
		out[i] = k.by[key]
	}
	return out
}
