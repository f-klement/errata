package webserver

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

// errNoFile is the error of a request that holds no file, which errata
// never sends for an entry that names one.
var errNoFile = errors.New("errata sent no file; name the server's configuration with file")

// maxDepth is the deepest that includes and imports may nest, and blocks
// within one file: nginx and Caddy have no bound of their own short of
// running out of files or memory, so past it the rule is unknown.
const maxDepth = 64

// maxBlockDepth is the deepest blocks of one file may nest.
const maxBlockDepth = 1000

// read is the tree of the request's files as s's server reads them, from
// the first, the entry's file.
func (s spec) read(files []wire.File) (*tree, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, err
	}
	r := &reader{s: s, x: x, root: files[0]}
	switch s.format {
	case formatNginx:
		return r.nginx()
	case formatCaddy:
		return r.caddy()
	default: // formatHAProxy, since parseSpec takes no other
		return r.haproxy()
	}
}

// reader reads one request: the spec, its files by name, the entry's file
// and the directives counted so far.
type reader struct {
	s     spec
	x     *sent.Files
	root  wire.File
	count counter
}

// checkBytes refuses a file whose lines errata and the server could count
// apart, or whose text a reply cannot carry: one that is not UTF-8, which
// a reply's JSON string would change; one that holds a NUL, which ends a
// C string in nginx and HAProxy; and one with a CR that ends no CRLF,
// which errata counts as a line end and none of the three servers does.
// With bom false it refuses a byte order mark too, which nginx and HAProxy
// read as part of the first word.
func checkBytes(f wire.File, bom bool) error {
	if !utf8.Valid(f.Data) {
		return fmt.Errorf("%s is not UTF-8", f.Path)
	}
	if !bom && strings.HasPrefix(string(f.Data), "\xef\xbb\xbf") {
		return fmt.Errorf("%s starts with a byte order mark, which the server reads as part of its first word", f.Path)
	}
	for i, c := range f.Data {
		switch {
		case c == 0:
			return fmt.Errorf("%s:%d: the file holds a NUL byte", f.Path, lineend.Line(f.Data, i))
		case c == '\r' && (i+1 == len(f.Data) || f.Data[i+1] != '\n'):
			return fmt.Errorf("%s:%d: the file holds a CR that ends no CRLF, which errata counts as a line end and the server does not", f.Path, lineend.Line(f.Data, i))
		}
	}
	return nil
}

// unsent is the error of an include or an import whose files errata was
// not sent, or cannot list: the files may set anything, so what it adds is
// unknown.
type unsent struct{ why string }

func (e *unsent) Error() string { return e.why }

// included is the files an include or an import at t names, written as
// written, in the order the server reads them: dir is the directory a
// relative path starts from, and globs whether the server expands a
// pattern. An *unsent error says the entry did not send what it reads;
// another error that the server refuses the include.
func (r *reader) included(at token, written, dir string) ([]wire.File, error) {
	if r.keepsWritten(written) {
		if files, done, err := r.asWritten(at, written, dir); done {
			return files, err
		}
	}
	name, err := r.includeName(at, written, dir)
	if err != nil {
		return nil, err
	}
	if !strings.ContainsAny(written, "*?[") {
		f, ok := r.x.File(name)
		switch {
		case ok:
			return []wire.File{f}, nil
		case r.s.listed(name):
			return nil, fmt.Errorf("%s reads %s, which is not in the repository, and the server refuses an include of a file that is not there", at.at(), name)
		}
		return nil, &unsent{fmt.Sprintf("%s reads %s, which the entry does not send; add %s to includes", at.at(), name, name)}
	}
	return r.globbed(at, name)
}

