package bazel

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// moduleFile is a MODULE.bazel as rules_go's users write one.
const moduleFile = `module(name = "app", version = "1.0", compatibility_level = 0x10)

bazel_dep(name = "rules_go", version = "0.50.1")
bazel_dep(name = "gazelle", version = "0.38.0", dev_dependency = True)
bazel_dep(
    name = "rules_python",
    version = PY_VERSION,
)
bazel_dep(name = "platforms")

go_sdk = use_extension("@rules_go//go:extensions.bzl", "go_sdk")
go_sdk.download(version = "1.23.1")
maven.install(artifacts = [
    "junit:junit:4.13.2",
    "com.google.guava:guava:" + GUAVA,
], max = -1)
`

// The arg of the call where selects is a value at its line, keyed by the
// arg, with where as its condition; with no where, every call of the name
// gives its arg, a name the file computes as written and not literal, and
// a call that leaves the arg out gives none. A dotted name selects the
// method a file calls. Planted breaks: call matching on the last name of
// a dotted callee alone; a where whose literal differs still matching.
func TestTheArgOfTheCallWhereSelectsIsTheValue(t *testing.T) {
	f := accepttest.File("MODULE.bazel", moduleFile)
	same(t, read(t, "bazel_dep", "version", "name=rules_go", f), `MODULE.bazel:3=0.50.1 key version when name = "rules_go"`)
	same(t, read(t, "bazel_dep", "version", "", f),
		"MODULE.bazel:3=0.50.1 key version",
		"MODULE.bazel:4=0.38.0 key version",
		"MODULE.bazel:7=PY_VERSION (not literal) key version")
	same(t, read(t, "go_sdk.download", "version", "", f), "MODULE.bazel:12=1.23.1 key version")
	same(t, read(t, "download", "version", "", f), "no value: no call of download in MODULE.bazel")
	same(t, read(t, "bazel_dep", "version", "name=rules_go,dev_dependency=True", f), `no value: no call of bazel_dep where name = "rules_go", dev_dependency = "True" in MODULE.bazel`)
	same(t, read(t, "bazel_dep", "version", "name=gazelle,dev_dependency=True", f), `MODULE.bazel:4=0.38.0 key version when name = "gazelle", dev_dependency = "True"`)
	same(t, read(t, "bazel_dep", "version", "name=platforms", f), `no value: 1 call of bazel_dep where name = "platforms" in MODULE.bazel, and none passes version`)
}

// A literal is a string with its escapes read, an int in decimal, a minus
// sign before one included, True, False or None; a hex or octal int past
// 64 bits is returned as written, not literal; each item of a list or a
// tuple is a value of its own, and an item the file computes is not
// literal. Planted breaks: literal reading a hex int as written; the
// minus sign dropped; -0 written as -0; a list given as one value; a hex
// int past 64 bits read as literal; an empty triple quoted string read as
// its quotes; a backslash and a line end kept in a string; a hex int that
// ends in e and a sign refused, which Bazel reads as a sum, a hex or
// octal operand after the sign included.
func TestALiteralIsTheValueBazelReads(t *testing.T) {
	f := accepttest.File("MODULE.bazel", moduleFile)
	same(t, read(t, "module", "compatibility_level", "", f), "MODULE.bazel:1=16 key compatibility_level")
	same(t, read(t, "maven.install", "max", "", f), "MODULE.bazel:16=-1 key max")
	same(t, read(t, "maven.install", "artifacts", "", f),
		"MODULE.bazel:14=junit:junit:4.13.2 key artifacts",
		`MODULE.bazel:15="com.google.guava:guava:" + GUAVA (not literal) key artifacts`)
	g := accepttest.File("BUILD", "f(a = 0o17, b = -0, c = None, d = False, e = ('x', 0), g = '\\t\\'\\101', h = r'\\d', i = 1.5, j = 0, k = \"\"\"x\ny\"\"\", l = +1, m = 0xFFFFFFFFFFFFFFFF, n = 0x10000000000000000)\n")
	for arg, want := range map[string]string{
		"a": "BUILD:1=15 key a", "b": "BUILD:1=0 key b", "c": "BUILD:1=None key c", "d": "BUILD:1=False key d",
		"g": "BUILD:1=\t'A key g", "h": `BUILD:1=\d key h`, "i": "BUILD:1=1.5 (not literal) key i", "j": "BUILD:1=0 key j",
		"k": "BUILD:1=x\ny key k", "l": "BUILD:2=+1 (not literal) key l",
		"m": "BUILD:2=18446744073709551615 key m", "n": "BUILD:2=0x10000000000000000 (not literal) key n",
	} {
		same(t, read(t, "f", arg, "", g), want)
	}
	same(t, read(t, "f", "e", "", g), "BUILD:1=x key e", "BUILD:1=0 key e")
	h := accepttest.File("BUILD", "f(o = \"\"\"\"\"\", p = \"x\\\ny\", q = 0xe+5, r = 0x1E-1, s = 0xE+0x1, u = 0x1e+0o7)\n")
	for arg, want := range map[string]string{
		"o": "BUILD:1= key o", "p": "BUILD:1=xy key p",
		"q": "BUILD:2=0xe+5 (not literal) key q", "r": "BUILD:2=0x1E-1 (not literal) key r",
		"s": "BUILD:2=0xE+0x1 (not literal) key s", "u": "BUILD:2=0x1e+0o7 (not literal) key u",
	} {
		same(t, read(t, "f", arg, "", h), want)
	}
}

