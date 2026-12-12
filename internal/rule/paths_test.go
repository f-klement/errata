package rule

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"cel.dev/cel-go/common/types"
	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/filestat"
)

// The path helpers read a path as Go's path package does: a join cleans,
// .. climbs out of the directory, and a trailing slash goes. Planted break:
// path.dir bound to path.Base.
func TestPathHelpers(t *testing.T) {
	for _, expr := range []string{
		"path.join('deploy/apps/x.yaml', '../../base/kustomization.yaml') == 'deploy/base/kustomization.yaml'",
		"path.join(path.dir('deploy/apps/x.yaml'), '../../base') == 'base'",
		"path.join('a', '/b') == 'a/b'",
		"path.clean('a//b/./c/../d/') == 'a/b/d'",
		"path.clean('../a') == '../a'",
		"path.dir('deploy/apps/x.yaml') == 'deploy/apps'",
		"path.dir('x.yaml') == '.'",
		"path.base('deploy/apps/x.yaml') == 'x.yaml'",
		"path.base('deploy/apps/') == 'apps'",
	} {
		if ok, err := eval(t, "size(v) == 1 && "+expr, "x"); err != nil || !ok {
			t.Errorf("%s: %v, %v", expr, ok, err)
		}
	}
}

// An empty path makes a path helper and glob_match unknown: Go reads it as
// ., the top of the tree, so a value an extractor left empty would name
// the root. An empty glob is unknown too, as it matches no path. Planted
// breaks: the empty check removed from path.join; globMatch taking an
// empty path.
func TestPathHelpersRefuseAnEmptyPath(t *testing.T) {
	for expr, want := range map[string]string{
		"path.join(v[0], 'a') != ''":    "path.join: the path is empty, and names no file",
		"path.join('a', v[0]) != ''":    "path.join: the path is empty, and names no file",
		"path.clean(v[0]) != ''":        "path.clean: the path is empty, and names no file",
		"path.dir(v[0]) != ''":          "path.dir: the path is empty, and names no file",
		"path.base(v[0]) != ''":         "path.base: the path is empty, and names no file",
		"!glob_match(v[0], '**')":       "glob_match: the path is empty, and names no file",
		"!glob_match('a', v[0])":        `glob_match: the glob "": it is empty, and matches no path`,
		"path.base(v[0]) != '' || true": "path.base: the path is empty",
	} {
		_, err := eval(t, expr, "")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s over '': %v, want %q", expr, err, want)
		}
	}
}

