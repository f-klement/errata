package evaltree

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// imports errata cannot search as written are refused, saying what to
// write. Planted break: CheckPattern not looking for a * before the last
// name.
func TestImportsErrataCannotSearchAreRefused(t *testing.T) {
	many := make([]string, MaxImports+1)
	for i := range many {
		many[i] = "f" + strings.Repeat("x", i)
	}
	for _, c := range []struct {
		imports []string
		want    string
	}{
		{[]string{"/etc/x"}, "is not names joined by /"},
		{[]string{"../x"}, "is not names joined by /"},
		{[]string{"a/./x"}, "is not names joined by /"},
		{[]string{"lib/*/x.libsonnet"}, "holds a * before its last name"},
		{[]string{"lib/x?.libsonnet"}, `holds "?"`},
		{[]string{"lib/{a,b}"}, `holds "{"`},
		{[]string{"a", "a"}, `imports names "a" twice`},
		{many, "more than 64"},
	} {
		err := CheckImports(c.imports)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.imports, err, c.want)
		}
	}
	if err := CheckImports([]string{"lib/*.libsonnet", "vendor/x/k.libsonnet", ".hidden/*"}); err != nil {
		t.Fatal(err)
	}
}

// A path is present when sent, folded when a path that differs from it in
// case alone is sent, absent when errata looked for it and did not send
// it, and unlooked otherwise, a pattern's * standing for no /. Planted
// breaks: Covers matching a path's last name alone, which took
// lib/x/z.libsonnet for one lib/*.libsonnet covers; Look not asking for
// a folded name, which read lib/A.libsonnet as absent.
func TestALookTellsSentAbsentAndUnlooked(t *testing.T) {
	x, err := sent.Index([]wire.File{{Path: "lib/a.libsonnet"}, {Path: "./b.json"}, {Path: "Lib/K.libsonnet"}})
	if err != nil {
		t.Fatal(err)
	}
	s := NewSearched("lib/*.libsonnet", "c.json")
	s.Add("./d/e.json")
	for p, want := range map[string]Found{
		"lib/a.libsonnet":   Present,
		"b.json":            Present,
		"lib/z.libsonnet":   Absent,
		"lib/.z.libsonnet":  Absent,
		"lib/x/z.libsonnet": Unlooked,
		"lib/z.jsonnet":     Unlooked,
		"c.json":            Absent,
		"d/e.json":          Absent,
		"e.json":            Unlooked,
		"lib/A.libsonnet":   Folded,
		"lib/k.libsonnet":   Folded,
		"B.json":            Folded,
		"Lib/K.libsonnet":   Present,
	} {
		if got := Look(x, s, p); got != want {
			t.Errorf("%s: got %d, want %d", p, got, want)
		}
	}
}

// Searches look at each import from the top as a pattern in any case, so
// errata sends a file that differs from it in case alone, and none for no
// imports. Planted break: Searches without fold.
func TestSearchesLookAtEachImportFromTheTop(t *testing.T) {
	if s := Searches(nil); s != nil {
		t.Fatalf("got %+v for no imports", s)
	}
	s := Searches([]string{"a/b.json", "lib/*.libsonnet"})
	if len(s) != 1 || *s[0].Dir != "." || len(s[0].Names) != 0 || !s[0].Fold || strings.Join(s[0].Patterns, " ") != "a/b.json lib/*.libsonnet" {
		t.Fatalf("got %+v", s)
	}
}