// A string Bazel holds otherwise than the file shows is not literal: an
// octal escape past \177, which Bazel holds as one Latin-1 byte, and a
// CR, which Bazel and buildtools read apart. Planted breaks: unescape
// taking every octal escape as literal; stringValue keeping a CR.
func TestAStringBazelHoldsOtherwiseIsNotLiteral(t *testing.T) {
	g := accepttest.File("BUILD", "f(a = \"\\303\\251\", b = \"a\rb\", c = r'a\\\rb', d = \"\\177\")\n")
	same(t, read(t, "f", "a", "", g), `BUILD:1="\303\251" (not literal) key a`)
	same(t, read(t, "f", "b", "", g), "BUILD:1=\"a\rb\" (not literal) key b")
	same(t, read(t, "f", "c", "", g), "BUILD:2=r'a\\\rb' (not literal) key c")
	same(t, read(t, "f", "d", "", g), "BUILD:3=\x7f key d")
}

// A value is not literal where the call may run more than once or not at
// all, or is part of a value the file computes: in a def's body, a
// comprehension, an if expression, a lambda or an operand. A call that is
// a statement, the value of an assignment, or an argument or an item
// inside one, runs once, and its literals are. Planted breaks: sure
// always true; carries taking an assignment's target; carries taking an
// operand.
func TestACallThatMayNotRunOnceGivesNoLiteral(t *testing.T) {
	bzl := accepttest.File("defs.bzl", `x = f(v = "top")
y = [g(f(v = "nested"))]
def m(name):
    f(v = "in def")
z = [f(v = "comp") for i in range(2)]
w = f(v = "a") if c else 1
u = h + f(v = "operand")
p = (f(v = "paren"),)
`)
	same(t, read(t, "f", "v", "", bzl),
		"defs.bzl:1=top key v",
		"defs.bzl:2=nested key v",
		"defs.bzl:4=in def (not literal) key v",
		"defs.bzl:5=comp (not literal) key v",
		"defs.bzl:6=a (not literal) key v",
		"defs.bzl:7=operand (not literal) key v",
		"defs.bzl:8=paren key v")
}

// A call whose positional arguments, *args or **kwargs may pass the arg
// gives the call as written, not literal; where they may pass a where
// key, or where the file computes it, the call may match, and its arg is
// not literal. A call that leaves a where key out with nothing that may
// pass it does not match. Planted breaks: lookup ignoring a **kwargs; the
// call matching on a computed where key as certain.
func TestAnArgThatOnlyTheCalleeResolvesIsNotLiteral(t *testing.T) {
	bzl := accepttest.File("defs.bzl", `f("x", "1")
f(name = "x", **kw)
f(name = N, version = "2")
f(version = "3", *a)
f(version = "4")
`)
	same(t, read(t, "f", "version", "name=x", bzl),
		`defs.bzl:1=f("x", "1") (not literal) key version when name = "x"`,
		`defs.bzl:2=f(name = "x", **kw) (not literal) key version when name = "x"`,
		`defs.bzl:3=2 (not literal) key version when name = "x"`,
		`defs.bzl:4=3 (not literal) key version when name = "x"`)
	same(t, read(t, "f", "version", "", bzl),
		`defs.bzl:1=f("x", "1") (not literal) key version`,
		`defs.bzl:2=f(name = "x", **kw) (not literal) key version`,
		"defs.bzl:3=2 key version",
		"defs.bzl:4=3 key version",
		"defs.bzl:5=4 key version")
}

