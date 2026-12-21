package webserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// format is the server whose configuration a spec reads.
type format string

const (
	formatNginx   format = "nginx"
	formatCaddy   format = "caddy"
	formatHAProxy format = "haproxy"
)

// mount maps an absolute directory the files name to a directory of the
// repository.
type mount struct {
	abs, dir string
}

// spec is one entry of the webserver kind: the server, the path, the
// files includes and imports may read, from the top of the repository,
// and the mounts.
type spec struct {
	format   format
	path     string
	sel      selector
	includes []string
	mounts   []mount
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Format   *string          `json:"format"`
	Path     *string          `json:"path"`
	Includes []string         `json:"includes,omitempty"`
	Mounts   *[]wire.KeyValue `json:"mounts,omitempty"`
}

// maxIncludes is the most entries includes may hold: each is a path errata
// checks when the config loads, and its searches name at most
// wire.MaxCandidates paths together.
const maxIncludes = 64

// maxMounts is the most mounts a spec may give.
const maxMounts = 64

// includeBytes are the bytes an entry of includes may not hold: ? [ ] are
// glob syntax a files: key reads and a search's pattern does not, and
// { } , are the bytes errata refuses in a root it searches.
const includeBytes = "?[]{},"

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	f, err := specFormat(r.Format)
	if err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is required: the directives to read, such as http.server.listen[0]")
	}
	sel, err := parsePath(*r.Path)
	if err != nil {
		return spec{}, err
	}
	s := spec{format: f, path: *r.Path, sel: sel}
	if err := s.readFiles(r); err != nil {
		return spec{}, err
	}
	return s, nil
}

// specFormat is the format a spec names, required and one of three.
func specFormat(f *string) (format, error) {
	if f == nil {
		return "", errors.New("format is required: nginx, caddy or haproxy, the server whose configuration the entry reads")
	}
	if !slices.Contains([]format{formatNginx, formatCaddy, formatHAProxy}, format(*f)) {
		return "", fmt.Errorf("format is %s, none of nginx, caddy and haproxy", strconv.Quote(*f))
	}
	return format(*f), nil
}

// readFiles reads the spec's includes and mounts into s, which an haproxy
// entry takes none of.
func (s *spec) readFiles(r rawSpec) error {
	if s.format == formatHAProxy && (r.Includes != nil || r.Mounts != nil) {
		return errors.New("HAProxy reads no other file from its configuration, so an haproxy entry takes no includes and no mounts")
	}
	if err := checkIncludes(r.Includes); err != nil {
		return err
	}
	s.includes = r.Includes
	if r.Mounts == nil {
		return nil
	}
	var err error
	s.mounts, err = parseMounts(*r.Mounts)
	return err
}

// checkIncludes refuses includes that errata cannot search as written: more
// than maxIncludes entries, an entry twice, or one that is not a path from
// the top of the repository (includePath).
func checkIncludes(includes []string) error {
	if len(includes) > maxIncludes {
		return fmt.Errorf("includes names %d files, more than %d", len(includes), maxIncludes)
	}
	for i, e := range includes {
		if err := includePath(e); err != nil {
			return fmt.Errorf("includes: %s %w; write a path from the top of the repository, such as conf.d/default.conf, with a * in its last name alone, such as conf.d/*.conf", strconv.Quote(e), err)
		}
		if slices.Contains(includes[:i], e) {
			return fmt.Errorf("includes names %s twice", strconv.Quote(e))
		}
	}
	return nil
}

// includePath refuses e, an entry of includes, when it is not names joined
// by / from the top of the repository (wire.CheckPath: none empty, . or
// .., so it never leaves the repository), holds one of includeBytes, or
// holds a * before its last name, which a search's pattern cannot.
func includePath(e string) error {
	if err := wire.CheckPath(e); err != nil {
		return errors.New("is not names joined by / inside the repository, with no name empty, . or .. alone")
	}
	dir, _ := path.Split(e)
	switch {
	case strings.ContainsAny(e, includeBytes):
		return fmt.Errorf("holds %s, which errata does not take in a path it searches for", strconv.Quote(string(e[strings.IndexAny(e, includeBytes)])))
	case strings.Contains(dir, "*"):
		return errors.New("holds a * before its last name")
	}
	return nil
}

