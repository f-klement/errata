package proto

import (
	"bytes"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	eproto "github.com/emicklei/proto"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values s's path selects in f, in the file's order. It lexes
// f first, as protoc does, which refuses a file past the tokens maxBytes
// allows, one for every bytesPerToken, or nested past maxDepth, or one
// whose names and strings cost more than maxBytes << joinShift to join;
// then emicklei/proto parses it, and errata reads the model from both. A
// file that does not parse, that protoc refuses, or that the two read
// differently is an error naming the file and the line. So is a value past
// room, the values the request's earlier files left of wire.MaxValues.
func (s spec) read(f wire.File, room int, maxBytes int64) ([]wire.Value, error) {
	model, sc, err := parse(f, maxBytes)
	if err != nil {
		return nil, err
	}
	w := &walk{s: s, src: sc, room: room, values: []wire.Value{}}
	w.top(model)
	return w.values, w.err
}

// parse reads f's model.
func parse(f wire.File, maxBytes int64) (*declared, *src, error) {
	sc := newSrc(f.Path, f.Data)
	toks, err := lex(sc, int(min(maxBytes/bytesPerToken, int64(maxInt))))
	if err == nil {
		err = sc.bounded(toks, maxBytes)
	}
	if err != nil {
		return nil, sc, err
	}
	tree, err := sc.parseTree()
	if err != nil {
		return nil, sc, err
	}
	b := newBuilder(sc, toks)
	model, err := b.build(tree)
	if err == nil {
		err = b.check(model)
	}
	return model, sc, err
}

// maxInt is the largest int.
const maxInt = int(^uint(0) >> 1)

// parseTree parses the file with emicklei/proto. A panic in it is an error
// as much as an error it returns is: the file is unknown, not the run.
func (s *src) parseTree() (tree *eproto.Proto, err error) {
	defer func() {
		if r := recover(); r != nil {
			tree, err = nil, s.errorf(0, "emicklei/proto stops reading the file: %v", r)
		}
	}()
	tree, err = parseWith(bytes.NewReader(s.data))
	if err != nil {
		return nil, s.parseError(err)
	}
	return tree, nil
}

// parseWith parses a file with emicklei/proto; a test sets a parser that
// panics.
var parseWith = func(r io.Reader) (*eproto.Proto, error) { return eproto.NewParser(r).Parse() }

// where finds the line and the column emicklei/proto names in an error, as
// <input>:3:14.
var where = regexp.MustCompile(`<input>:(\d+):(\d+)`)

// parseError is err, from emicklei/proto, at the line errata counts for
// the place it names: emicklei/proto counts lines at each line feed and
// columns in characters, and errata counts lines at a carriage return too.
// An error that names no place is on the file's first line.
func (s *src) parseError(err error) error {
	msg := err.Error()
	m := where.FindStringSubmatchIndex(msg)
	if m == nil {
		return s.errorf(0, "emicklei/proto does not parse it: %s", msg)
	}
	line, _ := strconv.Atoi(msg[m[2]:m[3]])
	col, _ := strconv.Atoi(msg[m[4]:m[5]])
	text := strings.TrimLeft(msg[:m[0]]+msg[m[1]:], " :=")
	return s.errorf(s.offset(line, col), "emicklei/proto does not parse it: %s", text)
}

// offset is the byte at line and col as emicklei/proto counts them, both
// from 1.
func (s *src) offset(line, col int) int {
	off := 0
	for ; line > 1; line-- {
		next := bytes.IndexByte(s.data[off:], '\n')
		if next < 0 {
			return len(s.data)
		}
		off += next + 1
	}
	for ; col > 1 && off < len(s.data); col-- {
		_, n := utf8.DecodeRune(s.data[off:])
		off += n
	}
	return off
}
