package rustframework

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzFiles are the names a fuzzed request may hold, by framework: two of
// the files each framework reads, so a merge or a choice between them
// runs.
var fuzzFiles = map[string][2]string{
	"rocket": {"Rocket.toml", "app/Rocket.toml"},
	"tauri":  {"app/tauri.conf.json", "app/tauri.linux.conf.json5"},
	"trunk":  {"app/Trunk.yaml", "app/Cargo.toml"},
}

// Whatever the files hold and whatever key errata sends, the plugin
// replies with a reply errata reads, and every value lies inside a file
// of the request, on a line from 1 to the file's last as errata counts
// lines, and that line holds the value's text unless the text is a string
// the file escapes or splits across lines. A YAML plain scalar folded over
// lines starts on that line and reads each line break as one space.
// Planted break: fromCore giving each node of a mapping its mapping's line.
func FuzzRustFramework(f *testing.F) {
	f.Add("rocket", []byte(rocketToml), []byte("[release]\nport = 1\n"), "port")
	f.Add("tauri", []byte(tauriConf), []byte("{app: {windows: [{title: 'L'}],},}"), "app.windows.0.title")
	f.Add("trunk", []byte("serve:\n  port: 1\n"), []byte("[package]\n[package.metadata.trunk]\ndist = 'x'\n"), "serve.port")
	f.Add("trunk", []byte(""), []byte("[package.metadata.trunk.clean]\ndist = 'x'\n"), "dist")
	f.Fuzz(func(t *testing.T, fw string, a, b []byte, key string) {
		names, ok := fuzzFiles[fw]
		if !ok {
			return
		}
		spec, _ := json.Marshal(map[string]string{"framework": fw, "key": key, "dir": "app", "profile": "release", "platform": "linux"})
		s := map[string]any{}
		_ = json.Unmarshal(spec, &s)
		if fw != "rocket" {
			delete(s, "profile")
		}
		if fw != "tauri" {
			delete(s, "platform")
		}
		spec, _ = json.Marshal(s)
		built := ext.Build(t, string(spec))
		if built.Error != nil {
			return
		}
		files := []wire.File{{Path: names[0], Data: a}, {Path: names[1], Data: b}}
		reply := ext.ExtractBuilt(t, built, files...)
		for _, v := range reply.Values {
			checkLine(t, files, v)
		}
	})
}

// checkLine fails the test unless v lies on a line of its file that holds
// its text, or its text starts on that line as a YAML plain scalar folded
// over lines, or its text is one a file may write otherwise: holding a
// line end, a quote, a backslash or a character JSON5 or TOML may escape.
func checkLine(t *testing.T, files []wire.File, v wire.Value) {
	t.Helper()
	data := accepttest.Data(files, v)
	if data == nil {
		t.Fatalf("the value %+v lies in no file of the request", v)
	}
	starts := lineend.Starts(data)
	if v.Line < 1 || v.Line > len(starts) {
		t.Fatalf("the value %q lies at %s:%d, outside its %d lines", *v.Text, v.File, v.Line, len(starts))
	}
	line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
	if strings.ContainsAny(*v.Text, "\\\"'\n\r  ") || strings.ContainsFunc(*v.Text, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
		return
	}
	if !strings.Contains(line, *v.Text) && !foldedFrom(data[starts[v.Line-1]:], len(strings.TrimRight(line, "\r\n")), *v.Text) {
		t.Fatalf("the value %q lies at %s:%d, the line %q", *v.Text, v.File, v.Line, line)
	}
}

// foldedFrom reports whether text starts in the first n bytes of data as a
// plain scalar folded over lines: YAML drops the spaces and tabs around a
// line break between two lines of the scalar and reads the break as one
// space, so each space of text matches a space or such a break.
func foldedFrom(data []byte, n int, text string) bool {
	words := strings.Split(text, " ")
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	fold := regexp.MustCompile(strings.Join(words, `(?: |[ \t]*(?:\r\n|\n|\r)[ \t]*)`))
	at := fold.FindIndex(data)
	return at != nil && at[0] < n
}
