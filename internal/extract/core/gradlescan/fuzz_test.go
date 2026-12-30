package gradlescan

import (
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The scan reads any file in either DSL into declarations whose lines and
// expressions lie inside the file, each expression at the line its start
// is on, until the end or a refusal that names a line inside the file, and
// never panics.
func FuzzScan(f *testing.F) {
	f.Add("plugins {\n  id 'java'\n  id 'x' version '1' apply false\n}\nversion = '1.0'\ndependencies { implementation \"g:a:${v}\" }\n")
	f.Add("plugins {\n  kotlin(\"jvm\") version \"2.2.0\"\n  `java-library`\n}\nval a: String by project\nval b by extra(\"1\")\n")
	f.Add("android {\n  defaultConfig {\n    minSdkVersion 24\n  }\n}\next { a = '1'; set('b', '2') }\n")
	f.Add("dependencies {\n  implementation('g:a:1') {\n    version { strictly '1.0' }\n  }\n  api group: 'g', name: 'b', version: \"$v\"\n}\n")
	f.Add("if (x) {\n  version = '1'\n} else version = '2'\nafterEvaluate { a = b }\ndef f(x) { x }\n")
	f.Add("version = \"\"\"\n${a}\n$b.c\n\"\"\"\nx = [a: 1, b: [2, 3]]\n")
	f.Add("version = $$\"$x$$y ${z}\"\nextra[\"c\"] = \"\\u0041\"\n@Suppress(\"x\") val q = 1\n")
	f.Add(strings.Repeat("a {", 1001))
	f.Add("a = " + strings.Repeat("f(", 1001))
	f.Fuzz(func(t *testing.T, data string) {
		for _, dsl := range []DSL{Groovy, Kotlin} {
			checkScan(t, []byte(data), dsl)
		}
	})
}

// checkScan fails unless every declaration of data in dsl, and each
// expression in it, lies inside data at the line it says, and a refusal
// names a line inside it.
func checkScan(t *testing.T, data []byte, dsl DSL) {
	t.Helper()
	last := lineend.Line(data, len(data))
	err := Scan(data, dsl, nil, func(d Decl) error {
		if d.Line < 1 || d.Line > last {
			t.Fatalf("%s at line %d of %d", renderDecl(d), d.Line, last)
		}
		for _, e := range []*Expr{d.Value, d.Version, d.Apply} {
			checkExpr(t, data, e)
		}
		for _, a := range append(d.Args, d.Rich...) {
			checkExpr(t, data, a.Value)
		}
		return nil
	})
	if err == nil {
		return
	}
	line := 0
	if e, ok := errors.AsType[*Error](err); ok {
		line = e.Line
	} else if d, ok := errors.AsType[*DepthError](err); ok {
		line = d.Line
	} else {
		t.Fatalf("refusal %T %v", err, err)
	}
	if line < 1 || line > last {
		t.Fatalf("refusal at line %d of %d: %v", line, last, err)
	}
}

// checkExpr fails unless e and the expressions in it lie inside data, each
// at the line its start is on.
func checkExpr(t *testing.T, data []byte, e *Expr) {
	t.Helper()
	if e == nil {
		return
	}
	if e.Start < 0 || e.End < e.Start || e.End > len(data) {
		t.Fatalf("expression %s at %d to %d, in %d bytes", render(e), e.Start, e.End, len(data))
	}
	if want := lineend.Line(data, e.Start); e.Line != want {
		t.Fatalf("expression %s (%q) at line %d, want %d", render(e), e.Text(data), e.Line, want)
	}
	for _, p := range e.Parts {
		checkExpr(t, data, p.Code)
	}
	for _, s := range e.Steps {
		checkExpr(t, data, s.Value)
		for _, a := range s.Args {
			checkExpr(t, data, a.Value)
		}
	}
	for _, i := range e.Items {
		checkExpr(t, data, i)
	}
	for _, a := range e.Args {
		checkExpr(t, data, a.Value)
	}
}

// The property the catalog asks of every extractor, held here for the scan
// the Gradle readers build on: every declaration's and every value's line
// lies inside its file, over scripts of each shape the scan reads. The
// planted break: a $name template of a string over several lines put on
// the string's first line.
func TestEveryLineLiesInsideItsFile(t *testing.T) {
	for _, src := range []string{
		"", "\n", "a = 1", "a = 1\r\nb = 2\r", "version = '''\n\n'''\nx = 2",
		"v = \"\"\"\n\n${a}\n$b\n\"\"\"\n", "v = \"\"\"\n\n${\n a\n}\"\"\"\n",
		"dependencies {\n implementation(\n 'g:a:1'\n )\n}", "plugins {\n id 'a'\n}\n",
		"dependencies {\n api group: 'g',\n name: 'a'\n}\n", "val a by extra(\n\"1\")\n",
		"plugins {\n`java`\n}", "x = [\na: 1\n]\n", "a {", "}",
	} {
		for _, dsl := range []DSL{Groovy, Kotlin} {
			checkScan(t, []byte(src), dsl)
		}
	}
}

// The scan's depth limit is core's, so a reader on it refuses the depth
// every reader does.
func TestMaxDepthIsCores(t *testing.T) {
	if MaxDepth != core.MaxDepth {
		t.Errorf("MaxDepth is %d, core's %d", MaxDepth, core.MaxDepth)
	}
}

// The scan takes time in proportion to the script (extracttest.WithinTime,
// ADR 0003), over statements, command chains, templates, arguments and
// names the parser looks ahead past. The planted break: the rest of
// the file read for each token's text.
func TestIsLinear(t *testing.T) {
	slowOnly(t)
	for _, unit := range []string{
		"a = 1\n", "a b c d ", "v = \"${a}$b\" ", "f(x, ", "implementation 'g:a:1', ", "def ", "x.",
		"dependencies { ", "[a: ",
	} {
		for _, dsl := range []DSL{Groovy, Kotlin} {
			scanning := func(size int) func() {
				src := []byte(strings.Repeat(unit, size/len(unit)))
				return func() { _ = Scan(src, dsl, nil, func(Decl) error { return nil }) }
			}
			extracttest.WithinTime(t, 0, scanning(256<<10), scanning(64<<10))
		}
	}
}