// True, False and None are literal only where the file does not bind
// them: an assignment, a load, a def or a for may. Planted break: binding
// noting no load.
func TestAConstantTheFileBindsIsNotLiteral(t *testing.T) {
	for _, bind := range []string{"True = 1", "(a, True) = (1, 2)", `load(":x.bzl", True = "t")`, "def True():\n    pass", "def g(True = 1):\n    pass", "[1 for True in []]"} {
		bzl := accepttest.File("defs.bzl", bind+"\nf(v = True, w = False)\n")
		same(t, read(t, "f", "v", "", bzl), "defs.bzl:"+lineOf(bind)+"=True (not literal) key v")
		same(t, read(t, "f", "w", "", bzl), "defs.bzl:"+lineOf(bind)+"=False key w")
	}
	same(t, read(t, "f", "v", "", accepttest.File("defs.bzl", "x = True\nf(v = True)\n")), "defs.bzl:2=True key v")
}

// lineOf is the line after bind, where the call is.
func lineOf(bind string) string { return string(rune('2' + strings.Count(bind, "\n"))) }

// A dict, or a list or a tuple in a list, holds no value to compare and
// is an error naming its line. Planted break: value returning a dict's
// text.
func TestADictIsNoValue(t *testing.T) {
	same(t, read(t, "f", "v", "", accepttest.File("BUILD", "f(\n  v = {\"a\": 1},\n)\n")), "error: BUILD:2: the arg v holds a dict, or a list in a list, which is no value to compare")
	same(t, read(t, "f", "v", "", accepttest.File("BUILD", "f(v = [\"a\",\n  [\"b\"]])\n")), "error: BUILD:2: the arg v holds a dict, or a list in a list, which is no value to compare")
}

// Lines are counted as errata counts them: a lone CR ends a line, which
// buildtools does not count. Planted break: line taking buildtools' line.
func TestALoneCREndsALine(t *testing.T) {
	same(t, read(t, "f", "v", "", accepttest.File("BUILD", "# a\rb\r\nf(v = 1)\n")), "BUILD:3=1 key v")
}

// A MODULE.bazel that includes a file the request does not carry gives
// an error, values found or not, since calls in the included file would
// go unread, a call with a keyword named include among them; with the
// file sent, it is read. Planted breaks: unsent ignoring the request's
// files; values found answered before the includes are checked; a
// keyword's name taken as the file's binding of include.
func TestAnIncludedFileNotSentIsAnError(t *testing.T) {
	m := accepttest.File("MODULE.bazel", "include(\"//deps:go.MODULE.bazel\")\ninclude(\"//:py.MODULE.bazel\")\ninclude(\"//t.MODULE.bazel\")\n")
	same(t, read(t, "bazel_dep", "version", "", m), "error: MODULE.bazel includes deps/go.MODULE.bazel, py.MODULE.bazel, t.MODULE.bazel/t.MODULE.bazel, which the entry does not send, and calls of bazel_dep there would go unread; add them to files")
	some := accepttest.File("MODULE.bazel", "bazel_dep(name = \"a\", version = \"1\")\ninclude(\"//deps:go.MODULE.bazel\")\n")
	same(t, read(t, "bazel_dep", "version", "name=a", some), `error: MODULE.bazel includes deps/go.MODULE.bazel, which the entry does not send, and calls of bazel_dep where name = "a" there would go unread; add them to files`)
	keyword := accepttest.File("MODULE.bazel", "bazel_dep(name = \"a\", version = \"1\", include = None)\ninclude(\"//deps:go.MODULE.bazel\")\n")
	same(t, read(t, "bazel_dep", "version", "", keyword), "error: MODULE.bazel includes deps/go.MODULE.bazel, which the entry does not send, and calls of bazel_dep there would go unread; add them to files")
	sent := accepttest.File("MODULE.bazel", "include(\"//deps:go.MODULE.bazel\")\n")
	same(t, read(t, "bazel_dep", "version", "", sent, accepttest.File("deps/go.MODULE.bazel", "bazel_dep(name = \"x\", version = \"1\")\n")), "deps/go.MODULE.bazel:1=1 key version")
}

