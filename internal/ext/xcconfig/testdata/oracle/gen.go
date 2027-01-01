//go:build ignore

// Writes generated.txtar: seeded xcconfig trees for the oracle, in the
// format of cases.txtar. From internal/ext/xcconfig/testdata/oracle:
//
//	go run gen.go >generated.txtar
//
// oracle.sh then asks Swift Build about them with the hand written cases,
// and TestOracle holds the kind to every answer. The cases are seeded, so a
// run writes the same file. A case is a root file, at the top or in App/,
// and some of the files it may include: Mid.xcconfig, Shared/Common.xcconfig,
// Shared.xcconfig, Base.xcconfig and an extensionless Local, and always
// Shared/Other.xcconfig, so the name Shared is a directory. Some cases also
// hold a decoy of a pool file's name in Shared/ or App/, which an include
// in Shared/Common.xcconfig, or in a top file under a root in App/, finds
// or passes over by Xcode's order: the includer's own directory first,
// then the directories of the files that include it, nearest first. Each file holds
// assignments of A, B, C and value, with sdk, config and arch conditions,
// $(inherited), references, quotes and escapes in their values, and
// includes: of a file by its own name, of a name Xcode adds .xcconfig to,
// of the directory Shared, and of a file that is not there, with #include
// and #include?. A file includes only files after it in that order, so no
// case holds a cycle, which the kind refuses on purpose.
package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
)

// cases is how many trees the corpus holds.
const cases = 400

// pool are the files a case may include, each with the names an include
// may write for it, from the top of the repository. A file includes only
// files after it.
var pool = []struct {
	path  string
	names []string
}{
	{"Mid.xcconfig", []string{"Mid.xcconfig", "Mid"}},
	{"Shared/Common.xcconfig", []string{"Shared/Common.xcconfig", "Shared/Common"}},
	{"Shared.xcconfig", []string{"Shared.xcconfig"}},
	{"Base.xcconfig", []string{"Base.xcconfig", "Base"}},
	{"Local", []string{"Local"}},
}

// missing are includes of names no case holds a file of. Missing.d has an
// extension, so Xcode adds nothing to it.
var missing = []string{"Missing.xcconfig", "Missing", "Missing.d", "Shared/Missing.xcconfig", "Shared/Missing"}

var settings = []string{"A", "A", "A", "A", "B", "B", "C", "value"}

var atoms = []string{
	"1", "2.0", "x y", "-DX=1", `"a b"`, "'q r'", `a\ b`, `\"z\"`, "a;b", "  ", "v1.2", "-f", "on", "$(B)",
	"-O2 -g", "\"$(A)\"", "'$(B)'", "a//b",
	"$(inherited)", "$(inherited)", "$(inherited)", "${inherited}", "$(B)", "$(B)", "${C}", "$(A)",
	"$(value)", "$(UNSET)", "$(B)$(C)", "\"$(B)\"",
}

var conditions = []string{
	"[sdk=iphoneos*]", "[sdk=macosx*]", "[sdk=*]", "[sdk=iphoneos18.2]", "[config=Debug]",
	"[config=Rel*]", "[config=*]", "[arch=arm64]", "[arch=x86_64]", "[arch=*]",
}

var tails = []string{"", "", "", ";", " ;", " // c"}

var params = []struct {
	name   string
	values []string
}{
	{"sdk", []string{"iphoneos18.2", "macosx15.2", "iphonesimulator18.2"}},
	{"config", []string{"Debug", "Release"}},
	{"arch", []string{"arm64", "x86_64"}},
}

// decoys are the names a case may hold a second file of, in Shared/ or,
// under a root in App/, in App/ too: names an include may write for a
// pool file, so Xcode's search finds one before the other.
var decoys = []string{"Mid.xcconfig", "Shared.xcconfig", "Base.xcconfig", "Local"}

// gen writes one case's files from r, and its decoys from d, a source of
// their own, so the decoys leave the rest of each case as it was.
type gen struct {
	r, d *rand.Rand
	out  *strings.Builder
}

func (g *gen) pick(list []string) string { return list[g.r.IntN(len(list))] }

// value is the right side of an assignment: one to three atoms.
func (g *gen) value() string {
	parts := make([]string, 1+g.r.IntN(3))
	for i := range parts {
		parts[i] = g.pick(atoms)
	}
	return strings.Join(parts, " ")
}

// assignment is one assignment line, with up to two conditions.
func (g *gen) assignment() string {
	conds := ""
	for range max(0, g.r.IntN(5)-2) {
		conds += g.pick(conditions)
	}
	return g.pick(settings) + conds + " = " + g.value() + g.pick(tails)
}

