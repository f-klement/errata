package cue

import (
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, through errata's acceptance of its
// replies.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol7}

// opts are the optional members of a spec.
type opts struct {
	tags    []string // non-nil for tags: []
	imports []string
}

// specOf is a spec of path, with o's members when set.
func specOf(p string, o opts) string {
	m := map[string]any{"path": p}
	if o.tags != nil {
		m["tags"] = o.tags
	}
	if o.imports != nil {
		m["imports"] = o.imports
	}
	out, _ := json.Marshal(m)
	return string(out)
}

// cells is a reply as lines: each value as file:line=text, with " key k"
// after it; or "no value: why"; or "error: why".
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	var out []string
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			c += " (not literal)"
		}
		if v.Key != nil {
			c += " key " + *v.Key
		}
		out = append(out, c)
	}
	return out
}

// files is the files of a request, each path then its text.
func files(pathsAndTexts ...string) []wire.File {
	var out []wire.File
	for i := 0; i+1 < len(pathsAndTexts); i += 2 {
		out = append(out, accepttest.File(pathsAndTexts[i], pathsAndTexts[i+1]))
	}
	return out
}

// read is the cells of an extract of spec over fs, with the not_dirs
// errata's walk from the entry's directory reports when fs are the
// repository's files (reached).
func read(t *testing.T, spec string, fs ...wire.File) []string {
	t.Helper()
	return cells(ext.WithNotDirs(reached(fs)...).Extract(t, spec, fs...))
}

// reached is the not_dirs of a request of fs, the entry first, when fs
// are the repository's files: the walk from the entry's directory stops
// at the nearest directory whose cue.mod holds a file of fs, and names its
// module.cue there through throughModule, when it holds one.
func reached(fs []wire.File) []string {
	if len(fs) == 0 {
		return nil
	}
	for d := path.Dir(path.Clean(fs[0].Path)); ; d = path.Dir(d) {
		mod := path.Join(d, modDir) + "/"
		for _, f := range fs {
			if strings.HasPrefix(path.Clean(f.Path), mod) {
				if slices.ContainsFunc(fs, func(g wire.File) bool { return path.Clean(g.Path) == path.Join(d, moduleFile) }) {
					return []string{path.Join(d, moduleFile)}
				}
				return nil
			}
		}
		if d == "." {
			return nil
		}
	}
}

// want fails t unless got is want.
func want(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// wantContains fails t unless got is one cell holding each of parts.
func wantContains(t *testing.T, got []string, parts ...string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %q, want one cell", got)
	}
	for _, p := range parts {
		if !strings.Contains(got[0], p) {
			t.Fatalf("got %q, want it to hold %q", got[0], p)
		}
	}
}
