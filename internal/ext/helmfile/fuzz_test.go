package helmfile

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzSpecs are a spec of each field the kind reads, of the name the
// fuzzer draws.
func fuzzSpecs(name string) []string {
	var out []string
	for _, w := range []what{readRelease, readRepository, readEnvironment} {
		for _, f := range fieldsOf[w] {
			raw, _ := json.Marshal(map[string]any{string(w): name, "field": f, "context": []string{"base.yaml"}})
			out = append(out, string(raw))
		}
	}
	return out
}

// fuzzRead reads every field of name over a state file at root, data, and
// a base beside it, as context, and checks each value: errata takes it
// (ext), and it lies on a line of its file, not at line 0.
func fuzzRead(t *testing.T, root string, data, base []byte, name string) {
	t.Helper()
	files := []wire.File{{Path: root, Data: data}, {Path: "base.yaml", Data: base}}
	for _, spec := range fuzzSpecs(name) {
		b := ext.Build(t, spec)
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, files...)
		for _, v := range reply.Values {
			checkInside(t, v, files)
		}
	}
}

// checkInside fails the test unless v lies on a line of its file.
func checkInside(t tb, v wire.Value, files []wire.File) {
	t.Helper()
	for _, f := range files {
		if f.Path != v.File {
			continue
		}
		if lines := lineend.Count(f.Data, 0, len(f.Data)) + 1; v.Line < 1 || v.Line > lines {
			t.Fatalf("the value %q is at %s:%d, outside the file's %d lines", *v.Text, v.File, v.Line, lines)
		}
		return
	}
	t.Fatalf("the value %q is in %s, which the request does not hold", *v.Text, v.File)
}

func FuzzState(f *testing.F) {
	f.Add([]byte("bases: [base.yaml]\nrepositories:\n- name: r\n  url: https://x\nreleases:\n- name: a\n  chart: r/a\n  version: 1.0.0\n  values: [v.yaml, {a: 1}]\n"), []byte("environments:\n  a:\n    values: [e.yaml]\n"), "a")
	f.Add([]byte("templates:\n  t: &t\n    chart: r/t\n    version: '{{ .V }}'\ndefaultInherit: t\nreleases:\n- name: a\n  inherit: [{template: t, except: [values]}]\n---\nreleases:\n- <<: *t\n  name: b\n"), []byte(""), "b")
	f.Add([]byte("environments:\n  a: {}\n---\nnamespace: n\nchart: c\nreleases:\n- {name: ' a ', version: 2}\n"), []byte("releases: []\n"), "a")
	f.Fuzz(func(t *testing.T, data, base []byte, name string) {
		fuzzRead(t, "helmfile.yaml", data, base, name)
	})
}

func FuzzGotmpl(f *testing.F) {
	f.Add([]byte("releases:\n- name: a\n  chart: r/a\n  {{- if .X }}\n  version: 1.0.0\n  {{- else }}\n  version: 2\n  {{- end }}\n  namespace: {{ .N | quote }}\n"), []byte(""), "a")
	f.Add([]byte("{{ $x := 1 }}\nreleases:\n{{ range .R }}\n- name: {{ .n }}\n  chart: c\n{{ end }}\n---\n{{ template \"t\" . }}\n"), []byte(""), "a")
	f.Add([]byte("releases:\n- name: a\n  chart: c {{- \" x\" -}}\n  version: {{/* c */}}1\n"), []byte(""), "a")
	// A lone CR ends a line, for errata and for YAML alike.
	f.Add([]byte("releases:\r- name: a\n  chart: a{{if.}}\n  version: {{else}}2\n  {{- end }}\n  namespace: {{ .N | quote }}"), []byte(""), "H")
	f.Fuzz(func(t *testing.T, data, base []byte, name string) {
		fuzzRead(t, "helmfile.yaml.gotmpl", data, base, name)
	})
}
