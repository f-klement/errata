//go:build ignore

// Writes a bmake corpus (testdata/bmake.json for Debian 13's bmake
// 20200710, bmake-20260704.json and bmake-20261212.json for those
// releases, with BMAKE_VERSION set to name it): generated BSD Makefiles, each with what bmake
// holds as its graph dump after the make pass (-dg2) prints it: what
// it read, with the sources and commands its suffix rules and .USE add as
// it prepares the graph to build. It runs
// the bmake named by its argument plainly, without -r, so it reads sys.mk
// before the Makefile and the depend file after it, as a build does; in a
// directory of its own for each case, twice: with an empty environment but
// PATH, and with env besides. Half the cases have a .depend, and some name
// another depend file in .MAKE.DEPENDFILE, a path, an empty name or two,
// or have an obj directory with a depend file of its own (after the #59
// verify-2 review's generator):
//
//	go run bmake.go BMAKE [SEED [CASES [wide]]] >../bmake.json
//
// SEED is 59 and CASES 1000 unless given. wide adds, in a fourth of the
// pieces, the shapes of the #59 verify-3 and fix-4 rounds (widePiece),
// and leaves the corpus of a seed without it as it was. It reads the graph dump of bmake
// 20200710 and of the releases since, which print a node's head and an
// empty value otherwise.
//
// bmake reads q.mk after the Makefile (-f), and the depend file after
// both: q.mk gives every target with no rule an empty recipe, so making t1
// to t4 with -n stops on no missing source, and the dump shows each one's
// sources. The cases are seeded, so a run with the same bmake writes the
// same file.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// cases is how many files the corpus generates; wide whether it adds the
// shapes of widePiece.
var (
	cases = 1000
	wide  bool
)

// wideAtoms are the atoms wide adds to a value.
var wideAtoms = []string{"${V1:tl}", "${V2:S;a;b;}", "${V3:M*}", "${V1:Dd}", "${V4:Uu}${V4}", "${V2:Z}", "${V1:M[[}",
	"lib(a.o)", "${V3:H}", "${VX:S/x/y/g}", "a[#b", "${V2:M${V1}}", "${V3:U${V2:Q}}", "${V1:Z${V2}}", "${V4"}

// names are the variables a case sets; bsdNames those bmake sets itself or
// takes from its system files, which a case assigns now and then.
var (
	names    = []string{"V1", "V2", "V3", "V4", "VX"}
	bsdNames = []string{".OBJDIR", ".PARSEFILE", ".PARSEDIR", ".INCLUDEDFROMFILE", ".MAKE.MAKEFILES", ".ALLTARGETS", ".TARGETS", ".PATH", ".MAKE.DEPENDFILE", ".INCLUDES", ".MAKE.EXPORTED", "CC", ".CURDIR", "MACHINE", ".MAKE.OS", ".MAKE.VERSION", ".newline", ".SHELL", ".SUFFIXES", ".MAKE.LEVEL.ENV"}
	targets  = []string{"t1", "t2", "t3", "t4"}
)

var atoms = []string{
	"a", "1.2.3", "x y", "${V1}", "$(V2)", "$$z", "${V3:S/a/b/}", "${V4:M*.c}", " # c", "\\#h", "a \\\n  b", "f.c g.c",
	"${VX}", "${VY}", "${.PARSEFILE}", "${.ALLTARGETS}", "${CC}", "${.CURDIR}", "${V1:U}", "x  ", "${V1}${V2}", "-O2 -Wall",
	"$${V1}", "${.MAKE.DEPENDFILE}", "${MACHINE}", "${V2:Ux}", "${V3:Q}", "${.SHELL}", "${.SUFFIXES}",
}

// env is the environment of the second run.
var env = []string{"V1=a", "V2=e2", "V3=e3", "V4=e4", "VX=ex", "VY=ey", "CC=ecc", "MACHINE=m68k", "V5=e5"}

var ops = []string{"=", ":=", "?=", "+=", "=", "="}

func pick(r *rand.Rand, s []string) string { return s[r.IntN(len(s))] }

// value is one to three atoms.
func value(r *rand.Rand) string {
	var b strings.Builder
	for range 1 + r.IntN(3) {
		b.WriteString(pick(r, atoms))
	}
	return b.String()
}

// inInc is whether the piece is inc.mk's, which includes no file.
var inInc bool

