package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// stepReader is the reader of the step raw, an entry of key's kind in a
// repository that vendors the fake under key, or its refusal.
func stepReader(t *testing.T, key, raw string) (core.StringReader, error) {
	t.Helper()
	root := newRepo(t, nil, key)
	return StringReader(entries(t, openSet(t, root), key, raw)[0])
}

// strings2 are two strings a step sends, as files.
var strings2 = []core.StringFile{{Path: "v.yaml/a", Data: []byte("x\nport: 1\n")}, {Path: "v.yaml/b", Data: []byte("port: 2\n")}}

// The strings reach the plugin as the files of one extract request, each
// under its path, and the plugin's values come back in them, checked as an
// entry's are. Planted break: ReadStrings sending only the first file.
func TestAStepSendsItsStringsAsFiles(t *testing.T) {
	r, err := stepReader(t, "fake", `{"word": "port:"}`)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := r.ReadStrings(context.Background(), strings2, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || vs[0].Text != "1" || vs[0].At != (check.Location{File: "v.yaml/a", Line: 2}) || vs[1].Text != "2" || vs[1].At != (check.Location{File: "v.yaml/b", Line: 1}) {
		t.Fatalf("got %+v", vs)
	}
	if d := r.Describe(); d.Label != "fake" || d.NotLiteral || d.Shape != check.ShapeFlat || d.ReadsAny || d.MaxBytes != 0 {
		t.Fatalf("description %+v", d)
	}
}

// The request's max_bytes is the outer entry's, which the strings count
// against. Planted break: ReadStrings sending the default max_bytes.
func TestAStepSendsTheOuterMaxBytes(t *testing.T) {
	r, err := stepReader(t, "fake", `{"word": "w", "mode": "maxbytes"}`)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := r.ReadStrings(context.Background(), strings2[:1], 4096)
	if err != nil || len(vs) != 1 || vs[0].Text != "4096" {
		t.Fatalf("got %+v, %v", vs, err)
	}
}

// A plugin that fails, replies with an error, replies in a file it was
// not sent or marks a value not literal its description says none is,
// makes the step an error; a no_value reply is check.NoValue, which
// allow_empty decides, never a value. Planted breaks: ReadStrings
// returning the values of a reply it did not check; answer skipped.
func TestAStepsPluginThatFailsIsAnError(t *testing.T) {
	for mode, want := range map[string]string{
		"exit":       "boom",
		"error":      `could not read its files: "cannot read\nthis"`,
		"badfile":    `its file "elsewhere" is none of the request's files`,
		"notliteral": "marked not literal, and the description says no value is",
	} {
		r, err := stepReader(t, "fake", `{"word": "port:", "mode": "`+mode+`"}`)
		if err != nil {
			t.Fatal(err)
		}
		vs, err := r.ReadStrings(context.Background(), strings2, 1<<20)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %+v, %v; want %s", mode, vs, err, want)
		}
	}
	r, err := stepReader(t, "fake", `{"word": "port:", "mode": "novalue"}`)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := r.ReadStrings(context.Background(), strings2, 1<<20)
	if none := (*check.NoValue)(nil); !errors.As(err, &none) || vs != nil {
		t.Fatalf("got %+v, %v", vs, err)
	}
}

// A step that a plugin's entry cannot be is refused at load, with the
// reason: errata's keys of an entry, which the strings take the place of;
// a plugin that reads one file; one that searches the repository; one
// whose entry reads other extractors' values; and a spec the plugin
// refuses. Planted breaks: each case of stepRefusal left out;
// StringReader skipping the plugin's refusal.
func TestAStepAPluginsEntryCannotBeIsRefused(t *testing.T) {
	for _, c := range []struct{ key, raw, want string }{
		{"fake", `{"word": "w", "file": "a.txt"}`, "takes no file, files, max_bytes or render"},
		{"fake", `{"word": "w", "files": ["a.txt"]}`, "takes no file, files, max_bytes or render"},
		{"fake", `{"word": "w", "max_bytes": 5}`, "takes no file, files, max_bytes or render"},
		{"manifests", `{"word": "w", "render": {"provider": "kube", "dir": "chart"}}`, "takes no file, files, max_bytes or render"},
		{"single", `{"word": "w"}`, "reads one file (where: file)"},
		{"searcher", `{"word": "w", "mode": "search", "names": [".toolrc"]}`, "searches the repository for its tool's files"},
		{"fake", `{"word": "w", "mode": "reads"}`, "reads the values of other extractors"},
		{"fake", `{"word": "no", "mode": "refuse"}`, "refuses the entry"},
	} {
		if r, err := stepReader(t, c.key, c.raw); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: got %v, %v; want %s", c.key, c.raw, r, err, c.want)
		}
	}
}

// A step of a plugin errata cannot run, here one that provides no
// extract, loads, and its reader returns why, so the rule is unknown.
// Planted break: StringReader refusing an entry that cannot run.
func TestAStepWhosePluginCannotRunReturnsWhy(t *testing.T) {
	r, err := stepReader(t, "renderer", `{"word": "w"}`)
	if err != nil {
		t.Fatal(err)
	}
	if d := r.Describe(); !d.NotLiteral || d.ReadsAny {
		t.Fatalf("description %+v", d)
	}
	vs, err := r.ReadStrings(context.Background(), strings2, 1<<20)
	if err == nil || !strings.Contains(err.Error(), "provides render, not extract") {
		t.Fatalf("got %+v, %v", vs, err)
	}
}

// A step's entry that was never sent in a build request is refused, never
// read as built. Planted break: StringReader without its case for an entry
// not sent.
func TestAStepNotSentInABuildRequestIsRefused(t *testing.T) {
	root := newRepo(t, nil, "fake")
	k := openSet(t, root).Kind(context.Background(), "fake")
	s, err := k.Decode([]byte(`{"word": "w"}`))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := StringReader(k.ForRule(s, "r")); err == nil || !strings.Contains(err.Error(), "fake: the step was not sent to its plugin in a build request") {
		t.Fatalf("got %v, %v", r, err)
	}
}