// parseMounts reads mounts: each key an absolute directory, written clean,
// each value a directory of the repository from its top, or . for the top.
func parseMounts(kvs []wire.KeyValue) ([]mount, error) {
	if len(kvs) > maxMounts {
		return nil, fmt.Errorf("mounts names %d directories, more than %d", len(kvs), maxMounts)
	}
	var out []mount
	for _, kv := range kvs {
		k, v := kv.Key, kv.Value
		if err := checkMount(k, v); err != nil {
			return nil, err
		}
		for _, m := range out {
			if m.abs == k {
				return nil, fmt.Errorf("mounts names %s twice", strconv.Quote(k))
			}
		}
		out = append(out, mount{abs: k, dir: v})
	}
	return out, nil
}

// checkMount refuses a mount from k, which is no absolute directory
// written clean, or to v, which is no directory of the repository.
func checkMount(k, v string) error {
	switch {
	case !strings.HasPrefix(k, "/") || path.Clean(k) != k || strings.IndexFunc(k, unicode.IsControl) >= 0 || strings.Contains(k, "\\"):
		return fmt.Errorf("mounts: %s is no absolute directory written clean, such as /etc/nginx", strconv.Quote(k))
	case v != "." && wire.CheckPath(v) != nil:
		return fmt.Errorf("mounts: %s maps %s to %s, which is no directory of the repository: names joined by / from its top, none empty, . or .., or . for the top", strconv.Quote(k), strconv.Quote(k), strconv.Quote(v))
	}
	return nil
}

// mapped is the repository path the absolute path abs names through the
// mount of the longest directory that holds it, and whether one does.
func (s spec) mapped(abs string) (string, bool) {
	abs = path.Clean(abs)
	best := -1
	for i, m := range s.mounts {
		if (abs == m.abs || m.abs == "/" || strings.HasPrefix(abs, m.abs+"/")) && (best < 0 || len(m.abs) > len(s.mounts[best].abs)) {
			best = i
		}
	}
	if best < 0 {
		return "", false
	}
	m := s.mounts[best]
	rest := strings.TrimPrefix(strings.TrimPrefix(abs, m.abs), "/")
	return path.Join(m.dir, rest), true
}

// written is s as the build reply writes it out.
func (s spec) written() json.RawMessage {
	f, p := string(s.format), s.path
	r := rawSpec{Format: &f, Path: &p, Includes: s.includes}
	if s.mounts != nil {
		kvs := make([]wire.KeyValue, 0, len(s.mounts))
		for _, m := range s.mounts {
			kvs = append(kvs, wire.KeyValue{Key: m.abs, Value: m.dir})
		}
		r.Mounts = &kvs
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings alone always marshal
	return out
}

// searches are the searches of s's entry: the files includes names, from
// the top of the repository, an entry without a * by its name and one with
// a * as a pattern of its last name.
func (s spec) searches() []wire.Search {
	if len(s.includes) == 0 {
		return nil
	}
	top := "."
	inc := wire.Search{Dir: &top, Names: []string{}}
	for _, e := range s.includes {
		if strings.Contains(e, "*") {
			inc.Patterns = append(inc.Patterns, e)
		} else {
			inc.Names = append(inc.Names, e)
		}
	}
	return []wire.Search{inc}
}

// listedPattern reports whether includes lists the pattern p, or an entry
// of one * in p's directory whose text before and after the * p's own
// name starts and ends with, outside its wildcard, so every file p
// matches is one errata sends.
func (s spec) listedPattern(p string) bool {
	for _, e := range s.includes {
		if e == p || path.Dir(e) == path.Dir(p) && covers(path.Base(e), path.Base(p)) {
			return true
		}
	}
	return false
}

// covers reports whether every name the pattern p matches matches e, a
// name with one *.
func covers(e, p string) bool {
	pre, suf, ok := strings.Cut(e, "*")
	if !ok || strings.Contains(suf, "*") || len(p) < len(pre)+len(suf) {
		return false
	}
	fixed := p[:len(pre)] + p[len(p)-len(suf):]
	return strings.HasPrefix(p, pre) && strings.HasSuffix(p, suf) && !strings.ContainsAny(fixed, "*?[\\")
}

// listed reports whether includes names f: an entry is f, or matches it
// with its * standing for any run of bytes but /.
func (s spec) listed(f string) bool {
	for _, e := range s.includes {
		if ok, _ := path.Match(e, f); ok {
			return true
		}
	}
	return false
}