// piece is one construct of a BSD Makefile, its lines ending in a newline.
func piece(r *rand.Rand, depth int) string {
	if wide && r.IntN(4) == 0 {
		return widePiece(r, depth)
	}
	switch k := r.IntN(20); {
	case k < 7:
		return pick(r, names) + " " + pick(r, ops) + " " + value(r) + "\n"
	case k == 7:
		return pick(r, names) + " != echo sh\n"
	case k == 8 && depth < 2:
		return conditional(r, depth)
	case k == 9 && depth < 2:
		return ".for x in a b\n" + pick(r, names) + " += ${x}\n.endfor\n"
	case k == 10 && !inInc:
		return pick(r, []string{".include \"inc.mk\"\n", ".-include \"missing.mk\"\n", ".sinclude \"inc.mk\"\n", "include inc.mk\n", ".include \"inc.mk\"\n"})
	case k == 11:
		return pick(r, []string{".undef ", ".export ", ".unexport "}) + pick(r, names) + "\n"
	case k == 12:
		return pick(r, bsdNames) + " " + pick(r, []string{"=", "+=", "?=", ":="}) + pick(r, []string{" x", " deps.mk", " .depend", " ${V1}", "", " sub/deps.mk"}) + "\n"
	case k == 13 && r.IntN(2) == 0:
		return dependName(r)
	case k == 13:
		return pick(r, []string{".MAKE.DEPENDFILE = deps.mk\n", ".MAKEFLAGS: -k\n", ".SUFFIXES: .c .o\n", ".MAIN: t2\n", "# V1 = c\n", "\n", ".PHONY: t1\n", ".READONLY: V1\n", ".NOREADONLY: V2\n", ".undef .MAKE.OS\n"})
	}
	return ruleBlock(r)
}

func conditional(r *rand.Rand, depth int) string {
	head := pick(r, []string{".if ${V1} == a\n", ".ifdef V2\n", ".ifndef V3\n", ".if !empty(V4)\n", ".if defined(VX)\n", ".if ${CC} == cc\n"})
	out := head + piece(r, depth+1)
	if r.IntN(2) == 0 {
		out += pick(r, []string{".else\n", ".elif defined(V1)\n"}) + piece(r, depth+1)
	}
	return out + ".endif\n"
}

func ruleBlock(r *rand.Rand) string {
	heads := []string{"t1: p1 p2", "t1: ${V1}", "t2:: p4", "t3! p5", "t1 t4: p6", "t4: .PHONY", "t2: p3", "t3: ${V2} p7", "t1:p0", "t2:: p8"}
	out := pick(r, heads) + "\n"
	for range r.IntN(3) {
		out += pick(r, []string{"\techo ${V1}\n", "\t@echo $$HOME\n", "\techo hi\n", "\techo a \\\n\tb\n"})
	}
	return out
}

