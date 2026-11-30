package regex

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// setOf is a repository of n small files and the files: list that names
// them, each file a line the patterns below match.
func setOf(t *testing.T, n int) (string, []string) {
	t.Helper()
	files, names := map[string]string{}, make([]string, n)
	for i := range n {
		names[i] = fmt.Sprintf("f%03d.yaml", i)
		files[names[i]] = fmt.Sprintf("  image: registry.example/app%d:1.%d\n", i, i)
	}
	return extracttest.Repo(t, files), names
}

// setFiles is the number of files the allocation tests read, against one.
const setFiles = 32

// allocatedOver is what building s over the first n files of a set of
// setFiles and reading them with values allocates, and the texts it read.
func allocatedOver(t *testing.T, s Spec, n int, values map[string][]check.Value) (uint64, string) {
	t.Helper()
	root, names := setOf(t, setFiles)
	s.Files = names[:n]
	var vs []check.Value
	var err error
	alloc := extracttest.Allocated(func() {
		var e check.Extractor
		if e, err = Build(s); err == nil {
			vs, err = e.ExtractWith(t.Context(), root, values)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return alloc, extracttest.Texts(vs)
}

// withinBound fails t unless each file of a set of setFiles past the first
// allocates less than a third of what compile does, the compiles the
// search of one file needs, in the best of three tries, since a test
// beside it in the package allocates in the same process. A compile for
// each file allocates at least what they do; one compile in all, 3 KB a
// file against 103 KB in a plain run, and 17 KB a file under -race. want
// is the texts the set reads.
func withinBound(t *testing.T, s Spec, values map[string][]check.Value, compile func(), want string) {
	t.Helper()
	compiled := extracttest.Allocated(compile)
	var perFile uint64
	for range 3 {
		one, _ := allocatedOver(t, s, 1, values)
		all, got := allocatedOver(t, s, setFiles, values)
		if got != want {
			t.Fatalf("the set read %q", got)
		}
		if perFile = (all - min(all, one)) / (setFiles - 1); perFile < compiled/3 {
			return
		}
	}
	t.Errorf("each file past the first allocated %d bytes, over a third of the %d its compiles allocate", perFile, compiled)
}

// A regex over a set compiles its pattern once, when it is built: each
// file past the first allocates far less than a compile. The pattern looks
// back, has no literal prefix and an optional tail, so a compile builds
// the forms find searches with, as k3s's image patterns do. Planted break:
// searchIn compiling in the BuildOne again, for each file, as before.
func TestSetCompilesItsPatternOnce(t *testing.T) {
	pattern := `(?:^|\s)image:\s*['"]?([\w./-]+):[\w.-]+\b(?:\s*#\s*(?:pinned|digest|renovate)[^\n]{0,40})?`
	s := Spec{Pattern: pattern}
	if _, got := allocatedOver(t, s, 1, nil); got != "registry.example/app0@1" {
		t.Fatalf("one file read %q", got)
	}
	want := make([]string, setFiles)
	for i := range want {
		want[i] = fmt.Sprintf("registry.example/app%d@1", i)
	}
	withinBound(t, s, nil, func() { _, _ = compileSearch(s, nil) }, strings.Join(want, " "))
}

// A (?{name}) pattern over a set compiles each value's pattern once in a
// call, not once for each file: each file past the first allocates far
// less than compiling the values' patterns. Planted break: Each.matchValue
// compiling the value's pattern for each file again, as before.
func TestReferenceSetCompilesEachValueOnce(t *testing.T) {
	before, after := `(?:^|\s)image:\s*['"]?registry\.example/(`, `):[\w.-]+\b`
	s := Spec{Pattern: before + "(?{apps})" + after}
	apps := []string{"app0", "app1", "app2", "app9"}
	values := map[string][]check.Value{}
	patterns := make([]string, len(apps))
	for i, a := range apps {
		values["apps"] = append(values["apps"], value(a, "a.txt", i+1))
		patterns[i] = core.EachPattern(before, a, after)
	}
	if _, got := allocatedOver(t, s, 1, values); got != "app0@1" {
		t.Fatalf("one file read %q", got)
	}
	compile := func() {
		for _, p := range patterns {
			_, _ = core.CompileSearchAt(Kind.Key, core.Source{File: "f"}, p)
		}
	}
	withinBound(t, s, values, compile, "app0@1 app1@1 app2@1 app9@1")
}

// A pattern that does not compile is refused when the extractor is built,
// for a set as for one file, with the message it had, and only once the
// file or files are checked: a spec with a bad file and a bad pattern is
// refused for its file. Planted break: buildSearch compiling the pattern
// before BuildOneOrSet checks where it reads.
func TestPatternRefusedWhereItWas(t *testing.T) {
	const want = "regex: pattern \"(x\": error parsing regexp: missing closing ): `(x`"
	for _, s := range []Spec{{File: "f", Pattern: `(x`}, {Files: []string{"f", "g"}, Pattern: `(x`}} {
		e, err := Build(s)
		extracttest.WantError(t, err, want)
		if e != nil {
			t.Errorf("%v: a refusal returns the extractor %#v", s.Where, e)
		}
	}
	_, err := Build(Spec{File: "../f", Pattern: `(x`})
	extracttest.WantError(t, err, `regex: file "../f" is outside the repository`)
	_, err = Build(Spec{Files: []string{}, Pattern: `(x`})
	extracttest.WantError(t, err, "regex: files lists no entry")
	_, err = Build(Spec{Files: []string{"f"}, Pattern: `(?P<x>a)(?P<x>b)`, As: "record"})
	extracttest.WantError(t, err, `regex: as: record: the pattern names two groups "x"`)
}

// A value whose pattern does not compile is refused, over a set, with the
// value and where its extractor found it, though the values before it
// compiled and searched the first file. Planted break: the refusal naming
// the first value, Index 0, in place of the value being read.
func TestReferenceSetRefusesTheValueThatFails(t *testing.T) {
	root, names := setOf(t, 3)
	d := mustReference(t, Spec{Files: names, Pattern: `image: ((?{m}))`, ValuesAs: AsPattern})
	_, err := d.ExtractWith(t.Context(), root, map[string][]check.Value{"m": {
		value("registry", "renovate.json", 2), value(strings.Repeat("(a)", 32), "renovate.json", 4),
	}})
	extracttest.WantError(t, err, `of extractor "m", at renovate.json:4: regex: pattern`)
	extracttest.WantError(t, err, "it has 33 capture groups, over the limit of 32")
}

// A file of one searches under the time limit of its max_bytes, 10 s for
// each 32 MiB past the default, which the search compiled once keeps when
// it is given the file. Planted break: compileSearch compiling with no
// Source, which gives the default limit.
func TestOneFileSearchesUnderItsMaxBytesLimit(t *testing.T) {
	e, err := Build(Spec{Where: core.Where{File: "f", MaxBytes: core.MaxMaxBytes}, Pattern: `(x)`})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := e.(core.Search)
	if !ok {
		t.Fatalf("a file of one built %T, not a core.Search", e)
	}
	if s.TimeLimit != 20*time.Second {
		t.Errorf("a file of 64 MiB searches under %v, want 20s", s.TimeLimit)
	}
}
