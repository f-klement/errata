package kustomize

import (
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Any kustomization file and env file read without a crash, into values
// each at a line of its file, for any spec that loads. The seeds hold
// every field the kind reads, an alias, a tag, a template's tags and an
// env file with a byte order mark and CR LF line ends. Planted break: an
// env value's line taken two below its own.
func FuzzKustomize(f *testing.F) {
	seeds := []struct{ body, env, read, name, field, key string }{
		{"namespace: a\nnamePrefix: &p b-\nnameSuffix: *p\n", "", "namespace", "", "", ""},
		{"images:\n- name: n\n  newTag: !!str 1.0\n  digest: sha256:x\n  tagSuffix: -a\nimageTags: [{name: m, newName: n}]\n", "", "images", "n", "newTag", ""},
		{"namespace: a\nnamePrefix: b-\nnameSuffix: -c\nconfigMapGenerator: [{name: g, namespace: n, behavior: merge, literals: [K=v]}]\n", "", "configMapGenerator", "g", "", "K"},
		{"helmCharts: [{name: c, version: ~1.2}]\n", "", "helmCharts", "c", "", ""},
		{"configMapGenerator:\n- name: g\n  literals:\n  - K='v'\n  envs: [e.env]\n", "\uFEFFL=v\r\n# c\r\n M=w\r\nN\n", "configMapGenerator", "g", "", "M"},
		{"resources: [../b, \"{{ x }}\"]\ncomponents: [c]\n", "", "namePrefix", "", "", ""},
	}
	for _, s := range seeds {
		f.Add(s.body, s.env, s.read, s.name, s.field, s.key)
	}
	f.Fuzz(func(t *testing.T, body, env, read, name, field, key string) {
		s := Spec{OneFile: core.OneFile{File: "k/kustomization.yaml.j2", MaxBytes: 1 << 16}, Read: read, Name: name, Field: field, Key: key}
		x, err := build(s)
		if err != nil || len(body) > 1<<16 {
			return
		}
		if k, err := x.(extractor).parseFile(s.File, []byte(body), &core.Spent{}); err == nil {
			inFile(t, s.File, body, statedIn(k))
		}
		if vs, err := envValues("k/e.env", []byte(env), key); err == nil {
			inFile(t, "k/e.env", env, vs)
		}
	})
}

// inFile fails t unless every value of vs is at a line of file, whose
// bytes are body.
func inFile(t *testing.T, file, body string, vs []check.Value) {
	t.Helper()
	lines := core.LastLine([]byte(body))
	for _, v := range vs {
		if v.At.File != file || v.At.Line < 1 || v.At.Line > lines {
			t.Fatalf("%q at %s, outside %s's %d lines", v.Text, v.At, file, lines)
		}
	}
}

// statedIn is every value k states: its namespace, prefix and suffix, its
// images entries' fields, its charts' versions and its generators'
// literals.
func statedIn(k *kfile) []check.Value {
	var out []check.Value
	some := func(vs ...*check.Value) {
		for _, v := range vs {
			if v != nil {
				out = append(out, *v)
			}
		}
	}
	some(k.namespace, k.prefix, k.suffix)
	for _, e := range k.images {
		some(e.newName, e.newTag, e.digest, e.tagSuffix)
	}
	out = append(out, k.charts...)
	for _, g := range k.generators {
		out = append(out, g.literals...)
	}
	return out
}