// widePiece is one of the shapes of the #59 verify-3 and fix-4 rounds: a
// rule whose script runs on past a directive, a conditional, an include
// or a comment line; a tab line with no rule open; a directive or include
// after blanks; a variable that refers to itself, expanded where bmake
// expands as it reads; modifiers, and references in them, in the
// arguments of directives and condition functions; conditions of the
// forms releases stop on; .for heads; exports and the shells that read
// them; an expression never closed; a recipe line indented with blanks.
func widePiece(r *rand.Rand, depth int) string {
	n := pick(r, names)
	switch k := r.IntN(22); {
	case k == 0:
		return ruleBlock(r) + pick(r, []string{".export V1\n", ".undef V2\n", ".info i\n", "# c\n", "\n", ".if 1\n.endif\n", ".unexport V3\n", "\t# tc\n", "export V4=g\n"}) + pick(r, []string{"\techo late\n", ""})
	case k == 1 && !inInc:
		return ruleBlock(r) + pick(r, []string{".include \"inc.mk\"\n", ".-include \"inc.mk\"\n", "include inc.mk\n"}) + pick(r, []string{"\techo after\n", ""})
	case k == 2:
		return pick(r, []string{"\t" + n + " = tab\n", "\t# tc\n", "\techo top\n"})
	case k == 3:
		return pick(r, []string{" ", "  ", "\t"}) + pick(r, []string{".include \"inc.mk\"\n", ".undef V1\n", ".export V2\n", ".if 1\n", ".endif\n", ".info x\n", n + " = sp\n", "include inc.mk\n"})
	case k == 4:
		return n + " = ${" + n + pick(r, []string{"", ":U", ":Q", ":Mx", ":tl", ":Dy", ":S/a/b/"}) + "}s\n"
	case k == 5:
		return pick(r, []string{".for x in ${V1}\n" + n + " += ${x}\n.endfor\n", ".export ${V2}\n", ".info ${V3}\n", ".warning ${V1}\n", ".unexport ${V4}\n", n + " != echo ${V1}\n", ".export-env V1\n", ".export-all\n", ".export-all ${V2}\n", ".MAKE.EXPORTED = V3\n"})
	case k == 6 && depth < 2:
		return pick(r, []string{".if empty(V1)\n", ".if exists(${V2})\n", ".if make(${V3})\n", ".if target(${V1})\n", ".ifdef ${V2}\n", ".if defined(V3)\n", ".if empty(V4:Mz)\n",
			".ifdef V1 && !V2\n", ".ifdef V1 V2\n", ".if ${V1:U1} < 2\n", ".if ${V2:Ua} < b\n", ".if a == ${V3:Ua}\n", ".if V4\n", ".if ${V1:Ua} == a b\n", ".if (defined(V2) || !empty(V3:U)) && ${VX:Ux} != \"y\"\n", ".ifmake t1\n"}) + piece(r, depth+1) + ".endif\n"
	case k == 7:
		return pick(r, []string{".info ${V1:Z}\n", ".export ${V2:Z}\n", ".for x in ${V3:Z}\n.endfor\n", ".info ${V1:M[[}\n", n + " != echo ${V2:Z}\n", ".undef ${V1:Z}\n", n + " := ${V2:M${V3}}\n", n + " := ${V1:Z${V2}}\n"})
	case k == 8:
		return pick(r, []string{"t1: ${V1\n", n + " := ${V2\n", n + " = ${V3\n", ".info ${V1\n", ".for x in ${V2\n.endfor\n"})
	case k == 9:
		return pick(r, []string{"t1:\n  echo sp\n", "t2:\n    echo sp \n", "t3::\n \techo st\n"})
	case k == 10:
		return pick(r, []string{"t1: lib(a.o b.o)\n", "t2: ${V1:S;a;b;}\n", "t3: x(y)\n", "t4: ${V2:S;x;y;} ; echo s\n", ".SYSPATH: /nonexistent\n", "t1: .NOMETA p9\n", "t2: .USEBEFORE p9\n"})
	case k == 11:
		return n + " = a\n" + n + " += ${" + n + "}\n"
	case k == 12:
		return pick(r, []string{".export\n", ".undef\n", ".export-env\n", ".unexport\n", ".elsif\n", ".info\t\n", ".export-literal V1\n", ".unexport-env x\n", ".unexport-env\n"})
	case k == 13:
		return pick(r, []string{".for a b in 1 2 3\n.endfor\n", ".for a b in 1 2 3 4\n" + n + " += ${a}\n.endfor\n", ".for in a\n.endfor\n", ".for a b in \"1 2\" 3\n.endfor\n", ".for x\tin a b\n" + n + " += ${x}\n.endfor\n"})
	case k == 14:
		return pick(r, []string{n + " = a[#b\n", n + " = a\\\\#b\n", n + " = a\\\\\\#b\n", n + " = ${V1:S/x#/y/}\n", "export " + n + " = gx\n", "export " + n + "\n"})
	}
	return piece(r, depth)
}

// dependName is a line that names the depend file.
func dependName(r *rand.Rand) string {
	op := pick(r, []string{"=", "=", "?=", "+=", ":="})
	val := pick(r, []string{"deps.mk", "sub/deps.mk", "/elsewhere/deps.mk", "${V1}.mk", "", ".depend", "/dev/null", ".depend deps.mk", "nodeps.mk", "d2.mk", "${V5:Udeps.mk}", "$${x}"})
	if r.IntN(8) == 0 {
		return ".MAKE.DEPENDFILE != echo " + pick(r, []string{"deps.mk", "d2.mk", ""}) + "\n"
	}
	return ".MAKE.DEPENDFILE " + op + " " + val + "\n"
}

