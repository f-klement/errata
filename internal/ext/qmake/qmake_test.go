package qmake

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// describe offers protocol 1 and the plugin chooses it, naming itself qmake
// at its version, with its one field required.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	if d.Protocol != 1 || d.Name != "qmake" || d.Version != Version || d.Where != wire.WhereFiles ||
		len(d.Fields) != 1 || d.Fields[0].Name != "variable" || d.Fields[0].Type != wire.TypeString || !d.Fields[0].Required {
		t.Fatalf("got %s", out)
	}
}

// A build writes the spec out, labels it with the variable, and says the
// kind may return a value that is not literal; a spec the kind cannot read
// is refused with the reason. Planted break: parseSpec passing a name with
// a blank.
func TestBuild(t *testing.T) {
	b := ext.Build(t, `{"variable": "target.path"}`)
	if b.Error != nil || string(b.Spec) != `{"variable":"target.path"}` || b.Description.Label != "qmake, target.path" || !b.Description.NotLiteral || b.Description.Shape != wire.ShapeFlat {
		t.Fatalf("got %s, %+v, %v", b.Spec, b.Description, b.Error)
	}
	for spec, want := range map[string]string{
		`{}`:                        "variable is required",
		`{"variable": "A B"}`:       `variable is "A B", which is no name of a qmake variable`,
		`{"variable": "1A"}`:        `variable is "1A"`,
		`{"variable": "A", "x": 1}`: `unknown field "x"`,
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// project is a .pro file with each operator, quotes, a continued line,
// comments and a scope of each form.
const project = "TEMPLATE = app\n" +
	"VERSION = 1.2.3 # the release\n" +
	"X = a b\n" +
	"X += c\n" +
	"X -= a\n" +
	"X *= c d\n" +
	"Y = \"q r\" s\n" +
	"E = x \\\n" +
	"  y\n" +
	"H = a#b\n" +
	"Z = $$X\n" +
	"W = $${X}x\n" +
	"unix: S = u\n" +
	"win32 {\n" +
	"    S += w\n" +
	"    X += w\n" +
	"}\n" +
	"QT += network\n"

// cellsIn are the cells of the variable name in the project files, the
// first the project.
func cellsIn(t tb, name string, files ...wire.File) string {
	t.Helper()
	return strings.Join(cells(ext.Extract(t, `{"variable": "`+name+`"}`, files...)), " | ")
}

// Each operator gives the list qmake builds, each element at the line
// that writes it; a reference to a closed list of literal elements is
// that list; a scope's element is not literal; a variable the project does
// not first set with = has the elements it adds, which qmake's own come
// before. Planted breaks: the subtraction leaving the element; *= adding
// one the list holds; a continued line's element at the first line; the
// comment kept; a scope's += literal.
func TestOperators(t *testing.T) {
	f := accepttest.File("app.pro", project)
	for name, want := range map[string]string{
		"VERSION": "app.pro:2=1.2.3 [VERSION]",
		"X":       "app.pro:3=b [X] | app.pro:4=c [X] | app.pro:6=d [X] | app.pro:16=w [X] not literal",
		"Y":       `app.pro:7=q r [Y] | app.pro:7=s [Y]`,
		"E":       "app.pro:8=x [E] | app.pro:9=y [E]",
		"H":       "app.pro:10=a [H]",
		"Z":       "app.pro:3=b [Z] | app.pro:4=c [Z] | app.pro:6=d [Z]",
		"W":       "app.pro:12=$${X}x [W] not literal",
		"S":       "app.pro:13=u [S] not literal | app.pro:15=w [S] not literal",
		"QT":      "app.pro:18=network [QT]",
		"NONE":    "no value: app.pro and the files it includes leave NONE empty, or set it only where qmake reads what errata does not; qmake may set it before or after the project",
	} {
		if got := cellsIn(t, name, f); got != want {
			t.Errorf("%s: got  %s\nwant %s", name, got, want)
		}
	}
}

// An = outside a scope makes the list literal again, whatever came before:
// a scope, or a statement errata does not follow, which makes every
// element before it not literal. A reference to a list a scope touched is
// not literal. Planted break: taint leaving elements literal.
func TestStatementsErrataDoesNotFollow(t *testing.T) {
	f := accepttest.File("app.pro", "A = 1\nB = 2\nload(something)\nB = 3\nC = $$A\nmessage(hi)\nD = 4\n")
	for name, want := range map[string]string{
		"A": "app.pro:1=1 [A] not literal",
		"B": "app.pro:4=3 [B]",
		"C": "app.pro:5=$$A [C] not literal",
		"D": "app.pro:7=4 [D]",
	} {
		if got := cellsIn(t, name, f); got != want {
			t.Errorf("%s: got  %s\nwant %s", name, got, want)
		}
	}
}

// After an error() or a requires(), even in a scope, qmake may stop, so
// what the project sets after it is not literal, and what it set before
// stays literal. Planted break: stopped never set.
func TestAfterAnError(t *testing.T) {
	f := accepttest.File("app.pro", "A = 1\n!exists(x): error(no x)\nA += 2\nB = 3\n")
	if got := cellsIn(t, "A", f); got != "app.pro:1=1 [A] | app.pro:3=2 [A] not literal" {
		t.Errorf("got %s", got)
	}
	if got := cellsIn(t, "B", f); got != "app.pro:4=3 [B] not literal" {
		t.Errorf("got %s", got)
	}
}

// include() walks a .pri the request carries in place, from the including
// file's directory, a scope's include as a scope; one it does not carry is
// an error naming the file to add, and one outside the repository is
// refused. Planted breaks: the path read from the top, not the file's
// directory; an include in a scope walked as unconditional.
func TestIncludes(t *testing.T) {
	pro := accepttest.File("src/app.pro", "VERSION = 1.0\ninclude(../common/common.pri)\nunix: include(unix.pri)\n")
	common := accepttest.File("common/common.pri", "DEFINES += COMMON\nVERSION = 2.0\n")
	unix := accepttest.File("src/unix.pri", "DEFINES += UNIX\n")
	if got := cellsIn(t, "VERSION", pro, common, unix); got != "common/common.pri:2=2.0 [VERSION]" {
		t.Errorf("got %s", got)
	}
	if got := cellsIn(t, "DEFINES", pro, common, unix); got != "common/common.pri:1=COMMON [DEFINES] | src/unix.pri:1=UNIX [DEFINES] not literal" {
		t.Errorf("got %s", got)
	}
	if got := cellsIn(t, "VERSION", pro, common); !strings.Contains(got, "src/app.pro:3: the project includes src/unix.pri, which the entry does not send; add it to the entry's files") {
		t.Errorf("got %s", got)
	}
	out := accepttest.File("app.pro", "include(../x.pri)\n")
	if got := cellsIn(t, "VERSION", out); !strings.Contains(got, `names a file outside the repository`) {
		t.Errorf("got %s", got)
	}
	loop := accepttest.File("a.pri", "include(a.pri)\n")
	if got := cellsIn(t, "X", loop); !strings.Contains(got, "include() nests more than 32 deep") {
		t.Errorf("got %s", got)
	}
}

// What qmake reads otherwise than errata can say is refused: a scope never
// closed, a } that closes none, a brace in a value, a lone CR, a NUL, a \
// before a comment. Planted break: checkBytes passing a lone CR.
func TestRefusals(t *testing.T) {
	for body, want := range map[string]string{
		"unix {\nA = 1\n":   "a scope is never closed",
		"}\n":               "a } that closes no scope",
		"A = a}\n":          "a { or a } in a value",
		"A = 1\rB = 2\n":    "a CR that ends a line alone",
		"A = 1\x00\n":       "a NUL byte",
		"A = 1 \\ # c\nB\n": `a \ before a comment`,
		"A = 1 # c \\\nB\n": `a comment that ends in a \`,
		"A = \xff\n":        "not UTF-8",
	} {
		if got := cellsIn(t, "A", accepttest.File("a.pro", body)); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, want) {
			t.Errorf("%q: got %s, want %s", body, got, want)
		}
	}
}

// The plugin's values pass errata's acceptance of a reply as they are.
func TestRepliesPassAcceptance(t *testing.T) {
	b := ext.Build(t, `{"variable": "X"}`)
	_, got, err := ext.Accept(t, b, accepttest.File("app.pro", project))
	if err != nil || len(got) != 4 || got[0].Text != "b" || got[0].At != (check.Location{File: "app.pro", Line: 3}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}