// include is an include line in a file whose index in pool is from, up
// to the top for -1; rel leads from its directory to the top, ../ for
// a root in App/. A file of pool writes names from the top, which Xcode
// finds through the directories of the files that include it.
func (g *gen) include(from int, rel string) string {
	directive := g.pick([]string{"#include", "#include?", "#include?"})
	switch n := g.r.IntN(20); {
	case n == 0:
		return "#include? \"" + rel + g.pick(missing) + `"`
	case n == 1:
		return directive + ` "` + rel + g.pick(missing) + `"`
	case n == 2:
		return directive + ` "` + rel + `Shared"`
	case from+1 < len(pool):
		f := pool[from+1+g.r.IntN(len(pool)-from-1)]
		return directive + ` "` + rel + g.pick(f.names) + `"`
	}
	return g.assignment()
}

// file is the text of a file whose index in pool is from, -1 for the root.
func (g *gen) file(from int, rel string) string {
	var b strings.Builder
	odds := 4
	if from < 0 {
		odds = 2
	}
	for range 1 + g.r.IntN(5) {
		if g.r.IntN(odds) == 0 {
			b.WriteString(g.include(from, rel))
		} else {
			b.WriteString(g.assignment())
		}
		b.WriteString("\n")
	}
	return b.String()
}

// tree writes case n: its query, its root and the pool files it holds.
func (g *gen) tree(n int) {
	name := fmt.Sprintf("gen-%03d", n)
	root, rel := "Root.xcconfig", ""
	if g.r.IntN(4) == 0 {
		root, rel = "App/Root.xcconfig", "../"
	}
	fmt.Fprintf(g.out, "-- %s/@query --\nroot %s\nsetting %s\n", name, root, g.pick([]string{"A", "A", "A", "B"}))
	for _, p := range params {
		if g.r.IntN(10) > 0 {
			fmt.Fprintf(g.out, "%s %s\n", p.name, g.pick(p.values))
		}
	}
	// Most roots set B and C first, and half set A, so the references
	// to them resolve and more values are literal.
	base := ""
	if g.r.IntN(4) > 0 {
		base = "B = " + g.pick(atoms[:12]) + "\nC = " + g.pick(atoms[:12]) + "\n"
	}
	if g.r.IntN(2) > 0 {
		base = "A = " + g.pick(atoms[:12]) + "\n" + base
	}
	fmt.Fprintf(g.out, "-- %s/%s --\n%s%s", name, root, base, g.file(-1, rel))
	// Shared is a directory in every case, and the top holds a file when
	// the root is in App/, so each include a case writes lands in a
	// directory that holds a file, whose pattern TestOracle's spec lists.
	fmt.Fprintf(g.out, "-- %s/Shared/Other.xcconfig --\nZ = other\n", name)
	if rel != "" {
		fmt.Fprintf(g.out, "-- %s/Other.xcconfig --\nZ = top\n", name)
	}
	for i, f := range pool {
		if g.r.IntN(5) > 0 {
			fmt.Fprintf(g.out, "-- %s/%s --\n%s", name, f.path, g.file(i, ""))
		}
	}
	g.decoys(name, rel != "")
}

// decoys writes the decoys of case name, each in Shared/ with a third's
// odds or, when the root is in App/, in App/ too with a half's. A decoy holds
// assignments alone, so no include of one can form a cycle; its first
// names the file, so a value read from the wrong one shows.
func (g *gen) decoys(name string, app bool) {
	odds := map[string]int{"Shared": 3, "App": 2}
	dirs := []string{"Shared"}
	if app {
		dirs = append(dirs, "App")
	}
	for _, d := range dirs {
		for _, n := range decoys {
			if g.d.IntN(odds[d]) > 0 {
				continue
			}
			fmt.Fprintf(g.out, "-- %s/%s/%s --\nA = $(inherited) %s/%s\n", name, d, n, d, n)
			if g.d.IntN(2) == 0 {
				fmt.Fprintf(g.out, "B = %s\n", strings.ToLower(d))
			}
		}
	}
}

func main() {
	var out strings.Builder
	out.WriteString("Written by gen.go; do not edit. The xcconfig kind's generated oracle corpus, in the\nformat of cases.txtar.\n")
	g := &gen{r: rand.New(rand.NewPCG(460, 2026)), d: rand.New(rand.NewPCG(460, 2027)), out: &out}
	for n := range cases {
		g.tree(n)
	}
	os.Stdout.WriteString(out.String())
}