// depend is a depend file as make depend writes it, and now and then more.
func depend(r *rand.Rand) string {
	var b strings.Builder
	if r.IntN(12) == 0 {
		b.WriteString("\techo top\n")
	}
	if wide && r.IntN(4) == 0 {
		b.WriteString(pick(r, []string{"t2:\n\techo dep2\n", "t3:\n\techo dep3\n.export V1\n\techo dep3b\n", "t4:\n\techo dep4\n", "\tV3 = deptab\n", "V2 = ${V2:U}d\nt4: ${V2}\n", "\t# dc\n", ".include \"inc.mk\"\n\techo dinc\n"}))
	}
	more := []string{"V3 := ${V1}d\n", "V4 ?= dq\n", "VX != echo dx\n", ".include \"inc.mk\"\n", ".-include \"d2.mk\"\n",
		".if defined(V1)\nV2 = dc\n.endif\n", ".undef V1\n", "t3! d.h\n", "t2:: d9\n", "t1: p9\n\techo from-depend\n",
		".MAKE.DEPENDFILE = d2.mk\n", ".PHONY: t4\n", ".export V1\n", "t4: $${V2}\n", "V1 += ${V1}\n"}
	for range 1 + r.IntN(4) {
		if r.IntN(2) == 0 {
			b.WriteString(pick(r, more))
			continue
		}
		b.WriteString(pick(r, []string{"t1: p9\n", "t2: p8 p7\n", "t3: d.h\n", "V1 = dep\n", "V2 += dep\n", "t4: ${V1}\n", "# generated\n", "t1 t3: x.h \\\n  y.h\n"}))
	}
	return b.String()
}

// makefile is one case's files: its Makefile, half the time an inc.mk,
// half the time a .depend, and a deps.mk when the files name it.
func makefile(r *rand.Rand) map[string]string {
	files := map[string]string{}
	var b strings.Builder
	for range 1 + r.IntN(7) {
		b.WriteString(piece(r, 0))
	}
	files["Makefile"] = b.String()
	if wide && r.IntN(10) == 0 {
		files["Makefile"] = strings.TrimSuffix(files["Makefile"], "\n")
	}
	if r.IntN(2) == 0 {
		var inc strings.Builder
		inInc = true
		for range 1 + r.IntN(3) {
			inc.WriteString(piece(r, 1))
		}
		inInc = false
		files["inc.mk"] = inc.String()
		if wide && r.IntN(6) == 0 {
			files["inc.mk"] = strings.TrimSuffix(files["inc.mk"], "\n")
		}
	}
	if r.IntN(2) == 0 {
		files[".depend"] = depend(r)
	}
	if strings.Contains(files["Makefile"]+files["inc.mk"], "deps.mk") && r.IntN(3) > 0 {
		files["deps.mk"] = depend(r)
	}
	if strings.Contains(files["Makefile"]+files["inc.mk"]+files[".depend"]+files["deps.mk"], "d2.mk") && r.IntN(2) == 0 {
		files["d2.mk"] = depend(r)
	}
	if r.IntN(6) == 0 {
		files["obj/.depend"] = depend(r)
	}
	if r.IntN(10) == 0 {
		files["sub/deps.mk"] = depend(r)
	}
	return files
}

// answer is what bmake holds once it has read a case: the vars carry
// file and the value as bmake keeps it, or undefined, as gen.go's do.
type answer struct {
	Exit    int                  `json:"exit"`
	Read    bool                 `json:"read"`
	Errors  []string             `json:"errors"`
	Vars    map[string][3]string `json:"vars"`
	Targets map[string][]entry   `json:"targets"`
}

type entry struct {
	Deps   string   `json:"deps"`
	Recipe []string `json:"recipe"`
}

var (
	varLine  = regexp.MustCompile(`^(\S+)\s* = (.*)$`)
	nodeHead = regexp.MustCompile(`^# (t[1-4])(#[0-9]+)?, (flags|made|unmade|deferred|requested|being made|up-to-date|error|aborted|unknown)`)
	depsLine = regexp.MustCompile(`^(t[1-4])\s+(::|:|!)\s?(.*)$`)
)

