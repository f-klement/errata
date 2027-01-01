package gradle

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
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol8}

// specOf is a spec of path, with where as key, value pairs.
func specOf(path string, where ...string) string {
	m := map[string]any{"path": path}
	if len(where) > 0 {
		var kvs []map[string]string
		for i := 0; i+1 < len(where); i += 2 {
			kvs = append(kvs, map[string]string{"key": where[i], "value": where[i+1]})
		}
		m["where"] = kvs
	}
	out, _ := json.Marshal(m)
	return string(out)
}

// cells is a reply as lines: each value as file:line=text, with " (not
// literal)" after it; or "no value: why"; or "error: why".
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
		out = append(out, c)
	}
	return out
}

// files is the files of a request, each path then its text; the first is
// the entry's.
func files(pathsAndTexts ...string) []wire.File {
	var out []wire.File
	for i := 0; i+1 < len(pathsAndTexts); i += 2 {
		out = append(out, accepttest.File(pathsAndTexts[i], pathsAndTexts[i+1]))
	}
	return out
}

// read is the cells of an extract of spec over fs, with the dirs errata
// sends for them: each buildSrc directory a file of fs is below.
func read(t accepttest.T, spec string, fs ...wire.File) []string {
	t.Helper()
	return cells(ext.WithDirs(buildSrcDirs(fs)...).Extract(t, spec, fs...))
}

// buildSrcDirs are the directories named buildSrc that hold a file of fs.
func buildSrcDirs(fs []wire.File) []string {
	var out []string
	for _, f := range fs {
		for d := path.Dir(f.Path); d != "." && d != "/"; d = path.Dir(d) {
			if path.Base(d) == "buildSrc" && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

// want fails t unless got is want, or for one want ending in "...", got
// is one cell that starts with what comes before it.
func want(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(want) == 1 && strings.HasSuffix(want[0], "...") {
		if len(got) != 1 || !strings.HasPrefix(got[0], strings.TrimSuffix(want[0], "...")) {
			t.Errorf("got %q\nwant one cell starting %q", got, strings.TrimSuffix(want[0], "..."))
		}
		return
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