// glob_match matches the whole path, case and all: ** as a segment stands
// for any number of segments, none included, * and ? for text within one
// segment, a class for one character of it, and \ makes a character
// literal. A glob with none of *, ? and [ is the path it names, \ and
// all, as a files: entry is, and [{] names a brace. Planted breaks: **
// read as [^/]* (a/**/b missed a/x/y/b); * read as .* (a/*.yaml matched
// a/b/c.yaml); a class's range over / kept whole ([+-0] matched a/b's
// slash); a glob with no *, ? or [ read as a glob; the class after ^
// read from the [ (v[^ab].yaml missed v[.yaml); a range of one character
// refused as ending before it starts.
func TestGlobMatch(t *testing.T) {
	for _, c := range []struct {
		glob    string
		matches []string
		misses  []string
	}{
		{"a/**/b", []string{"a/b", "a/x/b", "a/x/y/b"}, []string{"a/xb", "ab", "a/b/c", "x/a/b"}},
		{"**/*.yaml", []string{"x.yaml", "deploy/x.yaml", "a/b/c/.hidden.yaml"}, []string{"x.yml", "x.yaml/y"}},
		{"deploy/**", []string{"deploy", "deploy/a", "deploy/a/b.yaml"}, []string{"deploys", "other/deploy/a"}},
		{"**", []string{"a", "a/b/c"}, nil},
		{"**/**", []string{"a", "a/b"}, nil},
		{"a/*.yaml", []string{"a/x.yaml", "a/.yaml"}, []string{"a/b/x.yaml", "a/X.YAML", "A/x.yaml"}},
		{"apps/?/kustomization.yaml", []string{"apps/a/kustomization.yaml"}, []string{"apps/ab/kustomization.yaml", "apps//kustomization.yaml"}},
		{"v[0-9].yaml", []string{"v1.yaml"}, []string{"vx.yaml", "v10.yaml"}},
		{"v[^0-9].yaml", []string{"vx.yaml"}, []string{"v1.yaml", "v/.yaml"}},
		{"v[^ab].yaml", []string{"vc.yaml", "v[.yaml", "v^.yaml"}, []string{"va.yaml"}},
		{"v[a-a]", []string{"va"}, []string{"vb"}},
		{`v[\!0-9].yaml`, []string{"v!.yaml", "v1.yaml"}, []string{"vx.yaml"}},
		{"a[+-0]b", []string{"a+b", "a.b", "a0b"}, []string{"a/b"}},
		{"a[#-.]b", []string{"a#b", "a.b"}, []string{"a/b", "a0b"}},
		{"a[0-9]b", []string{"a0b", "a9b"}, []string{"a/b", "a.b"}},
		{`[\]a]`, []string{"]", "a"}, []string{"b"}},
		{`[a\-]`, []string{"a", "-"}, []string{"b"}},
		{`*\{a,b\}.yaml`, []string{"{a,b}.yaml", "x{a,b}.yaml"}, []string{"a.yaml"}},
		{"[{]a,b[}].yaml", []string{"{a,b}.yaml"}, []string{"a.yaml"}},
		{`\{a,b\}.yaml`, []string{`\{a,b\}.yaml`}, []string{"{a,b}.yaml", "a.yaml"}},
		{`a\b`, []string{`a\b`}, []string{"ab"}},
		{`/a/\]`, []string{`/a/\]`}, []string{"/a/]"}},
		{`a\/b`, []string{`a\/b`}, []string{"a/b"}},
		{`a\*b`, []string{"a*b"}, []string{"axb"}},
		{`[\]]`, []string{"]"}, []string{`\`}},
		{"/etc/*.conf", []string{"/etc/x.conf"}, []string{"etc/x.conf"}},
		{"(a|b).yaml", []string{"(a|b).yaml"}, []string{"a.yaml"}},
		{"é/*", []string{"é/x"}, []string{"e/x"}},
	} {
		for _, p := range c.matches {
			if ok, err := eval(t, "glob_match(v[0], v[1])", p, c.glob); err != nil || !ok {
				t.Errorf("glob_match(%q, %q) = %v, %v, want true", p, c.glob, ok, err)
			}
		}
		for _, p := range c.misses {
			if ok, err := eval(t, "glob_match(v[0], v[1])", p, c.glob); err != nil || ok {
				t.Errorf("glob_match(%q, %q) = %v, %v, want false", p, c.glob, ok, err)
			}
		}
	}
}

// glob_match reads its path cleaned, as path.clean cleans it, so ./a.yaml,
// a.yaml/, a.yaml/. and x/../a.yaml are the file a.yaml, as exists reads
// them, through a glob from a value and one written as a literal, and a
// deny rule does not pass ./secrets/x. A path that cleans to . is matched
// as .; one that cleans to a path leaving the repository makes the rule
// unknown, as files: refuses it and exists cannot decide it. Planted
// breaks: the path matched raw; the leaving check off.
func TestGlobMatchCleansThePath(t *testing.T) {
	for _, c := range []struct{ path, glob string }{
		{"./a.yaml", "a.yaml"}, {"a.yaml/", "a.yaml"}, {"x/../a.yaml", "a.yaml"}, {"a.yaml/.", "a.yaml"},
		{"./a.yaml", "*.yaml"}, {"a//b", "a/b"}, {"./secrets/x", "secrets/*"}, {".", "."}, {"x/..", "."},
	} {
		for _, expr := range []string{"glob_match(v[0], v[1])", "glob_match(v[0], '" + c.glob + "') && size(v) == 2"} {
			if ok, err := eval(t, expr, c.path, c.glob); err != nil || !ok {
				t.Errorf("%s over %q, %q: %v, %v, want true", expr, c.path, c.glob, ok, err)
			}
		}
	}
	if ok, err := eval(t, "glob_match(v[0], 'a')", "."); err != nil || ok {
		t.Errorf("glob_match('.', 'a') = %v, %v, want false", ok, err)
	}
	for p, cleaned := range map[string]string{"../x": "../x", "..": "..", "a/../../x": "../x", "./../x/": "../x"} {
		want := fmt.Sprintf("glob_match: the path %q leaves the repository, as %q", p, cleaned)
		for _, expr := range []string{"!glob_match(v[0], 'secrets/*')", "!glob_match(v[0], v[1])"} {
			if _, err := eval(t, expr, p, "**"); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s over %q: %v, want %q", expr, p, err, want)
			}
		}
	}
}

// glob_match and exists of paths read the same value as the same file:
// where exists finds secrets/x there, glob_match(v, 'secrets/*') is true,
// and where exists cannot decide, glob_match makes the rule unknown too.
// Planted break: the path matched raw.
func TestGlobMatchAgreesWithExists(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{"secrets/x": "s\n"})
	x, err := filestat.BuildExists(filestat.ExistsSpec{Paths: "refs"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"secrets/x", "./secrets/x", "secrets/x/", "a/../secrets/x", "../secrets/x"} {
		got, err := x.ExtractWith(t.Context(), root, map[string][]check.Value{"refs": {{Text: p, At: check.Location{File: "a.yaml", Line: 1}}}})
		there := err == nil && extracttest.Texts(got) == "true@1"
		var in *check.Incomplete
		undecided := errors.As(err, &in) && len(got) == 0
		ok, gerr := eval(t, "glob_match(v[0], 'secrets/*')", p)
		switch {
		case there && (gerr != nil || !ok):
			t.Errorf("%q: exists finds secrets/x, glob_match %v, %v", p, ok, gerr)
		case undecided && gerr == nil:
			t.Errorf("%q: exists cannot decide it (%s), glob_match %v", p, in.Why, ok)
		case !there && !undecided:
			t.Errorf("%q: exists %+v, %v, want it there or undecided", p, got, err)
		}
	}
}

// A glob errata cannot read makes the rule unknown, naming it and why,
// and so does each form a files: glob reads otherwise or refuses, and a
// brace, which Argo CD reads as alternatives and a files: glob as text.
// Planted breaks: ** beside other text read as *; the brace check off;
// [! read as a negated class; a bare - or ] taken as a character; an
// escaped slash taken as a slash; the clean check off; a class ending in
// a - read past the segment's end.
func TestGlobMatchRefusesAGlob(t *testing.T) {
	for g, want := range map[string]string{
		"{a,b}.yaml": `the segment "{a,b}.yaml" holds a brace; braces are not supported`,
		"a/b}":       `the segment "b}" holds a brace; braces are not supported`,
		"v[!0-9]":    `the class at byte 1 of the segment "v[!0-9]" opens with !, which a files: glob reads as the character !`,
		"[]a]":       `the class in the segment "[]a]" holds a bare ], which a files: glob refuses`,
		"[a-]":       `the class in the segment "[a-]" holds a bare -, which a files: glob refuses`,
		"[-a]":       `the class in the segment "[-a]" holds a bare -`,
		"[a-b-c]":    `holds a bare -`,
		`*\/b`:       "it escapes a slash, which a files: glob refuses",
		`a\{b}`:      `the segment "a\\{b}" holds a brace; braces are not supported`,
		"a/":         `it is not clean; a files: glob reads it as "a"`,
		"./a":        `it is not clean; a files: glob reads it as "a"`,
		"a//b":       `it is not clean; a files: glob reads it as "a/b"`,
		"a/../b/*":   `it is not clean; a files: glob reads it as "b/*"`,
		"a**":        `the segment "a**" holds ** beside other text`,
		"a/**b/c":    `the segment "**b" holds ** beside other text`,
		"a[bc":       `the class at byte 1 of the segment "a[bc" is not closed`,
		"a[":         `the segment "a[" opens a class it does not close`,
		"[z-a]":      `the range z-a in the segment "[z-a]" ends before it starts`,
		`*\`:         `the segment "*\\" ends in \, which escapes nothing`,
		"[a\\":       `ends in \, which escapes nothing`,
		"[a-":        `the class in the segment "[a-" holds a bare -`,
		`[a-\`:       `the segment "[a-\\" ends in \, which escapes nothing`,
		"a\xff":      "it is not UTF-8",
	} {
		_, err := eval(t, "glob_match(v[0], v[1])", "a", g)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("glob %q: %v, want %q", g, err, want)
		}
	}
}

// glob_match reads a glob as a files: glob reads it (CheckFiles and
// matchGlob in internal/extract/core): a glob it takes, CheckFiles takes,
// and the two match the same paths. CheckFiles decides whether the entry
// is a glob (HasGlob): one that is not names the path it cleans to, so a \
// in it is a character. A glob is cut at each / into segments path.Match
// reads one to one against the path's; ** is left to TestGlobMatch. The
// fixed cases are the forms where the two once differed, which a random
// glob seldom draws, and half the random paths are the glob itself, which
// a random path seldom is, and the one path a glob with no *, ? or [
// names. Planted breaks: [! read as a negated class; a bare - or ] in a
// class taken as a character; a glob with no *, ? or [ read as a glob; one
// read as a path it does not name.
func TestPropertyGlobMatchReadsAsAFilesGlob(t *testing.T) {
	for g, p := range map[string]string{
		"[!a]": "b", "v[!0-9]": "vx", "[]a]": "]", "[a-]": "-", "[-a]": "-", `a\/b`: "a/b", "a/": "a",
		`a\b`: "ab", `\{a,b\}.yaml`: "{a,b}.yaml", `/a/\]`: "/a/]",
	} {
		readsAsAFilesGlob(t, g, p)
	}
	rapid.Check(t, func(t *rapid.T) {
		g := rapid.StringOfN(rapid.SampledFrom([]rune("ab/*?.\\[]-!^{}")), 1, 8, -1).Draw(t, "glob")
		p := g
		if rapid.Bool().Draw(t, "another path") {
			p = rapid.StringOfN(rapid.SampledFrom([]rune("ab/.*?\\[]-!^{}")), 1, 8, -1).Draw(t, "path")
		}
		readsAsAFilesGlob(t, g, p)
	})
}

// readsAsAFilesGlob fails t when glob_match takes the glob g and the files:
// reader refuses it, or the two match the path p apart. files: reads a
// path inside the repository, so an absolute glob is given to CheckFiles
// without its leading /, and one that leaves the repository is not.
func readsAsAFilesGlob(t interface{ Fatalf(string, ...any) }, g, p string) {
	expr, err := globRegex(g)
	if err != nil {
		return
	}
	if inside := strings.TrimPrefix(g, "/"); inside != "" && filepath.IsLocal(inside) && !(check.Location{File: inside}).OutsideOnWindows() {
		if _, err := core.CheckFiles("glob", []string{inside}, 0); err != nil {
			t.Fatalf("glob_match takes %q, which files: refuses: %v", g, err)
		}
	}
	if c := path.Clean(g); c != g {
		t.Fatalf("glob_match takes %q, which a files: glob reads as %q", g, c)
	}
	if strings.Contains(g, "**") {
		return
	}
	got := regexp.MustCompile(expr).MatchString(p)
	if want := filesMatch(g, p); got != want {
		t.Fatalf("glob %q over %q: %v, files: %v", g, p, got, want)
	}
}

// filesMatch is whether the files: entry g, clean and without **, names
// the path p: the path it is when HasGlob says it is no glob, and else
// each of its segments matching p's by path.Match.
func filesMatch(g, p string) bool {
	if !core.HasGlob(g) {
		return g == p
	}
	gs, ps := strings.Split(g, "/"), strings.Split(p, "/")
	if len(gs) != len(ps) {
		return false
	}
	for i := range gs {
		if ok, _ := path.Match(gs[i], ps[i]); !ok {
			return false
		}
	}
	return true
}

// A glob written as a literal is compiled when the rule loads, so one
// errata cannot read does not load, naming its place, and nor does one
// longer than a helper reads. Planted breaks: a literal glob left out of
// the plan; the length check off.
func TestGlobMatchRefusesALiteralGlobAtLoad(t *testing.T) {
	_, err := compileNamed("glob_match(v[0], '{a,b}.yaml')", []string{"v"}, nil)
	if err == nil || !strings.Contains(err.Error(), "glob_match: the glob \"{a,b}.yaml\": the segment \"{a,b}.yaml\" holds a brace") || !strings.Contains(err.Error(), "at line 1 column 18") {
		t.Errorf("a brace glob as a literal: %v", err)
	}
	long := "*" + strings.Repeat("a", MaxArgument)
	_, err = compileNamed("glob_match(v[0], '"+long+"')", []string{"v"}, nil)
	if want := fmt.Sprintf("glob_match: the glob is %d bytes; a helper reads at most %d", MaxArgument+1, MaxArgument); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("a literal glob of %d bytes: %v, want %q", len(long), err, want)
	}
	if ok, err := eval(t, "v.all(p, glob_match(p, '**/*.yaml'))", "a.yaml", "b/c.yaml"); err != nil || !ok {
		t.Errorf("a literal glob over two paths: %v, %v", ok, err)
	}
	if ok, err := eval(t, "glob_match(v[0], '*.yaml') && !glob_match(v[1], '*.yaml')", "a.yaml", "b.txt"); err != nil || !ok {
		t.Errorf("one literal glob in two calls: %v, %v", ok, err)
	}
}

// glob_match reads a path or a glob of MaxArgument bytes, and one a byte
// longer makes the rule unknown, naming the argument; a literal glob of
// MaxArgument bytes loads. Planted breaks: twoPaths refusing MaxArgument
// bytes; its argument counted from 0; compileGlobMatch refusing
// MaxArgument bytes.
func TestGlobMatchReadsArgumentsOfMaxArgumentBytes(t *testing.T) {
	at := strings.Repeat("a", MaxArgument)
	glob := strings.Repeat("a", MaxArgument-1) + "*"
	if ok, err := eval(t, "glob_match(v[0], v[1])", at, glob); err != nil || !ok {
		t.Errorf("a path and a glob of %d bytes: %v, %v", MaxArgument, ok, err)
	}
	for i, args := range [][2]string{{at + "a", "*"}, {"a", glob + "a"}} {
		want := fmt.Sprintf("glob_match: argument %d is %d bytes; a helper reads at most %d", i+1, MaxArgument+1, MaxArgument)
		if _, err := eval(t, "glob_match(v[0], v[1])", args[0], args[1]); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("argument %d of %d bytes: %v, want %q", i+1, MaxArgument+1, err, want)
		}
	}
	literal := "*" + strings.Repeat("a", MaxArgument-1)
	if ok, err := eval(t, "glob_match(v[0], '"+literal+"')", at); err != nil || !ok {
		t.Errorf("a literal glob of %d bytes: %v, %v", len(literal), ok, err)
	}
}

// glob_match over a literal glob costs its globPrice, 1 + (p+1)(g+1)/10
// rounded up, and 2 for the read of v[0]: a path of 9 bytes against a
// glob of 99 costs 101 and 2, and one of 19 bytes 201 and 2. Planted
// break: p-1 for p+1, which charged 81 and 181.
func TestGlobMatchCostsItsPrice(t *testing.T) {
	a, err := compile("glob_match(v[0], '"+strings.Repeat("?", 99)+"')", []string{"v"}, limits{cost: 1 << 62, timeout: time.Minute, grace: stopGrace})
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[int]uint64{9: 103, 19: 203} {
		got, details, err := a.program.ContextEval(context.Background(), map[string]any{"v": []string{strings.Repeat("a", p)}, logVariable: &errorLog{}})
		if err != nil || got != types.False {
			t.Fatalf("a path of %d bytes against 99 ?: %v, %v", p, got, err)
		}
		if cost := *details.ActualCost(); cost != want {
			t.Errorf("a path of %d bytes against a glob of 99: cost %d, want %d", p, cost, want)
		}
	}
}

// A call that compiles its glob pays the glob's bytes too: twenty one-byte
// paths against a kilobyte glob from a value cost more than 15000, and
// against the same glob as a literal, compiled at load, about 4000. Once a
// call of the rule takes its glob from a value, a literal call is charged
// so too, since a value may equal the literal. Planted breaks: the
// compile left out of the price; the dynamic mark ignored.
func TestGlobMatchPricesItsCompile(t *testing.T) {
	glob := strings.Repeat("**/", 340) + "**"
	paths := make([]string, 20)
	for i := range paths {
		paths[i] = "a"
	}
	values := asExtracted(map[string][]string{"v": paths, "g": {glob}}, nil, nil)
	lim := limits{cost: 15000, timeout: time.Minute, grace: stopGrace}
	for expr, over := range map[string]bool{
		"v.all(p, glob_match(p, g[0]))":                                     true,
		"size(g) == 1 && v.all(p, glob_match(p, '" + glob + "'))":           false,
		"v.all(p, glob_match(p, '" + glob + "')) && glob_match(v[0], g[0])": true,
	} {
		a, err := compile(expr, []string{"v", "g"}, lim)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := a.Eval(context.Background(), values)
		if stopped := err != nil && err.Error() == "the evaluation exceeded the cost limit of 15000"; stopped != over || !over && !ok {
			t.Errorf("%.60s... over %d one-byte paths: %v, %v, want stopped %v", expr, len(paths), ok, err, over)
		}
	}
}

// glob_match costs a tenth for each byte of the path, and one more, times
// each of the glob's: a comprehension over long paths stops at the cost
// limit, and over short ones holds. The path helpers cost their bytes.
// Planted break: pathCosts left out of the cost options.
func TestPathHelpersCountTowardTheCostLimit(t *testing.T) {
	long := make([]string, 20)
	for i := range long {
		long[i] = strings.Repeat("a/", 400) + "x.yaml"
	}
	for _, expr := range []string{"v.all(p, glob_match(p, '**/*.yaml'))", "v.all(p, path.base(path.clean(p)) == 'x.yaml')"} {
		a, err := compile(expr, []string{"v"}, limits{cost: 15000, timeout: time.Second, grace: stopGrace})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": long}, nil, nil)); err == nil || err.Error() != "the evaluation exceeded the cost limit of 15000" {
			t.Errorf("%s over 20 paths of %d bytes: %v", expr, len(long[0]), err)
		}
		if ok, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": {"a/x.yaml", "x.yaml"}}, nil, nil)); err != nil || !ok {
			t.Errorf("%s over two short paths: %v, %v", expr, ok, err)
		}
	}
}

// FuzzGlobRegex reads an arbitrary glob: globRegex either refuses it or
// writes a regex RE2 compiles, and glob_match never errs past the glob.
func FuzzGlobRegex(f *testing.F) {
	for _, seed := range []string{"a/**/b", "[!a-z]/*.yaml", `[\]-\x]`, "[+-0]", "**/**", "a[", `\`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, g string) {
		expr, err := globRegex(g)
		if err != nil {
			return
		}
		if _, err := regexp.Compile(expr); err != nil {
			t.Fatalf("glob %q made %q, which RE2 refuses: %v", g, expr, err)
		}
	})
}

// At CostLimit glob_match ends within EvalTimeout, by the CPU time of the
// fastest of three tries of the whole evaluation, which stops on the cost
// limit: globs of MaxArgument bytes, each segment a run of * and a, the
// most instructions a byte, over paths of MaxArgument bytes they never
// match.
func TestGlobMatchAtTheCostLimitEndsInTime(t *testing.T) {
	slowOnly(t)
	globMatchEndsInTime(t)
	glob := strings.Repeat("*a", MaxArgument/2-1) + "*b"
	paths := make([]string, 20)
	for i := range paths {
		paths[i] = strings.Repeat("a", MaxArgument)
	}
	a, err := compile("v.all(p, !glob_match(p, '"+glob+"'))", []string{"v"}, limits{cost: CostLimit, timeout: time.Minute, grace: stopGrace})
	if err != nil {
		t.Fatal(err)
	}
	extracttest.WithinTime(t, EvalTimeout, func() {
		_, err = a.Eval(context.Background(), asExtracted(map[string][]string{"v": paths}, nil, nil))
	}, nil)
	if err == nil || err.Error() != "the evaluation exceeded the cost limit of 1000000" {
		t.Errorf("20 globs of %d bytes: %v", len(glob), err)
	}
}

// An extractor named path still joins its values through dyn(path), and
// path.join() or path.join(sep) on it now names path.join, which takes two
// strings, so the rule does not load rather than reading the list as a
// path.
func TestAnExtractorNamedPathJoinsThroughDyn(t *testing.T) {
	lim := limits{cost: CostLimit, timeout: time.Second, grace: stopGrace}
	for _, c := range []struct{ broken, through string }{
		{"path.join(',') == 'a,b'", "dyn(path).join(',') == 'a,b'"},
		{"path.join() == 'ab'", "dyn(path).join() == 'ab'"},
	} {
		if _, err := compile(c.broken, []string{"path"}, lim); err == nil {
			t.Errorf("%s over an extractor named path loaded", c.broken)
		}
		a, err := compile(c.through, []string{"path"}, lim)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := a.Eval(context.Background(), asExtracted(map[string][]string{"path": {"a", "b"}}, nil, nil)); err != nil || !ok {
			t.Errorf("%s: %v, %v", c.through, ok, err)
		}
	}
}

// globMatchEndsInTime holds the shapes of glob a short path prices lowest
// against their compile to half of EvalTimeout at CostLimit, by the CPU
// time of the fastest of three tries: kilobyte globs of ** segments, of *a
// and of ?, over one-byte paths, each glob from a value, which every call
// compiles, and the ** glob as a literal, which none does. Uncharged, the
// ** glob from a value ran 6 s. Planted breaks: the compile left out of
// the price; the literal glob left unplanned.
func globMatchEndsInTime(t *testing.T) {
	t.Helper()
	stars := strings.Repeat("**/", 340) + "**"
	paths := make([]string, 16384)
	for i := range paths {
		paths[i] = "a"
	}
	for expr, glob := range map[string]string{
		"size(v.filter(p, glob_match(p, g[0]))) >= 0":                            stars,
		"size(v.filter(p, glob_match(p, g[1]))) >= 0":                            strings.Repeat("*a", MaxArgument/2),
		"size(v.filter(p, glob_match(p, g[2]))) >= 0":                            strings.Repeat("?", MaxArgument),
		"size(g) == 3 && size(v.filter(p, glob_match(p, '" + stars + "'))) >= 0": stars,
	} {
		a, err := compile(expr, []string{"v", "g"}, limits{cost: CostLimit, timeout: time.Minute, grace: stopGrace})
		if err != nil {
			t.Fatal(err)
		}
		values := asExtracted(map[string][]string{"v": paths, "g": {stars, strings.Repeat("*a", MaxArgument/2), strings.Repeat("?", MaxArgument)}}, nil, nil)
		extracttest.WithinTime(t, EvalTimeout/2, func() {
			_, err = a.Eval(context.Background(), values)
		}, nil)
		if err == nil || err.Error() != "the evaluation exceeded the cost limit of 1000000" {
			t.Errorf("%.60s... over %d one-byte paths of %d-byte glob: %v", expr, len(paths), len(glob), err)
		}
	}
}