func run(mk string, files map[string]string, extra []string) (answer, error) {
	dir, err := os.MkdirTemp("", "bmake-")
	if err != nil {
		return answer{}, err
	}
	defer os.RemoveAll(dir)
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			return answer{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return answer{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "q.mk"), []byte(".DEFAULT:\n\t@:\n"), 0o644); err != nil {
		return answer{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mk, append([]string{"-n", "-dg2", "-f", "Makefile", "-f", "q.mk"}, targets...)...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, extra...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	a := answer{Vars: map[string][3]string{}, Targets: map[string][]entry{}}
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			return a, err
		}
		a.Exit = ee.ExitCode()
	}
	text := out.String()
	head, globals, dumped := strings.Cut(text, "#*** Global Variables:\n")
	a.Read = dumped && !strings.Contains(text, "Fatal errors encountered")
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, "bmake: ") {
			a.Errors = append(a.Errors, l)
		}
	}
	globals, _, _ = strings.Cut(globals, "#*** Command-line Variables:")
	for _, n := range append(append([]string{}, names...), bsdNames...) {
		a.Vars[n] = [3]string{"undefined", "", ""}
	}
	for _, l := range strings.Split(globals, "\n") {
		if m := varLine.FindStringSubmatch(l); m != nil {
			if _, ok := a.Vars[m[1]]; ok {
				// Releases since 20200710 print an empty value so.
				a.Vars[m[1]] = [3]string{"file", "recursive", strings.TrimSuffix(m[2], "# (empty)")}
			}
		}
	}
	parseGraph(head, &a)
	return a, nil
}

// parseGraph reads the nodes of the graph dump for t1 to t4, each cohort
// of a :: target once, in the order of their numbers.
func parseGraph(head string, a *answer) {
	seen := map[string]bool{}
	type node struct {
		name, key string
		e         entry
		found     bool
	}
	var nodes []*node
	var cur *node
	found := false
	for _, l := range strings.Split(head, "\n") {
		if m := nodeHead.FindStringSubmatch(l); m != nil {
			cur, found = nil, false
			if !seen[m[1]+m[2]] {
				seen[m[1]+m[2]] = true
				cur = &node{name: m[1], key: m[2]}
				nodes = append(nodes, cur)
			}
			continue
		}
		if cur == nil {
			continue
		}
		switch d := depsLine.FindStringSubmatch(l); {
		case d != nil && d[1] == cur.name && !found:
			var deps []string
			for _, w := range strings.Fields(d[3]) {
				if !strings.HasPrefix(w, ".") {
					deps = append(deps, w)
				}
			}
			cur.e.Deps, cur.found, found = strings.Join(deps, " "), true, true
		case found && strings.HasPrefix(l, "\t"):
			if n := len(cur.e.Recipe); n > 0 && strings.HasSuffix(cur.e.Recipe[n-1], "\\") {
				cur.e.Recipe[n-1] += "\n" + l[1:]
			} else {
				cur.e.Recipe = append(cur.e.Recipe, l[1:])
			}
		case found && l == "":
			cur = nil
		}
	}
	for _, t := range targets {
		var mine []*node
		for _, n := range nodes {
			if n.name == t && n.found {
				mine = append(mine, n)
			}
		}
		for i := 0; i < len(mine); i++ {
			for j := i + 1; j < len(mine); j++ {
				if cohort(mine[j].key) < cohort(mine[i].key) {
					mine[i], mine[j] = mine[j], mine[i]
				}
			}
		}
		for _, n := range mine {
			a.Targets[t] = append(a.Targets[t], n.e)
		}
	}
}

func cohort(key string) int {
	n := 0
	if key != "" {
		fmt.Sscan(key[1:], &n)
	}
	return n
}

func main() {
	mk := os.Args[1]
	seed := uint64(59)
	if len(os.Args) > 2 {
		fmt.Sscan(os.Args[2], &seed)
	}
	if len(os.Args) > 3 {
		fmt.Sscan(os.Args[3], &cases)
	}
	if len(os.Args) > 4 && os.Args[4] == "wide" {
		wide = true
		atoms = append(atoms, wideAtoms...)
	}
	r := rand.New(rand.NewPCG(seed, 0xb5d))
	type kase struct {
		Files  map[string]string `json:"files"`
		Answer answer            `json:"answer"`
		Env    answer            `json:"env"`
	}
	doc := struct {
		Make  string `json:"make"`
		Cases []kase `json:"cases"`
	}{Make: "bmake " + os.Getenv("BMAKE_VERSION")}
	for range cases {
		files := makefile(r)
		a, err := run(mk, files, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		e, err := run(mk, files, env)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		doc.Cases = append(doc.Cases, kase{files, a, e})
	}
	if err := json.NewEncoder(os.Stdout).Encode(doc); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
