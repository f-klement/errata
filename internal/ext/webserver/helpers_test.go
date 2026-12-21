package webserver

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, through errata's acceptance of its
// replies.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// specOf is a spec of format and path, with includes and mounts when
// given (mounts as abs, dir pairs).
func specOf(f, p string, includes []string, mounts ...string) string {
	m := map[string]any{"format": f, "path": p}
	if includes != nil {
		m["includes"] = includes
	}
	if len(mounts) > 0 {
		var kvs []map[string]string
		for i := 0; i+1 < len(mounts); i += 2 {
			kvs = append(kvs, map[string]string{"key": mounts[i], "value": mounts[i+1]})
		}
		m["mounts"] = kvs
	}
	out, _ := json.Marshal(m)
	return string(out)
}

// cells is a reply as lines: each value as file:line=text, with
// " (not literal)" and " when <condition>" after it; or "no value: why";
// or "error: why".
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
		if v.Condition != nil {
			c += " when " + *v.Condition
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

// read is the cells of an extract of spec over fs.
func read(t *testing.T, spec string, fs ...wire.File) []string {
	t.Helper()
	return cells(ext.Extract(t, spec, fs...))
}

// want fails t unless got is want, or for one want ending in "...", got
// is one cell that starts with what comes before it.
func want(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(want) == 1 && strings.HasSuffix(want[0], "...") {
		if len(got) != 1 || !strings.HasPrefix(got[0], strings.TrimSuffix(want[0], "...")) {
			t.Fatalf("got %q\nwant one cell starting %q", got, strings.TrimSuffix(want[0], "..."))
		}
		return
	}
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