// Files sent that include one another in a cycle are refused, as Bazel
// 9.3.3 refuses them ("include() cycle detected"), naming the files of
// the cycle from the first the walk meets, in the request's order: a
// file that includes itself, by its clean name too, and a cycle a
// MODULE.bazel reaches through a segment. A file two others include is
// no cycle, and its values are read. Planted breaks: extract never
// looking for a cycle; visit leaving a file it finished on the path; the
// including file's name taken as sent.
func TestAnIncludeCycleIsAnError(t *testing.T) {
	self := "include(\"//:a.MODULE.bazel\")\np.s(a = \"v\")\n"
	const selfWant = "error: a.MODULE.bazel includes a.MODULE.bazel; Bazel refuses a cycle of includes"
	same(t, read(t, "p.s", "a", "", accepttest.File("a.MODULE.bazel", self)), selfWant)
	same(t, read(t, "p.s", "a", "", accepttest.File("./a.MODULE.bazel", self)), selfWant)
	root := accepttest.File("MODULE.bazel", "include(\"//sub:a.MODULE.bazel\")\n")
	a := accepttest.File("sub/a.MODULE.bazel", "include(\"//:b.MODULE.bazel\")\n")
	b := accepttest.File("b.MODULE.bazel", "include(\"//sub:a.MODULE.bazel\")\n")
	same(t, read(t, "p.s", "a", "", root, a, b), "error: sub/a.MODULE.bazel includes b.MODULE.bazel, which includes sub/a.MODULE.bazel; Bazel refuses a cycle of includes")
	diamond := accepttest.File("MODULE.bazel", "include(\"//:a.MODULE.bazel\")\ninclude(\"//:b.MODULE.bazel\")\n")
	toC := "include(\"//:c.MODULE.bazel\")\n"
	c := accepttest.File("c.MODULE.bazel", "p.s(a = \"v\")\n")
	same(t, read(t, "p.s", "a", "", diamond, accepttest.File("a.MODULE.bazel", toC), accepttest.File("b.MODULE.bazel", toC), c), "c.MODULE.bazel:1=v key a")
}

// An include is looked up by its clean name (sent.Index), so a file sent
// as ./deps/go.MODULE.bazel is the one //deps:go.MODULE.bazel names; a
// request that sends two paths of one clean name is refused, since a
// lookup could not tell which one the include names. errata sends
// neither. Planted breaks: unsent matching each file's path as sent;
// extract dropping Index's error.
func TestAnIncludeIsLookedUpByItsCleanName(t *testing.T) {
	m := accepttest.File("MODULE.bazel", "include(\"//deps:go.MODULE.bazel\")\n")
	dot := accepttest.File("./deps/go.MODULE.bazel", "bazel_dep(name = \"x\", version = \"1\")\n")
	same(t, read(t, "bazel_dep", "version", "", m, dot), "./deps/go.MODULE.bazel:1=1 key version")
	again := accepttest.File("deps/go.MODULE.bazel", "bazel_dep(name = \"x\", version = \"2\")\n")
	same(t, read(t, "bazel_dep", "version", "", m, dot, again), "error: ./deps/go.MODULE.bazel and deps/go.MODULE.bazel name one file, deps/go.MODULE.bazel, and errata sends each file once")
}

// An include in parentheses is a statement at the top of the file all the
// same, since Bazel's parser keeps no parentheses: Bazel 9.3.3 reads
// (include(...)), so the plugin follows it, and an include of a file the
// request does not hold makes the rule unknown, as without them. Planted
// break: topLevel taking only a statement with no parentheses.
func TestAnIncludeInParenthesesIsRead(t *testing.T) {
	deps := accepttest.File("deps/go.MODULE.bazel", "bazel_dep(name = \"x\", version = \"1\")\n")
	for _, data := range []string{"(include(\"//deps:go.MODULE.bazel\"))\n", "((include(\"//deps:go.MODULE.bazel\")))\n"} {
		same(t, read(t, "bazel_dep", "version", "", accepttest.File("MODULE.bazel", data), deps), "deps/go.MODULE.bazel:1=1 key version")
		same(t, read(t, "bazel_dep", "version", "", accepttest.File("MODULE.bazel", data)), "error: MODULE.bazel includes deps/go.MODULE.bazel, which the entry does not send, and calls of bazel_dep there would go unread; add them to files")
	}
}

