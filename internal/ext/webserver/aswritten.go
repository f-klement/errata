package webserver

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// An include's path is read as path.Join and path.Clean read it, which
// takes a.conf/ for a.conf and nosuch/../a.conf for a.conf. Caddy cleans
// a relative import the same way (filepath.Join), but nginx hands every
// path to the kernel as written, after its prefix, and Caddy an absolute
// one, and the kernel cleans nothing: a path whose last name is empty, .
// or .. names a directory or nothing, and a .. after a name that is no
// directory names nothing. nginx 1.29.8 and Caddy 2.11.9 refuse both
// (#476). asWritten holds the plugin to the path as written there.

// keepsWritten reports whether the server opens written as written:
// nginx always, Caddy for an absolute import.
func (r *reader) keepsWritten(written string) bool {
	return r.s.format == formatNginx || strings.HasPrefix(written, "/")
}

// asWritten is what an include of written reads where the server opens
// it as written and cleaning it would change what it names: the files,
// or the error, with done true. done is false where the cleaned path
// names what the written one does. A path whose last name is empty, . or
// .. is refused whatever comes before it; a pattern ending so reaches its
// directories only through the .. before them, so those are vetted first:
// glob(3) and Go's glob match nothing below a head that is no directory.
func (r *reader) asWritten(at token, written, dir string) (files []wire.File, done bool, err error) {
	parts := strings.Split(written, "/")
	last, head := parts[len(parts)-1], parts[:len(parts)-1]
	dirLast := last == "" || last == "." || last == ".."
	if dirLast && !strings.ContainsAny(written, "*?[") {
		return nil, true, fmt.Errorf("%s: the include names %s, a directory or nothing, which the server refuses to read as a file", at.at(), strconv.Quote(written))
	}
	if err := r.dotDots(at, written, head, dir); err != nil {
		return nil, true, err
	}
	if dirLast {
		files, err := r.dirEnd(at, written, strings.Join(head, "/"), dir)
		return files, true, err
	}
	return nil, false, nil
}

// dotDots is the error, if any, of the first .. among parts, the names of
// written before its last, that dirBefore does not let through.
func (r *reader) dotDots(at token, written string, parts []string, dir string) error {
	for i, p := range parts {
		if p == ".." && strings.Join(parts[:i], "/") != "" {
			if err := r.dirBefore(at, written, strings.Join(parts[:i], "/"), dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// dirEnd is what an include of the pattern written reads, whose last name
// is empty, . or .., under the directory part head: it matches
// directories alone. Go's glob lists no name for such a last name, so
// Caddy reads nothing, but refuses a pattern it cannot read ("syntax error
// in pattern"); glob(3) lists each directory head matches, which nginx
// refuses to read as a file, and reads nothing where none is.
func (r *reader) dirEnd(at token, written, head, dir string) ([]wire.File, error) {
	if r.s.format == formatNginx {
		return nil, r.dirPatternError(at, written, head, dir)
	}
	if _, err := path.Match(written, ""); err != nil {
		return nil, fmt.Errorf("%s: the import pattern %s is malformed, which Caddy refuses", at.at(), strconv.Quote(written))
	}
	return []wire.File{}, nil
}

// dirPatternError is the error of an nginx include of the pattern
// written, which matches the directories head matches: a refusal where a
// file errata was sent shows one, and unknown otherwise.
func (r *reader) dirPatternError(at token, written, head, dir string) error {
	name, err := r.includeName(at, head, dir)
	if err != nil {
		return err
	}
	if strings.ContainsAny(name, "?[") || strings.Contains(path.Dir(name), "*") {
		return &unsent{fmt.Sprintf("%s reads the pattern %s, which matches directories alone, and errata lists a pattern whose one wildcard is a * in its last name", at.at(), written)}
	}
	if d, ok := r.dirMatching(name); ok {
		return fmt.Errorf("%s: the pattern %s matches the directory %s, which nginx's include reads as a file and refuses", at.at(), written, d)
	}
	return &unsent{fmt.Sprintf("%s reads the pattern %s, which matches directories alone: nginx refuses it where one exists and reads nothing where none does, and errata cannot tell which", at.at(), written)}
}

// dirBefore is the error, if any, of the .. after head in written: none
// where a file errata was sent shows head is a directory, a refusal of a
// path where head is a file errata was sent, and unknown otherwise, since
// head may be a directory errata was not sent or nothing at all. A head
// errata cannot name is unknown too, though the cleaned path may come back
// inside a mount.
func (r *reader) dirBefore(at token, written, head, dir string) error {
	if strings.ContainsAny(head, "*?[") {
		return &unsent{fmt.Sprintf("%s reads %s, a pattern with .. after a wildcard, which errata does not expand", at.at(), strconv.Quote(written))}
	}
	name, err := r.includeName(at, head, dir)
	if err != nil {
		return &unsent{fmt.Sprintf("%s reads %s, outside the repository; map its directory to the repository's with mounts", at.at(), written)}
	}
	if r.isDir(name) {
		return nil
	}
	if _, ok := r.x.File(name); ok && !strings.ContainsAny(written, "*?[") {
		return fmt.Errorf("%s: the include %s reads .. after %s, a file, which the server refuses", at.at(), strconv.Quote(written), name)
	}
	return &unsent{fmt.Sprintf("%s reads %s, whose .. follows %s, which no file errata was sent shows is a directory; the server refuses the path where it is none", at.at(), strconv.Quote(written), name)}
}

// isDir reports whether a file errata was sent shows name is a
// directory: the top, or a file under it.
func (r *reader) isDir(name string) bool {
	if name == "." {
		return true
	}
	for _, n := range r.x.Names() {
		if strings.HasPrefix(n, name+"/") {
			return true
		}
	}
	return false
}

// dirMatching is a directory the pattern name, with its one wildcard a *
// in its last name, matches among those a file errata was sent shows, by
// globbed's rule for a name that starts with a dot, and whether there is
// one.
func (r *reader) dirMatching(name string) (string, bool) {
	parent, base := path.Split(name)
	for _, n := range r.x.Names() {
		rest, ok := strings.CutPrefix(n, parent)
		if !ok {
			continue
		}
		d, _, nested := strings.Cut(rest, "/")
		if m, _ := path.Match(base, d); nested && m && globLists(base, d) {
			return parent + d, true
		}
	}
	return "", false
}

// globLists reports whether a pattern whose last name is base lists the
// name d it matches: glob(3) and Caddy match a name that starts with a
// dot only by a pattern whose name starts with one.
func globLists(base, d string) bool {
	return !strings.HasPrefix(d, ".") || strings.HasPrefix(base, ".")
}
