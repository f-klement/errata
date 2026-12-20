package taskrunner

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// found is a value a file gives: where it is, its text, whether that text
// is what the tool takes or only what the file wrote, and the condition
// under which it holds, empty when it always does.
type found struct {
	file      string
	line      int
	text      string
	literal   bool
	condition string
}

// wire is the value as an extract reply carries it.
func (f found) wire() wire.Value {
	text := f.text
	v := wire.Value{Text: &text, File: f.file, Line: f.line, NotLiteral: !f.literal}
	if f.condition != "" {
		c := f.condition
		v.Condition = &c
	}
	return v
}

// tree is the files of one request by their clean names (sent.Index),
// which a file's import or include is looked up in.
type tree struct{ *sent.Files }

// file is the file a path names that a file at from imports or includes,
// written relative to dir: an error for a path outside the repository,
// such as an absolute one or one whose .. names climb above the root, and
// for one the request does not hold, which makes the rule unknown.
func (t tree) file(from string, line int, dir, written string) (wire.File, error) {
	if err := expands(written); err != nil {
		return wire.File{}, fmt.Errorf("%s:%d: %w", from, line, err)
	}
	f, err := t.Resolve(dir, written)
	var ns *sent.NotSent
	switch {
	case errors.As(err, &ns):
		return wire.File{}, notSent(from, line, ns)
	case err != nil:
		return wire.File{}, fmt.Errorf("%s:%d: %w", from, line, err)
	}
	return f, nil
}

// notSent wraps ns, the error of a file a file at from reads at line and
// the request does not hold. Whether the file is there errata alone could
// say, and the entry did not send it, so the rule is unknown.
func notSent(from string, line int, ns *sent.NotSent) error {
	return fmt.Errorf("%s:%d: it reads %w; list it under files and context", from, line, ns)
}

// inside is the clean name of written relative to dir, or an error when
// expands refuses it or it leaves the repository (sent.Name).
func inside(dir, written string) (string, error) {
	if err := expands(written); err != nil {
		return "", err
	}
	return sent.Name(dir, written)
}

// expands is the error of a path errata cannot name a file by: an empty
// one, and one the tool may expand, as a leading ~ or a \.
func expands(written string) error {
	if written == "" {
		return errors.New("the path it reads is empty")
	}
	if strings.HasPrefix(written, "~") || strings.Contains(written, "\\") {
		return fmt.Errorf("the path %s starts with ~ or holds a \\, which the tool may read as a file outside the repository, which errata never reads", strconv.Quote(written))
	}
	return nil
}

// read is the values s reads in each file of files, the request's, that
// context does not name, in the files' order.
func (s spec) read(files []wire.File) ([]wire.Value, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, err
	}
	t := tree{x}
	for _, c := range s.context {
		if _, ok := t.File(c); !ok {
			return nil, fmt.Errorf("context names %s, which is none of the entry's files; list it under file or files too", strconv.Quote(c))
		}
	}
	values := []wire.Value{}
	names := x.Names()
	for i, f := range files {
		if slices.Contains(s.context, names[i]) {
			continue
		}
		vs, err := s.readRoot(t, f)
		if err != nil {
			return nil, err
		}
		for _, v := range vs {
			values = append(values, v.wire())
		}
	}
	return values, nil
}

// readRoot is the values s reads in root, a file its tool starts from,
// with the files t holds for its imports and includes.
func (s spec) readRoot(t tree, root wire.File) ([]found, error) {
	switch s.format {
	case formatJust:
		return readJust(s, t, root)
	case formatTask:
		return readTask(s, t, root)
	default:
		return readNinja(s, t, root)
	}
}

// dirOf is the directory of a clean path, "." for one at the root.
func dirOf(name string) string { return path.Dir(path.Clean(name)) }

// lineAt is the line, counted from 1 as errata counts lines, that holds
// byte off of data, or the last line for an offset past its end.
func lineAt(data []byte, off int) int {
	return lineend.Line(data, min(max(off, 0), len(data)))
}

// checkBytes refuses a file whose lines errata and the tool could count
// apart, or whose text a reply cannot carry: one that is not UTF-8, which
// a reply's JSON string would change, or that holds a NUL, which ninja
// reads as the end of the file, or a CR that ends no CRLF, which errata
// counts as a line end and none of the three tools does.
func checkBytes(f wire.File) error {
	if !utf8.Valid(f.Data) {
		return fmt.Errorf("%s is not UTF-8", f.Path)
	}
	for i, c := range f.Data {
		switch {
		case c == 0:
			return fmt.Errorf("%s:%d: the file holds a NUL byte", f.Path, lineAt(f.Data, i))
		case c == '\r' && (i+1 == len(f.Data) || f.Data[i+1] != '\n'):
			return fmt.Errorf("%s:%d: the file holds a CR that ends no CRLF, which errata counts as a line end and the tool does not", f.Path, lineAt(f.Data, i))
		}
	}
	return nil
}
