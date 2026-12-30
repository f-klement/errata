package nix

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

// The generator composes Nix files from the forms the kind reads and the
// forms around them it must not misread: sets, rec sets and lets with
// attribute paths that merge or clash, inherit, with and assert, strings
// with escapes and interpolations, indented strings with their indents,
// escapes and blank lines, numbers, true, false and null, which a let may
// rebind, paths, URIs, lists, and expressions Nix computes. Each case reads
// one of the paths it wrote, or a let binding at the top, or a path with a
// *. Its seeds are fixed, so the corpus is the same at every run.

// genSeeds are the generator's seeds, and genPerSeed the cases of each.
var (
	genSeeds   = []uint64{61, 1729, 4099, 6113, 8191, 2357, 3571, 7477}
	genPerSeed = 160
)

// generate is the generated corpus, without Nix's answers.
func generate(t *testing.T) []*oracleCase {
	t.Helper()
	var out []*oracleCase
	for _, seed := range genSeeds {
		g := &gen{r: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
		for i := range genPerSeed {
			c := g.file()
			c.name = fmt.Sprintf("g%d-%03d", seed, i)
			out = append(out, c)
		}
	}
	return out
}

// gen draws the parts of a file.
type gen struct {
	r *rand.Rand
	// paths are the attribute paths the file defines a value at, and lets
	// the names its top let binds.
	paths [][]string
	lets  []string
}

// pick is one of xs.
func pick[T any](g *gen, xs ...T) T { return xs[g.r.IntN(len(xs))] }

// chance reports true one time in n.
func (g *gen) chance(n int) bool { return g.r.IntN(n) == 0 }

// file is one case: a file, its spec, and for a let spec its q.nix.
func (g *gen) file() *oracleCase {
	g.paths, g.lets = nil, nil
	name := "default.nix"
	if g.chance(5) {
		name = "flake.nix"
	}
	var head strings.Builder
	if name != "flake.nix" && g.chance(2) {
		head.WriteString(pick(g, "{ lib, ... }:\n", "{ pkgs ? import <nixpkgs> { } }:\n", "args@{ a ? 1, b, ... }:\n", "x:\n", "{ }: ", "{ ... } @ args: "))
	}
	if g.chance(6) {
		head.WriteString(pick(g, "with { z = 1; };\n", "assert true;\n", "with builtins;\n"))
	}
	body := g.set(0, nil)
	if name == "flake.nix" && !g.chance(3) {
		body = g.flake()
	}
	text := head.String() + body + "\n"
	var lets string
	if g.chance(2) {
		lets = g.letBinds()
		text = head.String() + "let\n" + lets + "in\n" + body + "\n"
	}
	c := &oracleCase{file: name, src: text}
	if len(g.lets) > 0 && g.chance(3) {
		n := pick(g, g.lets...)
		c.spec = specJSON("let", []string{n}, -1)
		c.q = head.String() + "let\n" + lets + "in\n" + nixVar(n) + "\n"
		return c
	}
	c.spec = g.spec()
	return c
}

// flake is a flake's set: a description, inputs by url, by type or
// following another, now and then a chain of follows that may come back to
// where it started, outputs, and now and then nixConfig or an attribute a
// flake may not hold.
func (g *gen) flake() string {
	var b strings.Builder
	b.WriteString("{\n")
	if g.chance(2) {
		b.WriteString("  description = " + pick(g, `"a flake"`, "''\n    a flake\n  ''", `"a ${"b"}"`, "1") + ";\n")
		g.paths = append(g.paths, []string{"description"})
	}
	for _, in := range []string{"nixpkgs", "utils", "tool"}[:g.r.IntN(4)] {
		switch g.r.IntN(6) {
		case 0, 1:
			b.WriteString("  inputs." + in + ".url = " + pick(g, g.flakeURL(), g.flakeURL(), g.flakeURL(), g.str()) + ";\n")
			g.paths = append(g.paths, []string{"inputs", in, "url"})
		case 2:
			b.WriteString("  inputs." + in + " = { " + g.typedInput() + " };\n")
			g.paths = append(g.paths, []string{"inputs", in, "rev"}, []string{"inputs", in, "owner"})
		case 3:
			b.WriteString("  inputs." + in + ".inputs.nixpkgs.follows = " + pick(g, `"nixpkgs"`, `"nixpkgs"`, `"a b"`, `"utils/nixpkgs"`, `""`, `"a//b"`) + ";\n")
			g.paths = append(g.paths, []string{"inputs", in, "inputs", "nixpkgs", "follows"})
		case 4:
			b.WriteString("  inputs." + in + ".follows = " + pick(g, `"nixpkgs"`, `"1x"`, `"utils/nixpkgs"`, `"utils"`, `"tool"`, strconv.Quote(in)) + ";\n")
			g.paths = append(g.paths, []string{"inputs", in, "follows"})
		default:
			b.WriteString("  inputs." + in + " = { url = " + strconv.Quote(g.flakeURL()) + "; flake = " + pick(g, "false", "true", "null", `"no"`) + "; };\n")
			g.paths = append(g.paths, []string{"inputs", in, "flake"}, []string{"inputs", in, "url"})
		}
	}
	if g.chance(4) {
		b.WriteString("  inputs.c1.follows = " + pick(g, `"c2"`, `"c1"`, `"nixpkgs"`) + ";\n")
		b.WriteString("  inputs.c2.follows = " + pick(g, `"c1"`, `"nixpkgs"`, `"utils/nixpkgs"`, `"c2/x"`) + ";\n")
		g.paths = append(g.paths, []string{"inputs", "c1", "follows"}, []string{"inputs", "c2", "follows"})
	}
	if g.chance(4) {
		b.WriteString("  nixConfig.extra-substituters = [ \"https://cache.example.org\" ];\n") //nolint:misspell // Nix's setting is named so
		g.paths = append(g.paths, []string{"nixConfig", "extra-substituters"})                 //nolint:misspell // Nix's setting is named so
	}
	if g.chance(6) {
		b.WriteString("  version = \"1\";\n")
	}
	if !g.chance(8) {
		b.WriteString("  outputs = " + pick(g, "{ self, nixpkgs, ... }: { }", "_: { }", "inputs: { }", "{ self, x' }: { }", "import ./outputs.nix") + ";\n")
	}
	b.WriteString("}")
	return b.String()
}

// revs are commit hashes and near misses, and refs branch and tag names
// and near misses, which a flake reference names.
var (
	revs = []string{"0123456789abcdef0123456789abcdef01234567", "0123456789ABCDEF0123456789abcdef01234567", "abc",
		"0123456789abcdef0123456789abcdef0123456", "sha1-ASNFZ4mrze8BI0VniavN7wEjRWc="}
	refs = []string{"main", "nixos-24.05", "release/24.05", "a..b", "-x", "x.lock", "HEAD", "v1.0+x", "a@b", ".x", "x/", "_x"}
)

// flakeURL is a flake reference: a form Nix takes or a near miss of one.
func (g *gen) flakeURL() string {
	switch g.r.IntN(8) {
	case 0:
		return pick(g, "github:", "gitlab:", "sourcehut:") + pick(g, "o/r", "NixOS/nixpkgs", "o", "~o/r", "o/r/", "../r", "o.x/r_y")
	case 1:
		return "github:o/r/" + pick(g, append(refs, revs...)...)
	case 2:
		return "github:o/r?" + pick(g, "ref=", "rev=", "dir=", "host=", "foo=") + pick(g, append(refs, revs...)...)
	case 3:
		return pick(g, "nixpkgs", "flake:nixpkgs", "1x", "_x") + pick(g, "", "/"+pick(g, refs...), "/"+pick(g, revs...), "/main/"+pick(g, revs...))
	case 4:
		return pick(g, "git+https://example.org/x", "git+ssh://git@example.org/x.git", "git+file:///tmp/x") + pick(g, "", "?ref="+pick(g, refs...), "?rev="+pick(g, revs...), "?dir=sub")
	case 5:
		return pick(g, "https://example.org/x.tar.gz", "https://example.org/x", "tarball+https://example.org/x", "http://example.org:8080/x.zip",
			"https://example.org:65536/x.tar.gz", "git+https://example.org:99999/x", "git+https://example.org:65535/x")
	case 6:
		return pick(g, "path:./sub", "path:/abs", "./sub", "path:./sub?rev=x", "nosuch:x", "github:o/r#x", "github:o/r?ref=main&rev="+revs[0],
			"path:.", "path:..", "path:./.", "path:sub/..", "path:./sub/../..", "path:./flake.nix", "flake://nixpkgs", "flake://nixpkgs/x")
	}
	return "github:NixOS/nixpkgs/nixos-24.05"
}

// typedInput is the attributes of an input with a type: the attributes a
// type takes, and now and then one it does not, a value of the wrong kind
// or a required one left out.
func (g *gen) typedInput() string {
	switch g.r.IntN(4) {
	case 0:
		return `type = "git"; url = ` + pick(g, `"https://example.org/x"`, `"git@example.org:x"`, `"ssh://example.org/x"`) +
			pick(g, "", "; ref = "+strconv.Quote(pick(g, refs...)), "; rev = "+strconv.Quote(pick(g, revs...)), "; shallow = true", `; shallow = "1"`) + ";"
	case 1:
		return pick(g, `type = "tarball"; url = "https://example.org/x.tar.gz";`, `type = "path"; path = "./sub";`,
			`type = "indirect"; id = "nixpkgs";`, `type = "indirect"; id = "1x";`, `type = "nosuch";`, `type = "file";`,
			`type = "path"; path = ".";`, `type = "path"; path = "..";`, `type = "path"; path = "./a/..";`, `type = "git"; url = "https://example.org:70000/x";`)
	}
	rev := pick(g, `"`+revs[0]+`"`, strconv.Quote(pick(g, revs...)), "-1", "7", "true")
	return `type = "github"; owner = ` + pick(g, `"o"`, `"o"`, "1", `""`) + "; repo = \"r\"; rev = " + rev +
		pick(g, "", "", `; ref = "main"`, `; bogus = "x"`, `; lastModified = 5`, `; narHash = "x"`, `; host = "a_b"`, `; dir = "sub"`) + ";"
}

// nixVar is name as a variable, which only an identifier can name.
func nixVar(name string) string { return name }

// spec is a path spec of one of the file's paths, sometimes with a * in
// place of one name, or a path the file does not define.
func (g *gen) spec() string {
	if len(g.paths) == 0 || g.chance(12) {
		return specJSON("path", []string{pick(g, "a", "zz", "inputs")}, -1)
	}
	p := pick(g, g.paths...)
	star := -1
	if g.chance(6) {
		star = g.r.IntN(len(p))
	}
	if g.chance(10) && len(p) > 1 {
		p = p[:len(p)-1]
	}
	return specJSON("path", p, star)
}

// specJSON is the spec of key holding the path names, with * at star.
func specJSON(key string, names []string, star int) string {
	steps := make([]step, len(names))
	for i, n := range names {
		steps[i] = step{name: n, all: i == star}
	}
	out, _ := json.Marshal(map[string]string{key: showSteps(steps)})
	return string(out)
}

// letBinds are the bindings of a let at the file's top, each line one.
func (g *gen) letBinds() string {
	var b strings.Builder
	for range 1 + g.r.IntN(3) {
		n := pick(g, "version", "v", "rev", "true", "null", "__sub", "src", "x")
		if strings.Contains(b.String(), "  "+n+" ") {
			continue
		}
		g.lets = append(g.lets, n)
		b.WriteString("  " + n + " = " + g.value(1, nil) + ";\n")
	}
	if g.chance(5) {
		b.WriteString("  inherit (builtins) toString;\n")
	}
	return b.String()
}

// name is an attribute name as a path writes it.
func (g *gen) name() string {
	if g.chance(12) {
		return pick(g, "d e", "or", "x-y", "_z", "a'", "", "$x", "if", "inputs", "url")
	}
	return pick(g, "a", "b", "c", "x", "y", "url", "rev")
}

// attrSource is name as a binding writes it: bare when Nix's grammar takes
// it so, quoted otherwise, and now and then quoted or ${} anyway.
func (g *gen) attrSource(name string) string {
	bare := name != "" && matchID([]byte(name), 0) == len(name) && (keywords[name] == 0 || name == "or")
	switch {
	case g.chance(15):
		return "${" + nixName(name) + "}"
	case bare && !g.chance(10):
		return name
	}
	return nixName(name)
}

// set is a set of bindings, rec now and then, at nesting depth, whose
// attributes stand at prefix.
func (g *gen) set(depth int, prefix []string) string {
	var b strings.Builder
	if g.chance(5) {
		b.WriteString("rec ")
	}
	b.WriteString("{\n")
	ind := strings.Repeat("  ", depth+1)
	for range 1 + g.r.IntN(4) {
		b.WriteString(ind + g.bind(depth, prefix) + "\n")
	}
	if g.chance(8) {
		b.WriteString(ind + pick(g, "inherit (builtins) currentSystem;", "inherit x;", `inherit "a";`, "${\"a\"} = 1;", `"${toString 1}" = 2;`) + "\n")
	}
	b.WriteString(strings.Repeat("  ", depth) + "}")
	return b.String()
}

// bind is one binding of a set at depth: a path of one to three names,
// which may merge with or clash with another, and its value.
func (g *gen) bind(depth int, prefix []string) string {
	var path []string
	for range 1 + g.r.IntN(3) {
		path = append(path, g.name())
	}
	src := make([]string, len(path))
	for i, n := range path {
		src[i] = g.attrSource(n)
	}
	full := append(append([]string{}, prefix...), path...)
	return strings.Join(src, ".") + " = " + g.value(depth+1, full) + ";"
}

// value is a value at depth, recorded under path when the generator may
// read it there, nil for none.
func (g *gen) value(depth int, path []string) string {
	if depth < 3 && g.chance(4) {
		return g.set(depth, path)
	}
	if path != nil {
		g.paths = append(g.paths, path)
	}
	switch g.r.IntN(9) {
	case 0, 1:
		return g.str()
	case 2:
		return g.indStr()
	case 3:
		return g.number()
	case 4:
		return pick(g, "true", "false", "null", "true", "null")
	case 5:
		return g.list()
	case 6:
		return pick(g, "https://example.org/a?b=1", "./a/b", "/abs/x", "<nixpkgs>", "~/x", "./a/", "1.5", ".5", "2.0e3", "a/b")
	case 7:
		return g.computed()
	}
	return g.str()
}

// number is an integer as a file writes one, now and then negative, with
// leading zeros, or past 64 bits.
func (g *gen) number() string {
	switch g.r.IntN(7) {
	case 0:
		return "-" + strconv.Itoa(g.r.IntN(1000))
	case 1:
		return pick(g, "- 5", "-0", "(-7)", "007", "00", "9223372036854775807", "9223372036854775808", "-9223372036854775807")
	}
	return strconv.Itoa(g.r.IntN(100000))
}

// computed is an expression Nix computes, or one its parser refuses.
func (g *gen) computed() string {
	return pick(g, `1 + 2`, `"a" + "b"`, `x`, `zz`, `builtins.toString 1`, `if true then 1 else 2`,
		`(y: y) 1`, `let z = 1; in z`, `with { q = 1; }; q`, `{ a = 1; }.a`, `{ a = 1; }.b or 3`,
		`1 == 2 == 3`, `1 < 2 < 3`, `a ? b ? c`, `!true`, `- -1`, `[ -1 ]`, `__curPos`, `toString or`,
		`1 |> toString`, `"a" "b"`, `{ a, b }: a`, `a@{ a }: a`, `{ a, a }: a`, `let in 1`,
		`let { body = 1; }`, `rec { a = 1; b = a; }.b`, `{ inherit; }`, `"${"a"}"`, `''${"a"}''`)
}

// list is a list of one to four elements, each one a list takes as
// written.
func (g *gen) list() string {
	var parts []string
	for range g.r.IntN(5) {
		parts = append(parts, pick(g, g.str(), g.number(), "true", "null", "(-1)", "[ 1 ]", "{ a = 1; }", "x", "./p"))
	}
	sep := pick(g, " ", "\n  ")
	return "[" + sep + strings.Join(parts, sep) + sep + "]"
}

// strPieces are the pieces a "string" is drawn from.
var strPieces = []string{"a", "b c", "1.2.3", `\n`, `\t`, `\r`, `\\`, `\"`, `\$`, "$", "$$", `\${`, "$${x}", "é", "\n", "\r\n",
	"\r", `${"x"}`, `${toString 1}`, "'", "''", `\x`, "\t", "#", "/*"}

// str is a "string" of zero to five pieces.
func (g *gen) str() string {
	var b strings.Builder
	b.WriteString(`"`)
	for range g.r.IntN(6) {
		b.WriteString(pick(g, strPieces...))
	}
	if g.chance(10) {
		b.WriteString("$")
	}
	b.WriteString(`"`)
	return b.String()
}

// indPieces are the pieces a line of an indented string is drawn from.
var indPieces = []string{"a", "b c", "''$", "'''", `''\n`, `''\t`, "''${x}", "$${x}", "$", "'", `${"x"}`, `''\ `, "\t", "  ", "é", `"q"`, "\r"}

// indStr is an indented string of zero to four lines, each indented
// by its own count of spaces.
func (g *gen) indStr() string {
	var b strings.Builder
	b.WriteString(pick(g, "''\n", "''  \n", "''", "'' x\n"))
	for range g.r.IntN(5) {
		b.WriteString(strings.Repeat(" ", g.r.IntN(7)))
		for range g.r.IntN(4) {
			b.WriteString(pick(g, indPieces...))
		}
		b.WriteString(pick(g, "\n", "\n", "\n\n", "  \n"))
	}
	b.WriteString(strings.Repeat(" ", g.r.IntN(5)) + "''")
	return b.String()
}