// Bazel reads an include's //pkg:name from the repository's root in every
// segment, not from the including file's directory, and the request's
// paths are from that root: a segment in sub/ that includes //sub:b reads
// sub/b, one that includes //:b reads b. A segment sent without the
// MODULE.bazel resolves the same way. Where sub/a includes //:b and the
// request sends sub/b but not b, the rule is unknown, not sub/b's value
// alone. Planted break: labelPath joining the including file's directory.
func TestAnIncludeIsReadFromTheRepositorysRoot(t *testing.T) {
	root := accepttest.File("MODULE.bazel", "include(\"//sub:a.MODULE.bazel\")\n")
	tag := func(a string) string { return "p.s(a = \"" + a + "\")\n" }
	for _, row := range []struct {
		include, path, want string
	}{
		{"//sub:b.MODULE.bazel", "sub/b.MODULE.bazel", "sub/b.MODULE.bazel:1=v key a"},
		{"//:b.MODULE.bazel", "b.MODULE.bazel", "b.MODULE.bazel:1=v key a"},
		{"//other:b.MODULE.bazel", "other/b.MODULE.bazel", "other/b.MODULE.bazel:1=v key a"},
	} {
		a := accepttest.File("sub/a.MODULE.bazel", "include(\""+row.include+"\")\n")
		same(t, read(t, "p.s", "a", "", root, a, accepttest.File(row.path, tag("v"))), row.want)
		same(t, read(t, "p.s", "a", "", a, accepttest.File(row.path, tag("v"))), row.want)
	}
	shadow := accepttest.File("MODULE.bazel", "include(\"//sub:a.MODULE.bazel\")\ninclude(\"//sub:b.MODULE.bazel\")\n")
	a := accepttest.File("sub/a.MODULE.bazel", "include(\"//:b.MODULE.bazel\")\n")
	same(t, read(t, "p.s", "a", "", shadow, a, accepttest.File("sub/b.MODULE.bazel", tag("sub"))), "error: sub/a.MODULE.bazel includes b.MODULE.bazel, which the entry does not send, and calls of p.s there would go unread; add them to files")
	same(t, read(t, "p.s", "a", "", shadow, a, accepttest.File("sub/b.MODULE.bazel", tag("sub")), accepttest.File("b.MODULE.bazel", tag("root"))), "sub/b.MODULE.bazel:1=sub key a", "b.MODULE.bazel:1=root key a")
}

// An include whose label the file joins from strings with + reads the
// file they spell, as Bazel does; one whose label the file computes
// otherwise makes the rule unknown, since the plugin evaluates nothing.
// Planted breaks: joined taking no +; a computed label taken as no
// include.
func TestAnIncludesJoinedLabelIsRead(t *testing.T) {
	m := accepttest.File("MODULE.bazel", "include(\"//:a\" + (\".MODULE\" + \".bazel\"))\n")
	same(t, read(t, "p.s", "a", "", m, accepttest.File("a.MODULE.bazel", "p.s(a = \"v\")\n")), "a.MODULE.bazel:1=v key a")
	c := accepttest.File("MODULE.bazel", "L = \"//:a.MODULE.bazel\"\ninclude(L)\n")
	same(t, read(t, "p.s", "a", "", c, accepttest.File("a.MODULE.bazel", "p.s(a = \"v\")\n")), "error: MODULE.bazel:2: the include's label is a value the file computes, which the plugin does not evaluate, so the file it includes, and the calls there, are unknown")
}

// A file whose name is no Bazel file's, one that is not UTF-8 and one
// that does not parse are errors naming the file, and the line where
// there is one. Planted breaks: read skipping the name; parseError
// giving buildtools' line.
func TestAFileBazelCannotReadIsAnError(t *testing.T) {
	same(t, read(t, "f", "v", "", accepttest.File("x.star", "f(v = 1)\n")), "error: x.star: no Bazel file by its name; the kind reads BUILD, BUILD.bazel and a name like x.BUILD or BUILD.x; WORKSPACE and WORKSPACE.bazel; MODULE.bazel and x.MODULE.bazel; REPO.bazel; VENDOR.bazel; a .bzl file")
	same(t, read(t, "f", "v", "", accepttest.File("BUILD", "f(v = \"\xff\")\n")), "error: BUILD is not UTF-8")
	same(t, read(t, "f", "v", "", accepttest.File("BUILD", "# a\rb\nf(v = \n")), "error: BUILD:4: syntax error")
}