// includeName is the repository path written names: from dir when
// relative, through mounts when absolute. A path outside the repository
// that no mount maps is unsent: the server reads it, and errata cannot.
func (r *reader) includeName(at token, written, dir string) (string, error) {
	if written == "" {
		return "", fmt.Errorf("%s: the include names an empty path", at.at())
	}
	if strings.Contains(written, "\\") {
		return "", &unsent{fmt.Sprintf("%s reads %s, a path with a \\, which errata does not read as a path", at.at(), strconv.Quote(written))}
	}
	if strings.HasPrefix(written, "/") {
		name, ok := r.s.mapped(written)
		if !ok {
			return "", &unsent{fmt.Sprintf("%s reads %s, outside the repository; map its directory to the repository's with mounts", at.at(), written)}
		}
		return name, nil
	}
	name, err := sent.Name(dir, written)
	if err != nil {
		return "", &unsent{fmt.Sprintf("%s reads %v", at.at(), err)}
	}
	return name, nil
}

// globbed is the files the pattern name matches among those sent, in
// byte order, as glob(3) and Go's filepath.Glob order them, a * matching no
// name that starts with a dot unless the pattern's name does. errata can
// list them only when includes covers the pattern and its only wildcard
// is a * in the last name. A directory it matches, which a file errata was
// sent under shows, is refused: glob(3) and Go's glob list it, and nginx
// and Caddy refuse to read it as a file.
func (r *reader) globbed(at token, name string) ([]wire.File, error) {
	if err := r.unglobbable(at, name); err != nil {
		return nil, err
	}
	if d, ok := r.dirMatching(name); ok {
		return nil, fmt.Errorf("%s: the pattern %s matches the directory %s, which the server refuses to read as a file", at.at(), name, d)
	}
	_, base := path.Split(name)
	var names []string
	for _, n := range r.x.Names() {
		if ok, _ := path.Match(name, n); ok && globLists(base, path.Base(n)) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	out := make([]wire.File, 0, len(names))
	for _, n := range names {
		f, _ := r.x.File(n)
		out = append(out, f)
	}
	return out, nil
}

// unglobbable is why errata cannot list the files of the pattern name, or
// nil when it can.
func (r *reader) unglobbable(at token, name string) error {
	dir, base := path.Split(name)
	switch {
	case strings.ContainsAny(name, "?["):
		return &unsent{fmt.Sprintf("%s reads the pattern %s, and errata lists a pattern whose one wildcard is *", at.at(), name)}
	case strings.Contains(dir, "*"):
		return &unsent{fmt.Sprintf("%s reads the pattern %s, and errata lists a pattern with a * in its last name alone", at.at(), name)}
	case !r.s.listedPattern(name):
		return &unsent{fmt.Sprintf("%s reads the files of %s, which errata lists only when includes names that pattern or %s", at.at(), name, path.Join(path.Dir(name), "*"))}
	case r.s.format == formatNginx && dotDirs(base):
		return r.dotDirsError(at, name, dir)
	}
	return nil
}

// dotDirs reports whether the pattern base matches . or .., which glob(3)
// lists among a directory's names, so nginx's include reads the directory
// itself, as a file, and stops ("pread() ... failed (21: Is a
// directory)"). glob(3) matches a name starting with a dot only by a
// pattern starting with one, so * matches neither. Go's glob, which
// Caddy's import uses, lists neither.
func dotDirs(base string) bool {
	dot, _ := path.Match(base, ".")
	dotdot, _ := path.Match(base, "..")
	return strings.HasPrefix(base, ".") && (dot || dotdot)
}

// dotDirsError is the error of an nginx include of the pattern name, whose
// last name matches . or .. in the directory dir: nginx refuses it where
// dir exists, which a file errata was sent under it shows, and reads
// nothing where it does not, which errata cannot tell.
func (r *reader) dotDirsError(at token, name, dir string) error {
	for _, n := range r.x.Names() {
		if strings.HasPrefix(n, dir) {
			return fmt.Errorf("%s: the pattern %s matches the directory %s itself, which nginx's include reads as a file and refuses", at.at(), name, strings.TrimSuffix(dir, "/"))
		}
	}
	return &unsent{fmt.Sprintf("%s reads the pattern %s, which matches the directory %s itself where it exists, and nginx refuses that; errata cannot tell whether it exists", at.at(), name, strings.TrimSuffix(dir, "/"))}
}
